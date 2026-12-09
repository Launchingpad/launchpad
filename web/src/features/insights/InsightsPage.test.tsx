import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { callsTo, joinServer, page } from '../../test/join';
import { currentLocation, renderApp } from '../../test/render';
import { DEFAULT_FORMATS, setDisplayFormats } from '../../lib/time';
import type { Insights, InsightStats } from './insightsModel';

// LAUN-304: the Insights page against a stubbed API.

const st = (over: Partial<InsightStats> = {}): InsightStats => ({
  count: 0,
  sum: 0,
  avg: null,
  min: null,
  max: null,
  p25: null,
  p50: null,
  p75: null,
  p90: null,
  p95: null,
  ...over,
});

const counts: Insights = {
  measure: 'count',
  unit: 'issues',
  slice: 'assignee',
  segment: 'none',
  bucket: null,
  cumulative: false,
  timeZone: 'UTC',
  rows: 7,
  total: st({ count: 7, sum: 7 }),
  slices: [
    { key: 'u1', label: 'Chen', color: null, ref: 'chen', stats: st({ count: 4, sum: 4 }), segments: [] },
    {
      key: 'none',
      label: 'No assignee',
      color: null,
      ref: 'none',
      stats: st({ count: 3, sum: 3 }),
      segments: [],
    },
  ],
  segments: [],
  points: [],
  capped: [],
};

const cycle: Insights = {
  ...counts,
  measure: 'cycleTime',
  unit: 'seconds',
  slice: 'none',
  total: st({
    count: 3,
    sum: 626400,
    avg: 208800,
    min: 21600,
    max: 432000,
    p25: 21600,
    p50: 172800,
    p75: 432000,
    p90: 432000,
    p95: 432000,
  }),
  slices: [],
  points: [
    { id: 'i1', identifier: 'ORB-1', at: '2026-11-05T10:00:00Z', value: 172800, slice: null, segment: null },
    { id: 'i2', identifier: 'ORB-2', at: '2026-11-09T12:00:00Z', value: 432000, slice: null, segment: null },
  ],
};

const server = (answer: (q: URLSearchParams) => unknown, extra = {}) =>
  joinServer({
    routes: {
      'GET /api/v1/orgs/:org/insights': (r) => ({ json: answer(r.url.searchParams) }),
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
      ...extra,
    },
  });

afterEach(() => vi.restoreAllMocks());

describe('Insights page: the zone a person chose (LAUN-426)', () => {
  afterEach(() => setDisplayFormats(DEFAULT_FORMATS));
  it('sends the zone chosen in Preferences, and none for auto', async () => {
    setDisplayFormats({ ...DEFAULT_FORMATS, timeZone: 'Pacific/Auckland' });
    const api = server(() => counts);
    renderApp('/orbit/insights?slice=created');
    await waitFor(() => expect(callsTo(api, 'GET', '/orgs/orbit/insights').length).toBeGreaterThan(0));
    expect(callsTo(api, 'GET', '/orgs/orbit/insights')[0]!.url.searchParams.get('timeZone')).toBe(
      'Pacific/Auckland',
    );
  });
  it('leaves the org zone alone for auto', async () => {
    setDisplayFormats({ ...DEFAULT_FORMATS, timeZone: 'auto' });
    const api = server(() => counts);
    renderApp('/orbit/insights?slice=created');
    await waitFor(() => expect(callsTo(api, 'GET', '/orgs/orbit/insights').length).toBeGreaterThan(0));
    expect(callsTo(api, 'GET', '/orgs/orbit/insights')[0]!.url.searchParams.has('timeZone')).toBe(false);
  });
});

