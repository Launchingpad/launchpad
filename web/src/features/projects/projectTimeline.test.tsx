import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { useState } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Cycle, Project } from '../../api/types';
import { setMemoryCsrf } from '../../api/http';
import { callsTo, joinServer, page } from '../../test/join';
import { projectOf, type Handler } from '../../test/mockApi';
import { renderApp, renderAt, testClient } from '../../test/render';
import { keys } from '../../api/keys';
import { withPrefs } from '../../lib/prefs';
import { ProjectTimeline } from './ProjectTimeline';
import { DEFAULT_TL_PROPS, type TlProp } from './timeline';
import { VIEW_KEY } from './projectsView';
import type { Milestone } from './queries';

// A fixed day, so health and the Today line do not move (LAUN-301).
const TODAY = '2026-11-10';

const proj = (id: string, name: string, over: Partial<Project> = {}): Project =>
  projectOf({
    id,
    name,
    description: '',
    content: '',
    contentTruncated: false,
    state: 'started',
    lead: null,
    startDate: null,
    targetDate: null,
    teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
    labels: [],
    version: 3,
    createdAt: '2026-10-01T00:00:00Z',
    updatedAt: '2026-10-01T00:00:00Z',
    startedAt: null,
    completedAt: null,
    canceledAt: null,
    archivedAt: null,
    avatarUrl: null,
    emoji: null,
    issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
    ...over,
  }) as unknown as Project;

const A = proj('pa', 'Alpha', { startDate: '2026-11-02', targetDate: '2026-11-12' });
const B = proj('pb', 'Beta', { startDate: '2026-11-14', targetDate: '2026-11-30', state: 'planned' });
const C = proj('pc', 'Gamma');

const ms = (
  id: string,
  projectId: string,
  targetDate: string | null,
  over: Partial<Milestone> = {},
): Milestone => ({
  id,
  projectId,
  name: `M ${id}`,
  description: '',
  targetDate,
  sortOrder: 1,
  createdAt: '',
  updatedAt: '',
  archivedAt: null,
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
  ...over,
});

class FakePointerEvent extends MouseEvent {}

function mount(
  props: Partial<Omit<React.ComponentProps<typeof ProjectTimeline>, 'show'>> & {
    show?: TlProp[];
    noPrefs?: boolean;
  } = {},
  routes: Record<string, Handler> = {},
) {
  const { noPrefs, ...rest } = props;
  const api = joinServer({ routes });
  const show = new Set<TlProp>(props.show ?? [...DEFAULT_TL_PROPS]);
  // The timeline waits for the account preferences (LAUN-403), so most tests start with them cached.
  const client = testClient();
  if (!noPrefs) client.setQueryData(keys.myPreferences, withPrefs(undefined));
  const r = renderAt(
    <ProjectTimeline
      projects={[A, B, C]}
      milestones={[]}
      cycles={[]}
      org="orbit"
      today={TODAY}
      zoom="day"
      group="none"
      {...rest}
      show={show}
    />,
    { path: '/orbit/projects', client },
  );
  return { api, ...r };
}

beforeEach(() => {
  vi.stubGlobal('PointerEvent', FakePointerEvent);
  setMemoryCsrf('csrf-test');
});
afterEach(() => {
  vi.unstubAllGlobals();
  setMemoryCsrf(undefined);
});

describe('ProjectTimeline preferences gate (LAUN-403)', () => {
  it('draws nothing until the preference is known, then draws', async () => {
    mount({ noPrefs: true }, { 'GET /api/v1/me/preferences': () => ({ json: withPrefs(undefined) }) });
    expect(screen.queryByRole('group', { name: /^Alpha/ })).not.toBeInTheDocument();
    expect(await screen.findByRole('group', { name: /^Alpha/ })).toBeInTheDocument();
  });
});

const bar = (name: RegExp) => screen.getByRole('group', { name });

