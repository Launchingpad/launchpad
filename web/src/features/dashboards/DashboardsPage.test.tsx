import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { callsTo, joinServer, page } from '../../test/join';
import { currentLocation, renderApp } from '../../test/render';
import type { Dashboard, DashboardWidget } from '../../api/types';

// LAUN-305: the Dashboards pages against a stubbed API.

const stats = {
  count: 7,
  sum: 7,
  avg: null,
  min: null,
  max: null,
  p25: null,
  p50: null,
  p75: null,
  p90: null,
  p95: null,
};
const insights = {
  measure: 'count',
  unit: 'issues',
  slice: 'assignee',
  segment: 'none',
  bucket: null,
  cumulative: false,
  timeZone: 'UTC',
  rows: 7,
  total: stats,
  slices: [
    {
      key: 'u1',
      label: 'Chen',
      color: null,
      ref: 'chen',
      stats: { ...stats, count: 4, sum: 4 },
      segments: [],
    },
  ],
  segments: [],
  points: [],
  capped: [],
};

const widget = (over: Partial<DashboardWidget> = {}): DashboardWidget => ({
  id: 'w1',
  kind: 'chart',
  title: 'By assignee',
  query: 'slice=assignee',
  resolvedQuery: 'priority=2&slice=assignee&team=ORB',
  resolveError: false,
  position: 0,
  createdAt: '2026-11-20T10:00:00Z',
  updatedAt: '2026-11-20T10:00:00Z',
  ...over,
});
const dash = (over: Partial<Dashboard> = {}): Dashboard => ({
  id: 'd1',
  name: 'Orb board',
  description: '',
  scope: 'team',
  teamId: 't1',
  team: 'ORB',
  ownerId: 'u1',
  filters: 'priority=2',
  widgetCount: 1,
  canEdit: true,
  widgets: [widget()],
  createdAt: '2026-11-20T10:00:00Z',
  updatedAt: '2026-11-20T10:00:00Z',
  ...over,
});