describe('Insights page', () => {
  it('shows the chart summary, the table of the same numbers, and the total', async () => {
    const api = server(() => counts);
    renderApp('/orbit/insights');
    await screen.findByRole('heading', { name: 'Insights' });
    const img = await screen.findByRole('img');
    expect(img).toHaveAccessibleName(/Issue count: 7 issues in 2 groups\. Chen 4; No assignee 3/);
    const table = screen.getByRole('table');
    expect(within(table).getByRole('row', { name: /Chen 4/ })).toBeInTheDocument();
    expect(within(table).getByRole('row', { name: /Total 7/ })).toBeInTheDocument();
    expect(screen.getByRole('status')).toHaveTextContent('7 issues');
    const call = callsTo(api, 'GET', '/orgs/orbit/insights')[0]!;
    expect(call.url.searchParams.get('measure')).toBe('count');
    expect(call.url.searchParams.get('slice')).toBe('stateType');
  });

  it('asks again with the new measure, slice and filter, and keeps them in the URL', async () => {
    const api = server((q) => (q.get('measure') === 'cycleTime' ? cycle : counts));
    renderApp('/orbit/insights');
    await screen.findByRole('img');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Slice by' }), 'assignee');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Measure' }), 'cycleTime');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Priority' }), '1');
    await userEvent.click(screen.getByRole('checkbox', { name: 'Completed' }));
    await waitFor(() => {
      const last = callsTo(api, 'GET', '/orgs/orbit/insights').at(-1)!.url.searchParams;
      expect(last.get('measure')).toBe('cycleTime');
      expect(last.get('slice')).toBe('assignee');
      expect(last.get('priority')).toBe('1');
      expect(last.get('stateType')).toBe('completed');
      expect(last.get('points')).toBe('true');
    });
    expect(currentLocation.search).toContain('measure=cycleTime');
    expect(currentLocation.search).toContain('stateType=completed');
  });

  it('opens the issue list for a bar and the issue for a dot', async () => {
    server((q) => (q.get('measure') === 'cycleTime' ? cycle : counts));
    renderApp('/orbit/insights?slice=assignee&team=ORB');
    const bar = await screen.findByRole('link', { name: /Chen: 4\. Open the issues/ });
    expect(bar).toHaveAttribute('href', '/orbit/issues?team=ORB&assignee=chen');
    await userEvent.click(bar);
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issues'));
    expect(currentLocation.search).toBe('?team=ORB&assignee=chen');
  });

  it('is one tab stop: arrows move between the dots, Enter opens the active issue (LAUN-426)', async () => {
    server(() => cycle);
    renderApp('/orbit/insights?measure=cycleTime&slice=none');
    const chart = await screen.findByRole('group', { name: 'Dots of the scatterplot' });
    // The dots are links for the mouse but not tab stops.
    for (const dot of screen.getAllByRole('link', { name: /Open the issue$/ }))
      expect(dot).toHaveAttribute('tabindex', '-1');
    act(() => chart.focus());
    expect(chart).toHaveFocus();
    const status = () => within(chart).getByTestId('scatter-active');
    expect(status()).toHaveTextContent('ORB-1: 2d, 2026-11-05. Dot 1 of 2 in time order.');
    await userEvent.keyboard('{ArrowRight}');
    expect(status()).toHaveTextContent('ORB-2: 5d, 2026-11-09. Dot 2 of 2 in time order.');
    await userEvent.keyboard('{ArrowDown}');
    expect(status()).toHaveTextContent('ORB-1');
    await userEvent.keyboard('{Enter}');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-1'));
  });

  it('keeps the dot ring in step with the focus: none for a mouse press, cleared on blur (LAUN-426)', async () => {
    server(() => cycle);
    renderApp('/orbit/insights?measure=cycleTime&slice=none');
    const chart = await screen.findByRole('group', { name: 'Dots of the scatterplot' });
    const status = () => within(chart).getByTestId('scatter-active');
    // A mouse press on the chart focuses it but picks no dot.
    fireEvent.mouseDown(chart);
    act(() => chart.focus());
    expect(status()).toHaveTextContent('');
    act(() => chart.blur());
    // A keyboard focus picks the first dot; Home and End jump; leaving the chart clears the line.
    act(() => chart.focus());
    expect(status()).toHaveTextContent('ORB-1');
    await userEvent.keyboard('{End}');
    expect(status()).toHaveTextContent('Dot 2 of 2');
    await userEvent.keyboard('{Home}');
    expect(status()).toHaveTextContent('Dot 1 of 2');
    act(() => chart.blur());
    expect(status()).toHaveTextContent('');
    // Keys pressed on a dot link keep the link's own behaviour: the group does not act on them.
    const dot = screen.getAllByRole('link', { name: /Open the issue$/ })[1]!;
    act(() => dot.focus());
    await userEvent.keyboard('{ArrowRight}');
    expect(status()).toHaveTextContent('');
  });

  it('draws a scatterplot with the percentile lines for a time measure', async () => {
    server(() => cycle);
    renderApp('/orbit/insights?measure=cycleTime&slice=none');
    const dot = await screen.findByRole('link', { name: 'ORB-2: 5d. Open the issue' });
    expect(dot).toHaveAttribute('href', '/orbit/issue/ORB-2');
    const svg = screen.getByRole('img');
    for (const p of ['p25', 'p50', 'p75', 'p95']) expect(svg.textContent).toContain(p);
    expect(screen.getByRole('status')).toHaveTextContent('median 2d');
    const table = screen.getByRole('table');
    expect(within(table).getByRole('row', { name: /Total 3/ })).toHaveTextContent('6h');
  });

  it('names a cap, and toggles full screen with Escape', async () => {
    server(() => ({ ...counts, capped: ['rows', 'slices'] }));
    renderApp('/orbit/insights?slice=assignee');
    expect(await screen.findByText('Only the newest 100,000 issues were read.')).toBeInTheDocument();
    expect(screen.getByText('Only the first 200 groups are shown.')).toBeInTheDocument();
    const full = screen.getByRole('button', { name: 'Full screen' });
    await userEvent.click(full);
    expect(screen.getByRole('button', { name: 'Exit full screen' })).toHaveAttribute('aria-pressed', 'true');
    await userEvent.keyboard('{Escape}');
    expect(screen.getByRole('button', { name: 'Full screen' })).toHaveAttribute('aria-pressed', 'false');
  });

  it('exports the table as CSV', async () => {
    server(() => counts);
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {});
    const made: Blob[] = [];
    (URL as unknown as { createObjectURL: (b: Blob) => string }).createObjectURL = (b: Blob) => {
      made.push(b);
      return 'blob:x';
    };
    (URL as unknown as { revokeObjectURL: (u: string) => void }).revokeObjectURL = () => {};
    renderApp('/orbit/insights?slice=assignee');
    await screen.findByRole('img');
    await userEvent.click(screen.getByRole('button', { name: 'Export CSV' }));
    expect(made).toHaveLength(1);
    const text = await made[0]!.text();
    expect(text).toContain('slice_by,segment_by,group,segment,count,sum');
    expect(text).toContain('assignee,none,Chen,,4,4');
  });

  it('shows a safe error when the call fails', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/insights': () => ({
          status: 503,
          json: { error: 'insights took too long', code: 'overloaded' },
        }),
        'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
      },
    });
    renderApp('/orbit/insights');
    expect(await screen.findByRole('alert')).toBeInTheDocument();
  });
});