describe('ProjectTimeline', () => {
  it('draws a bar per dated project, "No dates" for the rest, and a Today line', () => {
    mount();
    expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument();
    expect(bar(/^Beta, 14 Nov 2026 to 30 Nov 2026/)).toBeInTheDocument();
    expect(screen.getAllByRole('group', { name: /timeline bar|Alpha|Beta/ })).toHaveLength(2);
    expect(screen.getByText('No dates')).toBeInTheDocument();
    expect(screen.getByTestId('timeline-today')).toBeInTheDocument();
  });

  it('has a table for screen readers with names, dates, health and milestones', () => {
    mount({
      milestones: [
        ms('m1', 'pa', '2026-11-08'),
        ms('m2', 'pa', null),
        ms('m3', 'pa', '2026-11-09', { archivedAt: 'x' }),
      ],
    });
    const t = screen.getByRole('table', { name: 'Project timeline, as a table' });
    const row = within(t).getByRole('rowheader', { name: 'Alpha' }).closest('tr')!;
    expect(within(row).getByText('2 Nov 2026')).toBeInTheDocument();
    expect(within(row).getByText('M m1 8 Nov 2026')).toBeInTheDocument();
    expect(within(row).queryByText(/M m2/)).toBeNull();
    expect(within(row).queryByText(/M m3/)).toBeNull();
    expect(within(t).getByRole('rowheader', { name: 'Gamma' }).closest('tr')).toHaveTextContent(
      'No start date',
    );
  });

  it('draws a marker per dated, live milestone of a drawn project only', () => {
    const { container } = mount({
      milestones: [
        ms('m1', 'pa', '2026-11-08'),
        ms('m2', 'hidden', '2026-11-08'),
        ms('m4', 'pb', '2026-11-20'),
      ],
    });
    expect(container.querySelectorAll('[data-milestone]')).toHaveLength(2);
    expect(container.querySelector('[data-milestone="m2"]')).toBeNull();
  });

  it('hides milestone markers when the property is off', () => {
    const { container } = mount({ milestones: [ms('m1', 'pa', '2026-11-08')], show: ['lead'] });
    expect(container.querySelectorAll('[data-milestone]')).toHaveLength(0);
  });

  it('shades the cycles of a team', () => {
    const cycles = [
      {
        id: 'c1',
        number: 1,
        name: null,
        team: { id: 'team1', key: 'ORB', name: 'Orbit' },
        startsAt: '2026-11-02T09:00:00Z',
        endsAt: '2026-11-16T09:00:00Z',
      },
    ] as unknown as Cycle[];
    const { container } = mount({ cycles });
    expect(container.querySelector('[data-cycle="c1"]')).not.toBeNull();
    expect(screen.getByText('C1')).toBeInTheDocument();
    // endsAt is exclusive: 2 Nov to 15 Nov, 14 days of 32 px.
    expect(container.querySelector<HTMLElement>('[data-cycle="c1"]')!.style.width).toBe('448px');
  });

  it('draws dependency lines from the data it is given: blue fine, violated marked', () => {
    // Beta starts 14 Nov, Alpha target 12 Nov: fine. Reverse: Alpha starts 2 Nov, Beta target 30 Nov: violated.
    const { container } = mount({
      dependencies: [
        { blockerId: 'pa', blockedId: 'pb' },
        { blockerId: 'pb', blockedId: 'pa' },
      ],
      show: ['dependencies'],
    });
    const paths = [...container.querySelectorAll('path')];
    expect(paths.map((p) => p.getAttribute('data-violated'))).toEqual(['false', 'true']);
    const t = screen.getByRole('table', { name: 'Project timeline, as a table' });
    expect(within(t).getByRole('rowheader', { name: 'Alpha' }).closest('tr')).toHaveTextContent(
      'Blocked by Beta (dependency violated)',
    );
  });

  it('draws no line without data', () => {
    const { container } = mount({ show: ['dependencies'] });
    expect(container.querySelector('svg path')).toBeNull();
  });

  it('moves a milestone with the keyboard, saves its targetDate, and Undo puts it back (LAUN-370)', async () => {
    let n = 0;
    const { api, container } = mount(
      { milestones: [ms('m1', 'pa', '2026-11-08')] },
      {
        'PATCH /api/v1/orgs/:org/milestones/:milestone': (r) => {
          n++;
          return { json: { ...ms('m1', 'pa', '2026-11-08'), ...(r.body as object) } };
        },
        'GET /api/v1/orgs/:org/milestones': () => ({ json: page([ms('m1', 'pa', '2026-11-08')]) }),
      },
    );
    const m = screen.getByRole('button', { name: /^Milestone M m1, 8 Nov 2026/ });
    m.focus();
    await userEvent.keyboard('{ArrowRight}{Shift>}{ArrowRight}{/Shift}');
    expect(screen.getByRole('button', { name: /^Milestone M m1, 16 Nov 2026/ })).toBeInTheDocument();
    expect(n).toBe(0);
    await userEvent.keyboard('{Enter}');
    await waitFor(() => expect(n).toBe(1));
    expect(callsTo(api, 'PATCH', '/milestones/m1')[0]!.body).toEqual({ targetDate: '2026-11-16' });
    await screen.findByText(/Moved milestone M m1 to 16 Nov 2026/);
    await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(n).toBe(2));
    expect(callsTo(api, 'PATCH', '/milestones/m1')[1]!.body).toEqual({ targetDate: '2026-11-08' });
    expect(container.querySelector('[data-milestone="m1"]')).not.toBeNull();
  });

  it('a milestone move with Escape or by leaving the marker saves nothing', async () => {
    const { api } = mount({ milestones: [ms('m1', 'pa', '2026-11-08')] });
    const m = screen.getByRole('button', { name: /^Milestone M m1/ });
    m.focus();
    await userEvent.keyboard('{ArrowRight}{Escape}');
    expect(screen.getByRole('button', { name: /^Milestone M m1, 8 Nov 2026/ })).toBeInTheDocument();
    await userEvent.keyboard('{ArrowRight}');
    expect(screen.getByRole('button', { name: /^Milestone M m1, 9 Nov 2026/ })).toBeInTheDocument();
    await userEvent.tab();
    expect(await screen.findByRole('button', { name: /^Milestone M m1, 8 Nov 2026/ })).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/milestones/m1')).toHaveLength(0);
  });

  it('drags a milestone by whole days with the pointer and saves targetDate (LAUN-370)', async () => {
    const { api } = mount(
      { milestones: [ms('m1', 'pa', '2026-11-08')] },
      {
        'PATCH /api/v1/orgs/:org/milestones/:milestone': (r) => ({
          json: { ...ms('m1', 'pa', '2026-11-08'), ...(r.body as object) },
        }),
      },
    );
    const m = screen.getByRole('button', { name: /^Milestone M m1/ });
    fireEvent.pointerDown(m, { clientX: 100, button: 0 });
    fireEvent.pointerMove(window, { clientX: 100 + 32 * 3 + 5 }); // 3 days, the rest snaps away
    expect(screen.getByRole('button', { name: /^Milestone M m1, 11 Nov 2026/ })).toBeInTheDocument();
    fireEvent.pointerUp(window);
    await waitFor(() => expect(callsTo(api, 'PATCH', '/milestones/m1')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/milestones/m1')[0]!.body).toEqual({ targetDate: '2026-11-11' });
  });

  it('roving tab stop: one marker per row is tabbable, Up and Down walk the row', async () => {
    mount({ milestones: [ms('m1', 'pa', '2026-11-08'), ms('m2', 'pa', '2026-11-09')] });
    const [a, b] = screen.getAllByRole('button', { name: /^Milestone/ });
    expect(a).toHaveAttribute('tabindex', '0');
    expect(b).toHaveAttribute('tabindex', '-1');
    a!.focus();
    await userEvent.keyboard('{ArrowDown}');
    expect(b).toHaveFocus();
    expect(b).toHaveAttribute('tabindex', '0');
    expect(a).toHaveAttribute('tabindex', '-1');
  });

  it('falls back to the first marker as the tab stop when the remembered one is gone', async () => {
    const two = [ms('m1', 'pa', '2026-11-08'), ms('m2', 'pa', '2026-11-09')];
    let drop: () => void = () => {};
    function Harness() {
      const [list, setList] = useState(two);
      drop = () => setList([two[0]!]);
      return (
        <ProjectTimeline
          projects={[A, B, C]}
          milestones={list}
          cycles={[]}
          org="orbit"
          today={TODAY}
          zoom="day"
          group="none"
          show={new Set<TlProp>(DEFAULT_TL_PROPS)}
        />
      );
    }
    joinServer({});
    const client = testClient();
    client.setQueryData(keys.myPreferences, withPrefs(undefined));
    renderAt(<Harness />, { path: '/orbit/projects', client });
    act(() => screen.getAllByRole('button', { name: /^Milestone/ })[1]!.focus());
    expect(screen.getAllByRole('button', { name: /^Milestone/ })[1]).toHaveAttribute('tabindex', '0');
    act(() => drop());
    const marks = screen.getAllByRole('button', { name: /^Milestone/ });
    expect(marks).toHaveLength(1);
    expect(marks.filter((m) => m.getAttribute('tabindex') === '0')).toHaveLength(1);
  });

  it('a read-only timeline does not move a milestone', async () => {
    const { api } = mount({ milestones: [ms('m1', 'pa', '2026-11-08')], readOnly: true });
    const m = screen.getByRole('button', { name: /^Milestone M m1/ });
    m.focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    expect(m).toHaveAttribute('aria-label', expect.stringContaining('8 Nov 2026'));
    expect(callsTo(api, 'PATCH', '/milestones/m1')).toHaveLength(0);
  });

  it('a refused milestone move goes back and says so', async () => {
    mount(
      { milestones: [ms('m1', 'pa', '2026-11-08')] },
      {
        'PATCH /api/v1/orgs/:org/milestones/:milestone': () => ({
          status: 403,
          json: { error: 'no', code: 'forbidden' },
        }),
      },
    );
    screen.getByRole('button', { name: /^Milestone M m1/ }).focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    await screen.findByText('You cannot change this milestone.');
    expect(screen.getByRole('button', { name: /^Milestone M m1, 8 Nov 2026/ })).toBeInTheDocument();
  });

  it('moves a bar with the keyboard, saves on Enter with the version, and Undo puts it back', async () => {
    let n = 0;
    const { api } = mount(
      {},
      {
        'PATCH /api/v1/orgs/:org/projects/:project': (r) => {
          n++;
          const b = r.body as { version: number; startDate?: string; targetDate?: string };
          return { json: { ...A, ...b, version: b.version + 1 } };
        },
      },
    );
    const b = bar(/^Alpha/);
    b.focus();
    await userEvent.keyboard('{ArrowRight}{Shift>}{ArrowRight}{/Shift}');
    expect(bar(/^Alpha, 10 Nov 2026 to 20 Nov 2026/)).toBeInTheDocument(); // draft shows at once
    expect(n).toBe(0);
    await userEvent.keyboard('{Enter}');
    await waitFor(() => expect(n).toBe(1));
    const sent = callsTo(api, 'PATCH', '/projects/pa')[0]!.body;
    expect(sent).toEqual({ version: 3, startDate: '2026-11-10', targetDate: '2026-11-20' });
    await screen.findByText(/Moved Alpha to 10 Nov 2026 to 20 Nov 2026/);
    await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(n).toBe(2));
    expect(callsTo(api, 'PATCH', '/projects/pa')[1]!.body).toEqual({
      version: 4,
      startDate: '2026-11-02',
      targetDate: '2026-11-12',
    });
  });

  it('changes only the target with Alt+Arrow and the start with Ctrl+Alt+Arrow; Escape cancels', async () => {
    const { api } = mount();
    const b = bar(/^Alpha/);
    b.focus();
    await userEvent.keyboard('{Alt>}{ArrowRight}{/Alt}');
    expect(bar(/^Alpha, 2 Nov 2026 to 13 Nov 2026/)).toBeInTheDocument();
    await userEvent.keyboard('{Control>}{Alt>}{ArrowLeft}{/Alt}{/Control}');
    expect(bar(/^Alpha, 1 Nov 2026 to 13 Nov 2026/)).toBeInTheDocument();
    await userEvent.keyboard('{Escape}');
    expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(0);
  });

  it('drags the body by whole days, saves once, and Escape during a drag cancels', async () => {
    const { api } = mount(
      {},
      {
        'PATCH /api/v1/orgs/:org/projects/:project': (r) => ({
          json: { ...A, version: 4, ...(r.body as object) },
        }),
      },
    );
    const b = bar(/^Alpha/);
    fireEvent.pointerDown(b, { clientX: 100, button: 0 });
    fireEvent.pointerMove(window, { clientX: 100 + 32 * 2 + 5 });
    expect(bar(/^Alpha, 4 Nov 2026 to 14 Nov 2026/)).toBeInTheDocument();
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(0);

    fireEvent.pointerDown(bar(/^Alpha/), { clientX: 100, button: 0 });
    fireEvent.pointerMove(window, { clientX: 100 - 32 });
    fireEvent.pointerUp(window);
    await waitFor(() => expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/projects/pa')[0]!.body).toEqual({
      version: 3,
      startDate: '2026-11-01',
      targetDate: '2026-11-11',
    });
  });

  it('drags the right edge to change the target only', async () => {
    const { api, container } = mount(
      {},
      {
        'PATCH /api/v1/orgs/:org/projects/:project': (r) => ({
          json: { ...A, version: 4, ...(r.body as object) },
        }),
      },
    );
    const handle = container.querySelector('[data-project="pa"] [data-edge="target"]')!;
    fireEvent.pointerDown(handle, { clientX: 0, button: 0 });
    fireEvent.pointerMove(window, { clientX: 64 });
    fireEvent.pointerUp(window);
    await waitFor(() => expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/projects/pa')[0]!.body).toEqual({ version: 3, targetDate: '2026-11-14' });
  });

  it('puts the bar back and says why on a 409 and on a 403', async () => {
    let status = 409;
    mount(
      {},
      {
        'PATCH /api/v1/orgs/:org/projects/:project': () =>
          status === 409
            ? { status: 409, json: { error: 'stale', code: 'version_conflict' } }
            : { status: 403, json: { error: 'no', code: 'forbidden' } },
      },
    );
    bar(/^Alpha/).focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    expect(await screen.findByText(/changed while you moved it/)).toBeInTheDocument();
    await waitFor(() => expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument());
    status = 403;
    bar(/^Alpha/).focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    expect(await screen.findByText(/cannot change the dates/)).toBeInTheDocument();
    await waitFor(() => expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument());
  });

  it('leaving the bar cancels an unsaved keyboard edit and saves nothing', async () => {
    const { api } = mount();
    bar(/^Alpha/).focus();
    await userEvent.keyboard('{ArrowRight}');
    expect(bar(/^Alpha, 3 Nov 2026 to 13 Nov 2026/)).toBeInTheDocument();
    await userEvent.tab();
    expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(0);
  });

  it('Enter twice sends one PATCH, and an edit after Undo uses the newest version (no 409)', async () => {
    let server = 3;
    const { api } = mount(
      {},
      {
        'PATCH /api/v1/orgs/:org/projects/:project': (r) => {
          const b = r.body as { version: number };
          if (b.version !== server)
            return { status: 409, json: { error: 'stale', code: 'version_conflict' } };
          server++;
          return { json: { ...A, ...b, version: server } };
        },
      },
    );
    bar(/^Alpha/).focus();
    await userEvent.keyboard('{ArrowRight}{Enter}{Enter}');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(1));
    await screen.findByText(/Moved Alpha/);
    await userEvent.click(screen.getByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(2));
    await waitFor(() => expect(server).toBe(5));
    // The list still holds version 3 (the mock never refetches a changed project): the ref knows version 5.
    await waitFor(() => expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument());
    bar(/^Alpha/).focus();
    await userEvent.keyboard('{ArrowLeft}{Enter}');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(3));
    expect(callsTo(api, 'PATCH', '/projects/pa')[2]!.body).toMatchObject({ version: 5 });
    expect(screen.queryByText(/changed while you moved it/)).toBeNull();
  });

  it('short bars have no edge handles', () => {
    const { container } = mount({ zoom: 'quarter' });
    expect(container.querySelector('[data-project="pa"] [data-edge]')).toBeNull();
  });

  it('read only: no handles, no drag, no keys', async () => {
    const { api, container } = mount({ readOnly: true });
    expect(container.querySelector('[data-edge]')).toBeNull();
    fireEvent.pointerDown(bar(/^Alpha/), { clientX: 0, button: 0 });
    fireEvent.pointerMove(window, { clientX: 200 });
    fireEvent.pointerUp(window);
    bar(/^Alpha/).focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    expect(bar(/^Alpha, 2 Nov 2026 to 12 Nov 2026/)).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/projects/pa')).toHaveLength(0);
  });

  it('groups by status with a heading per group', () => {
    mount({ group: 'status' });
    expect(screen.getAllByText(/^(Started|Planned|Backlog)/).length).toBeGreaterThan(0);
  });
});

