import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { callsTo, joinServer, page } from '../../test/join';
import { projectOf, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { SCOPED_TIMELINE_KEY } from './ScopedTimeline';

// LAUN-370 (decisions-T139): the team timeline page and the initiative timeline.

const proj = (id: string, name: string, teamKey: string, over = {}) =>
  projectOf({
    id,
    name,
    state: 'started' as const,
    startDate: '2026-11-02',
    targetDate: '2026-11-20',
    teams: [{ id: `t-${teamKey}`, key: teamKey, name: teamKey }],
    ...over,
  });

const ORB_P = proj('p1', 'Alpha', 'ORB');
const OTHER_P = proj('p2', 'Beta', 'OTH');
const I1 = '01c00000-0000-7000-8000-000000000001';

function server(routes: Record<string, Handler> = {}) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([ORB_P, OTHER_P]) }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/project-labels': () => ({ json: page([]) }),
      ...routes,
    },
  });
}

beforeEach(() => localStorage.clear());

describe('team timeline page', () => {
  it('draws only the projects of the team', async () => {
    server();
    renderApp('/orbit/team/ORB/timeline');
    expect(await screen.findByRole('group', { name: /^Alpha/ })).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: /^Beta/ })).toBeNull();
    expect(screen.getByRole('table', { name: 'Project timeline, as a table' })).toBeInTheDocument();
  });

  it('an unknown or hidden team key is "Team not found", never a list', async () => {
    server();
    renderApp('/orbit/team/NOPE/timeline');
    expect(await screen.findByText('Team not found')).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: /^Alpha/ })).toBeNull();
  });

  it('remembers the zoom in the browser, not on the server', async () => {
    const api = server();
    renderApp('/orbit/team/ORB/timeline');
    await screen.findByRole('group', { name: /^Alpha/ });
    await userEvent.click(screen.getByRole('button', { name: 'Month' }));
    await waitFor(() => expect(JSON.parse(localStorage.getItem(SCOPED_TIMELINE_KEY)!).zoom).toBe('month'));
    expect(api.calls.filter((c) => c.method !== 'GET' && !c.url.pathname.includes('/auth'))).toHaveLength(0);
  });

  it('is linked from the team in the sidebar', async () => {
    server();
    renderApp('/orbit/team/ORB/timeline');
    expect(await screen.findByRole('link', { name: 'Timeline of ORB' })).toBeInTheDocument();
  });
});

const MS = (date: string) => ({
  id: 'm1',
  projectId: 'p1',
  name: 'Beta gate',
  description: '',
  targetDate: date,
  sortOrder: 1,
  createdAt: '',
  updatedAt: '',
  archivedAt: null,
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
});

// A server whose milestone reads show the stored date; after `hang` is set a read never answers, so only the cache can show it.
function msServer() {
  let stored = '2026-11-08';
  let hang = false;
  const api = server({
    'GET /api/v1/orgs/:org/milestones': () =>
      hang ? new Promise<never>(() => {}) : { json: page([MS(stored)]) },
    'PATCH /api/v1/orgs/:org/milestones/:milestone': (r) => {
      stored = (r.body as { targetDate: string }).targetDate;
      hang = true;
      return { json: MS(stored) };
    },
  });
  return { api, release: () => (hang = false) };
}