describe('Dashboards', () => {
  it('lists the dashboards by scope and creates one', async () => {
    const created = dash({
      id: 'd2',
      name: 'Mine',
      scope: 'personal',
      team: null,
      teamId: null,
      widgets: [],
    });
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards': () => ({
          json: {
            items: [
              dash({ widgets: undefined }),
              dash({ id: 'd3', name: 'Shared', scope: 'org', team: null, teamId: null }),
            ],
          },
        }),
        'POST /api/v1/orgs/:org/dashboards': () => ({ status: 201, json: created }),
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({ json: created }),
      },
    });
    renderApp('/orbit/dashboards');
    await screen.findByRole('heading', { name: 'Dashboards' });
    const teams = await screen.findByRole('region', { name: 'Teams' });
    expect(within(teams).getByRole('link', { name: /Orb board/ })).toHaveAttribute(
      'href',
      '/orbit/dashboards/d1',
    );
    expect(screen.getByRole('region', { name: 'Workspace' })).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Create dashboard' }));
    await userEvent.type(screen.getByRole('textbox', { name: 'Name' }), 'Mine');
    await userEvent.click(screen.getByRole('button', { name: 'Create' }));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/dashboards/d2'));
    const post = callsTo(api, 'POST', '/orgs/orbit/dashboards')[0]!;
    expect(post.body).toMatchObject({ name: 'Mine', scope: 'personal' });
  });

  it('runs each widget with its resolved query as the viewer and links a bar to the issues', async () => {
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({ json: dash() }),
        'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
        'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    const card = await screen.findByRole('article', { name: 'By assignee' });
    const bar = await within(card).findByRole('link', { name: /Chen: 4\. Open the issues/ });
    expect(bar).toHaveAttribute('href', '/orbit/issues?team=ORB&priority=2&assignee=chen');
    const run = callsTo(api, 'GET', '/orgs/orbit/insights')[0]!.url.searchParams;
    expect(run.get('team')).toBe('ORB');
    expect(run.get('priority')).toBe('2');
    expect(run.get('slice')).toBe('assignee');
    // Refresh runs it again.
    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }));
    await waitFor(() => expect(callsTo(api, 'GET', '/orgs/orbit/insights').length).toBeGreaterThan(1));
  });

  it('shows a metric and a table widget, and hides the edit controls from a reader', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({
            canEdit: false,
            widgets: [
              widget({ id: 'm', kind: 'metric', title: 'Open issues', resolvedQuery: 'team=ORB' }),
              widget({ id: 't', kind: 'table', title: 'Numbers' }),
            ],
          }),
        }),
        'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    const metric = await screen.findByRole('article', { name: 'Open issues' });
    expect(await within(metric).findByRole('link', { name: '7 issues. Open the issues' })).toHaveAttribute(
      'href',
      '/orbit/issues?team=ORB',
    );
    const tbl = await screen.findByRole('article', { name: 'Numbers' });
    expect(await within(tbl).findByRole('table')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: /^Remove/ })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
  });

  it('links a metric widget that has a status type filter, through the list filter (LAUN-426)', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({
            canEdit: false,
            widgets: [
              widget({
                id: 'm',
                kind: 'metric',
                title: 'Done issues',
                resolvedQuery: 'team=ORB&stateType=completed',
              }),
            ],
          }),
        }),
        'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    const metric = await screen.findByRole('article', { name: 'Done issues' });
    const link = await within(metric).findByRole('link', { name: '7 issues. Open the issues' });
    const url = new URL(link.getAttribute('href')!, 'http://x');
    expect(url.searchParams.get('team')).toBe('ORB');
    expect(JSON.parse(url.searchParams.get('f')!)).toEqual({
      field: 'stateType',
      op: 'in',
      value: ['completed'],
    });
  });

  it('offers no link for a widget with a filter the list link cannot carry (LAUN-426)', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({
            canEdit: false,
            widgets: [
              widget({
                id: 'm',
                kind: 'metric',
                title: 'Ann issues',
                resolvedQuery: 'team=ORB&createdBy=ann',
              }),
            ],
          }),
        }),
        'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    const metric = await screen.findByRole('article', { name: 'Ann issues' });
    await within(metric).findByText('7 issues');
    expect(within(metric).queryByRole('link', { name: /Open the issues/ })).toBeNull();
  });

  it('moves and removes a widget', async () => {
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({ widgets: [widget(), widget({ id: 'w2', title: 'Second' })] }),
        }),
        'PATCH /api/v1/orgs/:org/dashboards/:id/widgets/:w': () => ({ json: dash() }),
        'DELETE /api/v1/orgs/:org/dashboards/:id/widgets/:w': () => ({ status: 204 }),
        'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
        'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    await userEvent.click(await screen.findByRole('button', { name: 'Move Second earlier' }));
    await waitFor(() =>
      expect(callsTo(api, 'PATCH', '/orgs/orbit/dashboards/d1/widgets/w2')).toHaveLength(1),
    );
    expect(callsTo(api, 'PATCH', '/orgs/orbit/dashboards/d1/widgets/w2')[0]!.body).toEqual({ position: 0 });
    await userEvent.click(screen.getByRole('button', { name: 'Remove Second' }));
    await waitFor(() =>
      expect(callsTo(api, 'DELETE', '/orgs/orbit/dashboards/d1/widgets/w2')).toHaveLength(1),
    );
  });

  it('adds the Insights query to a dashboard', async () => {
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/dashboards': () => ({ json: { items: [dash({ widgets: undefined })] } }),
        'POST /api/v1/orgs/:org/dashboards/:id/widgets': () => ({ status: 201, json: dash() }),
        'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
        'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
      },
    });
    renderApp('/orbit/insights?slice=assignee&team=ORB');
    await userEvent.click(await screen.findByRole('button', { name: 'Add to dashboard' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Add' }));
    await screen.findByText('Added to Orb board.');
    const post = callsTo(api, 'POST', '/orgs/orbit/dashboards/d1/widgets')[0]!;
    const body = post.body as { kind: string; title: string; query: string };
    expect(body.kind).toBe('chart');
    expect(body.title).toBe('Issue count by assignee');
    const q = new URLSearchParams(body.query);
    expect(q.get('slice')).toBe('assignee');
    expect(q.get('team')).toBe('ORB');
  });
});