describe('Insights page, review fixes', () => {
  it('shows the running total only for count and effort, and hides the segment legend of a time measure', async () => {
    const seg: Insights = {
      ...counts,
      measure: 'leadTime',
      slice: 'assignee',
      segment: 'priority',
      segments: [{ key: '1', label: 'Urgent', color: null, ref: '1' }],
      slices: [
        {
          key: 'u1',
          label: 'Chen',
          color: null,
          ref: 'chen',
          stats: st({ count: 1, sum: 5, p50: 5 }),
          segments: [{ key: '1', stats: st({ count: 1, sum: 5, p50: 5 }) }],
        },
      ],
      points: [],
    };
    server((q) => (q.get('measure') === 'leadTime' ? seg : counts));
    renderApp('/orbit/insights?slice=created');
    expect(await screen.findByRole('checkbox', { name: /Running total/ })).toBeInTheDocument();
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Measure' }), 'leadTime');
    await waitFor(() => expect(screen.queryByRole('checkbox', { name: /Running total/ })).toBeNull());
  });

  it('offers no link when the archive is included, and labels the dates as UTC', async () => {
    server(() => counts);
    renderApp('/orbit/insights?slice=assignee&includeArchived=true');
    await screen.findByRole('img');
    expect(screen.queryByRole('link', { name: /Open the issues/ })).toBeNull();
    expect(screen.getByLabelText('Created before (UTC)')).toBeInTheDocument();
    expect(screen.getByText(/Dates are UTC days/)).toBeInTheDocument();
  });

  it('opens the list with the status type of the page as a list filter, and a period as a date range (LAUN-426)', async () => {
    server(() => counts);
    renderApp('/orbit/insights?slice=assignee&stateType=completed');
    const link = (await screen.findAllByRole('link', { name: /Open the issues/ }))[0]!;
    const url = new URL(link.getAttribute('href')!, 'http://x');
    expect(url.searchParams.get('assignee')).toBe('chen');
    expect(JSON.parse(url.searchParams.get('f')!)).toEqual({
      field: 'stateType',
      op: 'in',
      value: ['completed'],
    });
  });

  it('links a period bar to a date range when the zone is UTC, and not for a running total', async () => {
    const week = (cumulative: boolean): Insights => ({
      ...counts,
      slice: 'created',
      bucket: 'week',
      cumulative,
      slices: [
        {
          key: '2026-11-02',
          label: '2 Nov',
          color: null,
          ref: null,
          stats: st({ count: 3, sum: 3 }),
          segments: [],
        },
      ],
    });
    server((q) => week(q.get('cumulative') === 'true'));
    renderApp('/orbit/insights?slice=created');
    const link = await screen.findByRole('link', { name: /Open the issues/ });
    expect(JSON.parse(new URL(link.getAttribute('href')!, 'http://x').searchParams.get('f')!)).toEqual({
      and: [
        { field: 'createdAt', op: 'after', value: '2026-11-02' },
        { field: 'createdAt', op: 'before', value: '2026-11-09' },
      ],
    });
    await userEvent.click(screen.getByRole('checkbox', { name: /Running total/ }));
    await waitFor(() => expect(screen.queryByRole('link', { name: /Open the issues/ })).toBeNull());
  });
});