describe('milestone move on a page (LAUN-370)', () => {
  it('keeps the new date right after the PATCH, before any refetch, and is case blind for the team key', async () => {
    msServer();
    renderApp('/orbit/team/orb/timeline');
    const m = await screen.findByRole('button', { name: /^Milestone Beta gate, 8 Nov 2026/ });
    m.focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    await screen.findByText(/Moved milestone Beta gate to 9 Nov 2026/);
    expect(screen.getByRole('button', { name: /^Milestone Beta gate, 9 Nov 2026/ })).toBeInTheDocument();
  });

  it('an older Undo is dropped once the milestone moved again, and a busy Undo says so', async () => {
    let stored = '2026-11-08';
    const api = server({
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([MS(stored)]) }),
      'PATCH /api/v1/orgs/:org/milestones/:milestone': (r) => {
        stored = (r.body as { targetDate: string }).targetDate;
        return { json: MS(stored) };
      },
    });
    renderApp('/orbit/team/ORB/timeline');
    const m = await screen.findByRole('button', { name: /^Milestone Beta gate, 8 Nov 2026/ });
    m.focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    await screen.findByText(/Moved milestone Beta gate to 9 Nov 2026/);
    const m2 = await screen.findByRole('button', { name: /^Milestone Beta gate, 9 Nov 2026/ });
    m2.focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    await screen.findByText(/Moved milestone Beta gate to 10 Nov 2026/);
    await userEvent.click(screen.getAllByRole('button', { name: 'Undo' })[0]!);
    await screen.findByText(/was moved again, so this Undo was skipped/);
    expect(callsTo(api, 'PATCH', '/milestones/m1')).toHaveLength(2);
    expect(stored).toBe('2026-11-10');
  });
});

describe('initiative timeline', () => {
  it('shows the initiative projects on request only', async () => {
    const api = server({
      'GET /api/v1/orgs/:org/initiatives/:id': () => ({ json: INIT }),
      'GET /api/v1/orgs/:org/initiatives/:id/projects': () => ({ json: page([ORB_P]) }),
      'GET /api/v1/orgs/:org/initiatives/:id/updates': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/initiatives/:id/resources': () => ({ json: { items: [] } }),
    });
    renderApp(`/orbit/initiatives/${I1}`);
    const btn = await screen.findByRole('button', { name: 'Show timeline' });
    expect(callsTo(api, 'GET', '/milestones')).toHaveLength(0);
    await userEvent.click(btn);
    expect(await screen.findByRole('group', { name: /^Alpha/ })).toBeInTheDocument();
    expect(screen.queryByRole('group', { name: /^Beta/ })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Hide timeline' }));
    expect(screen.queryByTestId('scoped-timeline')).toBeNull();
  });
});

describe('project drag on the initiative timeline (LAUN-370)', () => {
  it('keeps the new dates after the save, with no event stream and no refetch answer', async () => {
    let hang = false;
    const api = server({
      'GET /api/v1/orgs/:org/initiatives/:id': () => ({ json: INIT }),
      'GET /api/v1/orgs/:org/initiatives/:id/projects': () =>
        hang ? new Promise<never>(() => {}) : { json: page([ORB_P]) },
      'GET /api/v1/orgs/:org/initiatives/:id/updates': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/initiatives/:id/resources': () => ({ json: { items: [] } }),
      'PATCH /api/v1/orgs/:org/projects/:project': (r) => {
        hang = true;
        return { json: { ...ORB_P, version: 9, ...(r.body as object) } };
      },
    });
    renderApp(`/orbit/initiatives/${I1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Show timeline' }));
    const bar = await screen.findByRole('group', { name: /^Alpha, 2 Nov 2026 to 20 Nov 2026/ });
    bar.focus();
    await userEvent.keyboard('{ArrowRight}{Enter}');
    await screen.findByText(/Moved Alpha to 3 Nov 2026 to 21 Nov 2026/);
    expect(screen.getByRole('group', { name: /^Alpha, 3 Nov 2026 to 21 Nov 2026/ })).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/projects/p1')).toHaveLength(1);
  });
});

const INIT = {
  id: I1,
  name: 'Ship v2',
  description: '',
  content: '',
  contentTruncated: false,
  status: 'active',
  priority: null,
  priorityLabel: 'No priority',
  owner: null,
  team: null,
  targetDate: null,
  emoji: null,
  health: null,
  healthUpdatedAt: null,
  labels: [],
  rollup: {
    projectCount: 1,
    states: { backlog: 0, planned: 0, started: 1, paused: 0, completed: 0, canceled: 0 },
    issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
    projectHealth: { onTrack: 0, atRisk: 0, offTrack: 0, none: 1 },
  },
  version: 2,
  createdAt: '2026-10-01T00:00:00Z',
  updatedAt: '2026-10-01T00:00:00Z',
  archivedAt: null,
};