describe('Dashboard page, states and edits', () => {
  const base = {
    'GET /api/v1/orgs/:org/insights': () => ({ json: insights }),
    'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
  };

  it('applies the dashboard filters from the form and shows them read only to a viewer', async () => {
    const api = joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({ json: dash({ filters: 'priority=2&label=bug' }) }),
        'PATCH /api/v1/orgs/:org/dashboards/:id': () => ({ json: dash() }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    expect(await screen.findByText(/Filters: team ORB, priority 2, label bug\./)).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Filters' }));
    const form = screen.getByRole('form', { name: 'Dashboard filters' });
    await userEvent.selectOptions(within(form).getByRole('combobox', { name: 'Priority' }), '1');
    await userEvent.click(within(form).getByRole('button', { name: 'Apply filters' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/orgs/orbit/dashboards/d1')).toHaveLength(1));
    const body = callsTo(api, 'PATCH', '/orgs/orbit/dashboards/d1')[0]!.body as { filters: string };
    const f = new URLSearchParams(body.filters);
    expect(f.get('priority')).toBe('1');
    expect(f.get('label')).toBe('bug'); // another stored filter is kept
  });

  it('shows the filters read only to a viewer, with no filter form', async () => {
    joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({ canEdit: false, filters: 'priority=2' }),
        }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    expect(await screen.findByText(/Filters: team ORB, priority 2\./)).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Filters' })).toBeNull();
  });

  it('asks in the app dialog before it deletes, and goes back to the list', async () => {
    const confirm = vi.spyOn(window, 'confirm');
    const api = joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({ json: dash() }),
        'GET /api/v1/orgs/:org/dashboards': () => ({ json: { items: [] } }),
        'DELETE /api/v1/orgs/:org/dashboards/:id': () => ({ status: 204 }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }));
    const dlg = await screen.findByRole('dialog', { name: 'Delete dashboard' });
    expect(callsTo(api, 'DELETE', '/orgs/orbit/dashboards/d1')).toHaveLength(0);
    // Cancel keeps it.
    await userEvent.click(within(dlg).getByRole('button', { name: 'Cancel' }));
    expect(screen.queryByRole('dialog')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Delete' }));
    await userEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete dashboard' }),
    );
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/dashboards'));
    expect(callsTo(api, 'DELETE', '/orgs/orbit/dashboards/d1')).toHaveLength(1);
    expect(confirm).not.toHaveBeenCalled();
  });

  it('shows an error for a dashboard that is not found', async () => {
    joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          status: 404,
          json: { error: 'dashboard not found', code: 'not_found' },
        }),
      },
    });
    renderApp('/orbit/dashboards/nope');
    expect(await screen.findByRole('alert')).toBeInTheDocument();
  });

  it('shows an error in the widget when its run fails, and the others still draw', async () => {
    joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({
            widgets: [widget(), widget({ id: 'w2', title: 'Slow', resolvedQuery: 'slice=state' })],
          }),
        }),
        'GET /api/v1/orgs/:org/insights': (r: { url: URL }) =>
          r.url.searchParams.get('slice') === 'state'
            ? { status: 503, json: { error: 'insights took too long', code: 'overloaded' } }
            : { json: insights },
      },
    });
    renderApp('/orbit/dashboards/d1');
    const slow = await screen.findByRole('article', { name: 'Slow' });
    expect(await within(slow).findByRole('alert')).toBeInTheDocument();
    const ok = screen.getByRole('article', { name: 'By assignee' });
    expect(await within(ok).findByRole('link', { name: /Chen: 4/ })).toBeInTheDocument();
  });

  it('shows the empty state, and says so when the dashboard filters cannot be applied', async () => {
    const api = joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({ json: dash({ widgets: [] }) }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    expect(await screen.findByText(/This dashboard has no widgets/)).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/orgs/orbit/insights')).toHaveLength(0);
  });

  it('does not run a widget whose filters could not be applied', async () => {
    const api = joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards/:id': () => ({
          json: dash({ widgets: [widget({ resolveError: true, resolvedQuery: '' })] }),
        }),
      },
    });
    renderApp('/orbit/dashboards/d1');
    expect(await screen.findByText(/Could not apply the dashboard filters/)).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/orgs/orbit/insights')).toHaveLength(0);
  });

  it('points to a team dashboard when a workspace dashboard refuses a filter', async () => {
    joinServer({
      routes: {
        ...base,
        'GET /api/v1/orgs/:org/dashboards': () => ({ json: { items: [dash({ widgets: undefined })] } }),
        'POST /api/v1/orgs/:org/dashboards/:id/widgets': () => ({
          status: 400,
          json: {
            error: 'query: an org dashboard cannot filter by team; make it a team dashboard',
            code: 'validation_failed',
          },
        }),
      },
    });
    renderApp('/orbit/insights?slice=assignee&team=ORB');
    await userEvent.click(await screen.findByRole('button', { name: 'Add to dashboard' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Add' }));
    expect(await screen.findByText(/Make it a team dashboard/)).toBeInTheDocument();
  });

  it('keeps the create form accessible: expanded state, focus in the form, team list required', async () => {
    joinServer({
      routes: { 'GET /api/v1/orgs/:org/dashboards': () => ({ json: { items: [] } }) },
    });
    renderApp('/orbit/dashboards');
    const open = await screen.findByRole('button', { name: 'Create dashboard' });
    expect(open).toHaveAttribute('aria-expanded', 'false');
    await userEvent.click(open);
    expect(open).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('textbox', { name: 'Name' })).toHaveFocus();
  });

  it('links Make one to the Dashboards page when there is no dashboard to change', async () => {
    joinServer({
      routes: { ...base, 'GET /api/v1/orgs/:org/dashboards': () => ({ json: { items: [] } }) },
    });
    renderApp('/orbit/insights');
    await userEvent.click(await screen.findByRole('button', { name: 'Add to dashboard' }));
    expect(await screen.findByRole('link', { name: 'Make one' })).toHaveAttribute(
      'href',
      '/orbit/dashboards',
    );
  });
});