describe('Insights page, burn-up (LAUN-426)', () => {
  const line = (rows: [string, number][], slice: 'created' | 'completed'): Insights => ({
    ...counts,
    slice,
    bucket: 'week',
    cumulative: true,
    slices: rows.map(([key, sum]) => ({
      key,
      label: key,
      color: null,
      ref: null,
      stats: st({ count: sum, sum }),
      segments: [],
    })),
  });

  it('draws scope and done from two cumulative calls, with a table, and keeps the choice in the URL', async () => {
    const api = server((q) =>
      q.get('slice') === 'completed'
        ? line([['2026-11-09', 2]], 'completed')
        : line(
            [
              ['2026-11-02', 5],
              ['2026-11-09', 8],
            ],
            'created',
          ),
    );
    renderApp('/orbit/insights');
    await screen.findByRole('img');
    await userEvent.click(screen.getByRole('checkbox', { name: /Burn-up chart/ }));
    const img = await screen.findByRole('img', { name: /Burn-up over 2 periods/ });
    expect(img).toHaveAccessibleName(/scope 8 issues, done 2 issues, 6 issues left/);
    const table = screen.getByRole('table');
    expect(within(table).getByRole('row', { name: /2026-11-02 5 0 5/ })).toBeInTheDocument();
    expect(within(table).getByRole('row', { name: /2026-11-09 8 2 6/ })).toBeInTheDocument();
    expect(currentLocation.search).toContain('burnup=true');
    const slices = callsTo(api, 'GET', '/orgs/orbit/insights').map((c) => c.url.searchParams);
    expect(slices.some((q) => q.get('slice') === 'created' && q.get('cumulative') === 'true')).toBe(true);
    expect(slices.some((q) => q.get('slice') === 'completed' && q.get('cumulative') === 'true')).toBe(true);
    // The slice and segment controls are not offered in this view.
    expect(screen.queryByRole('combobox', { name: 'Slice by' })).toBeNull();
    expect(screen.getByRole('combobox', { name: 'Period' })).toBeInTheDocument();
  });

  it('uses the chosen period for both calls and keeps it in the URL', async () => {
    const api = server((q) =>
      line([['2026-11-01', 3]], q.get('slice') === 'completed' ? 'completed' : 'created'),
    );
    renderApp('/orbit/insights?burnup=true');
    await screen.findByRole('img', { name: /Burn-up over 1 period,/ });
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Period' }), 'month');
    await waitFor(() => expect(currentLocation.search).toContain('bucket=month'));
    await waitFor(() => {
      const last = callsTo(api, 'GET', '/orgs/orbit/insights')
        .slice(-2)
        .map((c) => c.url.searchParams);
      expect(last.map((q) => q.get('bucket'))).toEqual(['month', 'month']);
    });
    expect(screen.getByRole('combobox', { name: 'Period' })).toHaveValue('month');
    // This view is not saved on a dashboard and not exported.
    expect(screen.queryByRole('button', { name: 'Add to dashboard' })).toBeNull();
    expect(screen.getByRole('button', { name: 'Export CSV' })).toBeDisabled();
  });

  it('is not offered for a time measure', async () => {
    server(() => counts);
    renderApp('/orbit/insights?measure=leadTime');
    await screen.findByRole('heading', { name: 'Insights' });
    expect(screen.queryByRole('checkbox', { name: /Burn-up chart/ })).toBeNull();
  });
});