describe('Projects page timeline', () => {
  const server = (extra = {}) =>
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/projects': () => ({ json: page([A, B, C]) }),
        'GET /api/v1/orgs/:org/milestones': () => ({ json: page([ms('m1', 'pa', '2026-11-08')]) }),
        'GET /api/v1/orgs/:org/cycles': () => ({ json: page([]) }),
        ...extra,
      },
    });

  beforeEach(() => localStorage.removeItem(VIEW_KEY));

  it('switches to the timeline, remembers it and the zoom, and lists milestones with no project filter', async () => {
    const api = server();
    renderApp('/orbit/projects');
    await screen.findByRole('heading', { name: 'Projects' });
    await userEvent.click(await screen.findByRole('button', { name: 'Timeline' }));
    expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/milestones')[0]!.url.searchParams.get('project')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Week' }));
    const stored = JSON.parse(localStorage.getItem(VIEW_KEY)!);
    expect(stored.layout).toBe('timeline');
    expect(stored.zoom).toBe('week');
    // The dependency property is hidden until the data exists (T92 #10).
    await userEvent.click(screen.getByText('Show'));
    expect(screen.getByRole('checkbox', { name: /Milestones/ })).toBeInTheDocument();
    expect(screen.queryByRole('checkbox', { name: /Dependencies/ })).toBeNull();
  });

  it('opens in the timeline when it was remembered, and the table button goes back', async () => {
    localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', zoom: 'quarter' }));
    server();
    renderApp('/orbit/projects');
    expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Quarter' })).toHaveAttribute('aria-pressed', 'true');
    await userEvent.click(screen.getByRole('button', { name: 'Table' }));
    expect(await screen.findByRole('table', { name: 'Projects' })).toBeInTheDocument();
  });

  it('reads the edges of projects that have them and draws a line (LAUN-369)', async () => {
    localStorage.setItem(
      VIEW_KEY,
      JSON.stringify({ layout: 'timeline', tlShow: ['milestones', 'dependencies'] }),
    );
    const withDeps = { ...A, dependencies: { blocks: 1, blockedBy: 0, violated: 0 } };
    const api = server({
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([withDeps, B, C]) }),
      'GET /api/v1/orgs/:org/projects/:project/dependencies': () => ({
        json: {
          blocks: [
            {
              id: 'e1',
              type: 'blocks',
              project: { id: 'pb', name: 'Beta', state: 'planned', emoji: null },
              violated: false,
              createdAt: '2026-11-01T00:00:00Z',
              createdBy: null,
            },
          ],
          blockedBy: [],
        },
      }),
    });
    const { container } = renderApp('/orbit/projects');
    expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
    await waitFor(() => expect(container.querySelectorAll('path[data-violated]')).toHaveLength(1));
    // Only the project with a count is read.
    expect(callsTo(api, 'GET', '/dependencies')).toHaveLength(1);
    await userEvent.click(screen.getByText('Show'));
    expect(screen.getByRole('checkbox', { name: /Dependencies/ })).toBeInTheDocument();
  });

  describe('dependency table parity (LAUN-369)', () => {
    const edge = (id: string, name: string) => ({
      id: 'e-' + id,
      type: 'blocks',
      project: { id, name, state: 'planned', emoji: null },
      violated: false,
      createdAt: '2026-11-01T00:00:00Z',
      createdBy: null,
    });
    const deps = (to: string, name: string) => ({
      'GET /api/v1/orgs/:org/projects': () => ({
        json: page([{ ...A, dependencies: { blocks: 1, blockedBy: 0, violated: 0 } }, B, C]),
      }),
      'GET /api/v1/orgs/:org/projects/:project/dependencies': () => ({
        json: { blocks: [edge(to, name)], blockedBy: [] },
      }),
    });

    it('names the other end in the table and draws a line when the layer is on', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlShow: ['dependencies'] }));
      server(deps('pb', 'Beta'));
      const { container } = renderApp('/orbit/projects');
      expect(await screen.findByText(/Blocks Beta/)).toBeInTheDocument();
      expect(screen.getByRole('columnheader', { name: 'Dependencies', hidden: true })).toBeInTheDocument();
      await waitFor(() => expect(container.querySelectorAll('path[data-violated]')).toHaveLength(1));
    });

    it('names an end that is not in the drawn rows from the edge read, with no line', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlShow: ['dependencies'] }));
      server(deps('pz', 'Zed'));
      const { container } = renderApp('/orbit/projects');
      expect(await screen.findByText(/Blocks Zed/)).toBeInTheDocument();
      expect(container.querySelectorAll('path[data-violated]')).toHaveLength(0);
    });

    it('names the blocker in the table for a blockedBy edge whose other end is not drawn', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlShow: ['dependencies'] }));
      server({
        'GET /api/v1/orgs/:org/projects': () => ({
          json: page([{ ...A, dependencies: { blocks: 0, blockedBy: 1, violated: 0 } }, B]),
        }),
        'GET /api/v1/orgs/:org/projects/:project/dependencies': () => ({
          json: { blocks: [], blockedBy: [{ ...edge('pz', 'Zed'), type: 'blockedBy' }] },
        }),
      });
      renderApp('/orbit/projects');
      expect(await screen.findByText(/Blocked by Zed/)).toBeInTheDocument();
    });

    it('reads no edges while the layer is off', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlShow: ['milestones'] }));
      const api = server(deps('pb', 'Beta'));
      renderApp('/orbit/projects');
      expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
      await act(async () => {});
      expect(callsTo(api, 'GET', '/dependencies')).toHaveLength(0);
      expect(callsTo(api, 'GET', '/initiatives')).toHaveLength(0);
    });

    it('reads no edges in the table layout even when the layer is stored on', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'table', tlShow: ['dependencies'] }));
      const api = server(deps('pb', 'Beta'));
      renderApp('/orbit/projects');
      await screen.findByRole('table', { name: 'Projects' });
      await act(async () => {});
      expect(callsTo(api, 'GET', '/dependencies')).toHaveLength(0);
    });

    it('keeps the Dependencies item in the Show menu while it is on, with no edges', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlShow: ['dependencies'] }));
      server();
      renderApp('/orbit/projects');
      await screen.findByRole('group', { name: /^Alpha, / });
      await userEvent.click(screen.getByText('Show'));
      expect(screen.getByRole('checkbox', { name: /Dependencies/ })).toBeChecked();
    });

    it('shows no edge in the table while the layer is off, even when the reads are cached', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlShow: ['milestones'] }));
      server(deps('pb', 'Beta'));
      renderApp('/orbit/projects');
      expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
      await act(async () => {});
      expect(screen.queryByText(/Blocks Beta/)).toBeNull();
      expect(screen.queryByRole('columnheader', { name: 'Dependencies', hidden: true })).toBeNull();
    });
  });

  it('orders status groups by kind then position, not by position alone (LAUN-369)', async () => {
    localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlGroup: 'status' }));
    const st = (id: string, kind: string, name: string) => ({
      id,
      kind,
      name,
      color: '#000000',
      position: 0, // both kinds share position 0
      createdAt: '2026-01-01T00:00:00Z',
      updatedAt: '2026-01-01T00:00:00Z',
    });
    const a = { ...A, status: { id: 'sx', kind: 'started', name: 'Rolling', color: '#000000' } };
    const b = { ...B, status: { id: 'sp', kind: 'planned', name: 'Soonish', color: '#000000' } };
    server({
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([a, b]) }),
      'GET /api/v1/orgs/:org/project-statuses': () => ({
        json: page([st('sx', 'started', 'Rolling'), st('sp', 'planned', 'Soonish')]),
      }),
    });
    renderApp('/orbit/projects');
    await screen.findByRole('group', { name: /^Alpha, / });
    const planned = screen.getAllByText(/^Soonish/)[0]!;
    const started = screen.getAllByText(/^Rolling/)[0]!;
    expect(planned.compareDocumentPosition(started) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
  });

  describe('initiative grouping (LAUN-369)', () => {
    const ini = (id: string, name: string) => ({ id, name });
    const grouped = () =>
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'timeline', tlGroup: 'initiative' }));
    const listOf = (items: unknown[]) => () => ({ json: page(items) });

    it('does not read initiatives in the table layout', async () => {
      localStorage.setItem(VIEW_KEY, JSON.stringify({ layout: 'table', tlGroup: 'initiative' }));
      const api = server();
      renderApp('/orbit/projects');
      await screen.findByRole('table', { name: 'Projects' });
      expect(callsTo(api, 'GET', '/initiatives')).toHaveLength(0);
      await act(async () => {});
    });

    it('groups under the initiative name and puts the rest under No initiative', async () => {
      grouped();
      server({
        'GET /api/v1/orgs/:org/initiatives': listOf([ini('i1', 'Launch')]),
        'GET /api/v1/orgs/:org/initiatives/:id/projects': listOf([A]),
      });
      renderApp('/orbit/projects');
      expect(await screen.findByText('Launch')).toBeInTheDocument();
      expect(screen.getByText('No initiative')).toBeInTheDocument();
    });

    it('with no initiative at all, everything is under No initiative', async () => {
      grouped();
      server({ 'GET /api/v1/orgs/:org/initiatives': listOf([]) });
      renderApp('/orbit/projects');
      expect(await screen.findByText('No initiative')).toBeInTheDocument();
    });

    it('a failed initiative list leaves the timeline ungrouped', async () => {
      grouped();
      server({
        'GET /api/v1/orgs/:org/initiatives': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
      });
      renderApp('/orbit/projects');
      expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
      await act(async () => {});
      expect(screen.queryByText('No initiative')).toBeNull();
    });

    it('a failed read of one initiative never moves its projects into No initiative', async () => {
      grouped();
      server({
        'GET /api/v1/orgs/:org/initiatives': listOf([ini('i1', 'Launch'), ini('i2', 'Growth')]),
        'GET /api/v1/orgs/:org/initiatives/:id/projects': (r: { params: Record<string, string> }) =>
          r.params.id === 'i1'
            ? { json: page([A]) }
            : { status: 500, json: { error: 'x', code: 'internal' } },
      });
      renderApp('/orbit/projects');
      expect(await screen.findByRole('group', { name: /^Alpha, / })).toBeInTheDocument();
      await act(async () => {});
      expect(screen.queryByText('No initiative')).toBeNull();
    });
  });

  it('does not fetch milestones in the table layout', async () => {
    const api = server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    expect(callsTo(api, 'GET', '/milestones')).toHaveLength(0);
    await act(async () => {});
  });
});
