import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Initiative } from '../../api/initiatives';
import { callsTo, joinServer, page } from '../../test/join';
import { projectOf } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';
import {
  groupInitiatives,
  initiativeProgress,
  nestInitiatives,
  parentOptions,
  quarterOf,
} from './initiativeText';

// LAUN-271: the Initiatives pages, the sidebar entry and the Organisation switch.

const I1 = '01c00000-0000-7000-8000-000000000001';
const I2 = '01c00000-0000-7000-8000-000000000002';
const P1 = '01a00000-0000-7000-8000-000000000001';
const P2 = '01a00000-0000-7000-8000-000000000002';

const rollup = (over: Partial<Initiative['rollup']> = {}): Initiative['rollup'] => ({
  projectCount: 0,
  directProjectCount: 0,
  states: { backlog: 0, planned: 0, started: 0, paused: 0, completed: 0, canceled: 0 },
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
  projectHealth: { onTrack: 0, atRisk: 0, offTrack: 0, none: 0 },
  ...over,
});

const init = (id: string, name: string, over: Partial<Initiative> = {}): Initiative => ({
  id,
  name,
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
  rollup: rollup(),
  version: 2,
  createdAt: '2026-10-01T00:00:00Z',
  updatedAt: '2026-10-01T00:00:00Z',
  archivedAt: null,
  parentId: null,
  childCount: 0,
  ...over,
});

const goal = init(I1, 'Ship v2', {
  status: 'active',
  owner: { id: 'u1', username: 'chen', name: 'Chen' },
  targetDate: '2026-12-31',
  rollup: rollup({ projectCount: 2, issueCounts: { total: 10, scope: 8, done: 4, started: 2, canceled: 0 } }),
});
const later = init(I2, 'Grow', { status: 'planned' });

const proj = (id: string, name: string) =>
  projectOf({
    id,
    name,
    description: '',
    content: '',
    contentTruncated: false,
    state: 'started' as const,
    lead: null,
    startDate: null,
    targetDate: null,
    teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
    labels: [],
    version: 1,
    createdAt: '2026-10-01T00:00:00Z',
    updatedAt: '2026-10-01T00:00:00Z',
    startedAt: null,
    completedAt: null,
    canceledAt: null,
    archivedAt: null,
    avatarUrl: null,
    emoji: null,
    issueCounts: { total: 4, scope: 4, done: 1, started: 1, canceled: 0 },
  });

function server(role: 'admin' | 'member' = 'admin', routes = {}, enabled = true) {
  return joinServer({
    role,
    routes: {
      'GET /api/v1/orgs/:org': () => ({
        json: {
          id: 'o1',
          slug: 'orbit',
          name: 'Orbit',
          role,
          createdAt: '2026-01-01T00:00:00Z',
          timeZone: 'UTC',
          defaultTeam: null,
          avatarUrl: null,
          initiativesEnabled: enabled,
        },
      }),
      'GET /api/v1/orgs/:org/initiatives': () => ({ json: page([goal, later]) }),
      'GET /api/v1/orgs/:org/initiatives/:id': (r) => ({
        json: r.params.id === I1 ? goal : later,
      }),
      'GET /api/v1/orgs/:org/initiatives/:id/projects': () => ({
        json: page([proj(P1, 'Alpha')]),
      }),
      'GET /api/v1/orgs/:org/initiatives/:id/updates': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/initiatives/:id/resources': () => ({
        json: {
          items: [
            {
              id: 'r1',
              label: 'Spec',
              url: 'https://example.com/spec',
              document: null,
              createdAt: '2026-10-01T00:00:00Z',
              updatedAt: '2026-10-01T00:00:00Z',
            },
          ],
        },
      }),
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([proj(P1, 'Alpha'), proj(P2, 'Beta')]) }),
      'GET /api/v1/orgs/:org/project-labels': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/products': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      ...routes,
    },
  });
}

beforeEach(() => localStorage.clear());

describe('helpers', () => {
  it('works out progress and quarters', () => {
    expect(initiativeProgress(goal)).toEqual({ done: 4, scope: 8, pct: 50 });
    expect(initiativeProgress(later).pct).toBe(0);
    expect(quarterOf('2026-11-20')).toBe('2026 Q4');
    expect(quarterOf('2026-01-01')).toBe('2026 Q1');
  });
  it('groups by status in the fixed order, by owner with "No owner" last', () => {
    expect(groupInitiatives([later, goal], 'status').map((g) => g.title)).toEqual(['Active', 'Planned']);
    expect(groupInitiatives([later, goal], 'owner').map((g) => g.title)).toEqual(['Chen', 'No owner']);
    expect(groupInitiatives([later, goal], 'targetDate').map((g) => g.title)).toEqual([
      '2026 Q4',
      'No target date',
    ]);
  });
});

describe('sidebar entry', () => {
  it('shows Initiatives only when the org switch is on', async () => {
    server('admin');
    renderApp('/orbit/projects');
    const nav = await screen.findByRole('navigation', { name: 'Primary' });
    expect(await within(nav).findByRole('link', { name: 'Initiatives' })).toHaveAttribute(
      'href',
      '/orbit/initiatives',
    );
  });
  it('shows no entry when the switch is off', async () => {
    server('admin', {}, false);
    renderApp('/orbit/projects');
    const nav = await screen.findByRole('navigation', { name: 'Primary' });
    await within(nav).findByRole('link', { name: 'Projects' });
    expect(within(nav).queryByRole('link', { name: 'Initiatives' })).toBeNull();
  });
});

describe('Initiatives list', () => {
  it('groups by status and links to the page', async () => {
    server('admin');
    renderApp('/orbit/initiatives');
    const active = await screen.findByRole('region', { name: 'Active' });
    expect(within(active).getByRole('link', { name: /Ship v2/ })).toHaveAttribute(
      'href',
      `/orbit/initiatives/${I1}`,
    );
    expect(within(active).getByRole('progressbar', { name: 'Ship v2 progress' })).toHaveAttribute(
      'aria-valuenow',
      '50',
    );
    expect(screen.getByRole('region', { name: 'Planned' })).toBeInTheDocument();
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Group by' }), 'owner');
    expect(screen.getByRole('region', { name: 'Chen' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'No owner' })).toBeInTheDocument();
  });

  it('gives a member no New initiative button', async () => {
    server('member');
    renderApp('/orbit/initiatives');
    await screen.findByRole('region', { name: 'Active' });
    expect(screen.queryByRole('button', { name: 'New initiative' })).toBeNull();
  });

  it('creates an initiative and opens it', async () => {
    const api = server('admin', {
      'POST /api/v1/orgs/:org/initiatives': () => ({ status: 201, json: init(I2, 'Brand new') }),
    });
    renderApp('/orbit/initiatives');
    await userEvent.click(await screen.findByRole('button', { name: 'New initiative' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Brand new');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Create initiative' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/orgs/orbit/initiatives')).toHaveLength(1));
    const call = callsTo(api, 'POST', '/orgs/orbit/initiatives')[0]!;
    expect(call.body).toEqual({ name: 'Brand new', status: 'planned' });
    expect(call.headers.get('Idempotency-Key')).toBeTruthy();
    await waitFor(() => expect(currentLocation.pathname).toBe(`/orbit/initiatives/${I2}`));
  });

  it('shows a fixed sentence for a refusal, never the server text', async () => {
    server('admin', {
      'POST /api/v1/orgs/:org/initiatives': () => ({
        status: 403,
        json: { error: 'RAW-SERVER-TEXT-MARKER', code: 'forbidden' },
      }),
    });
    renderApp('/orbit/initiatives');
    await userEvent.click(await screen.findByRole('button', { name: 'New initiative' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'X');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Create initiative' }));
    expect(await within(dlg).findByRole('alert')).toHaveTextContent('You need admin access');
    expect(document.body.textContent).not.toContain('RAW-SERVER-TEXT-MARKER');
  });
});

describe('Initiative page', () => {
  it('lists the documents of the initiative and creates one under it (LAUN-382)', async () => {
    let posted: Record<string, unknown> | undefined;
    const api = server('admin', {
      'GET /api/v1/orgs/:org/documents': () => ({ json: page([]) }),
      'POST /api/v1/orgs/:org/documents': (r: { body?: unknown }) => {
        posted = r.body as Record<string, unknown>;
        return { status: 201, json: {} };
      },
    });
    const user = userEvent.setup();
    renderApp(`/orbit/initiatives/${I1}`);
    expect(await screen.findByRole('heading', { name: 'Documents' })).toBeInTheDocument();
    await waitFor(() => expect(callsTo(api, 'GET', '/documents').length).toBeGreaterThan(0));
    expect(callsTo(api, 'GET', '/documents').at(-1)!.url.searchParams.get('initiative')).toBe(I1);
    await user.click(await screen.findByRole('button', { name: /New document/ }));
    await user.type(await screen.findByRole('textbox', { name: /Title/ }), 'Plan');
    await user.click(screen.getByRole('button', { name: /^Create/ }));
    await waitFor(() => expect(posted).toBeDefined());
    expect(posted).toMatchObject({ title: 'Plan', initiativeId: I1 });
  });

  it('shows the fields, the projects with progress and the resources with a safe link', async () => {
    server('admin');
    renderApp(`/orbit/initiatives/${I1}`);
    expect(await screen.findByRole('heading', { level: 1, name: /Ship v2/ })).toBeInTheDocument();
    const projects = await screen.findByRole('heading', { name: 'Projects' });
    expect(projects).toBeInTheDocument();
    expect(await screen.findByRole('link', { name: 'Alpha' })).toHaveAttribute(
      'href',
      `/orbit/projects/${P1}`,
    );
    expect(screen.getByText('2 projects')).toBeInTheDocument();
    const link = await screen.findByRole('link', { name: 'Spec' });
    expect(link).toHaveAttribute('href', 'https://example.com/spec');
    expect(link).toHaveAttribute('rel', 'noopener noreferrer');
    expect(link).toHaveAttribute('target', '_blank');
  });

  it('adds a project with addProjectIds and removes one with removeProjectIds', async () => {
    const api = server('admin', {
      'PATCH /api/v1/orgs/:org/initiatives/:id': () => ({ json: goal }),
    });
    renderApp(`/orbit/initiatives/${I1}`);
    await screen.findByRole('link', { name: 'Alpha' });
    await userEvent.selectOptions(await screen.findByRole('combobox', { name: 'Add a project' }), P2);
    await userEvent.click(screen.getByRole('button', { name: 'Add project' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', `/initiatives/${I1}`)).toHaveLength(1));
    expect(callsTo(api, 'PATCH', `/initiatives/${I1}`)[0]!.body).toEqual({ addProjectIds: [P2] });
    await userEvent.click(screen.getByRole('button', { name: 'Remove Alpha' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', `/initiatives/${I1}`)).toHaveLength(2));
    expect(callsTo(api, 'PATCH', `/initiatives/${I1}`)[1]!.body).toEqual({ removeProjectIds: [P1] });
  });

  it('adds a link resource and refuses a non-http link before the call', async () => {
    const api = server('admin', {
      'POST /api/v1/orgs/:org/initiatives/:id/resources': () => ({
        status: 201,
        json: {
          id: 'r2',
          label: 'Doc',
          url: 'https://example.com/d',
          document: null,
          createdAt: '',
          updatedAt: '',
        },
      }),
    });
    renderApp(`/orbit/initiatives/${I1}`);
    const form = await screen.findByRole('form', { name: 'Add a resource' });
    await userEvent.type(within(form).getByRole('textbox', { name: 'Resource label' }), 'Doc');
    await userEvent.type(within(form).getByRole('textbox', { name: 'Resource link' }), 'javascript:alert(1)');
    await userEvent.click(within(form).getByRole('button', { name: 'Add link' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('http:// or https://');
    expect(callsTo(api, 'POST', '/resources')).toHaveLength(0);
    await userEvent.clear(within(form).getByRole('textbox', { name: 'Resource link' }));
    await userEvent.type(
      within(form).getByRole('textbox', { name: 'Resource link' }),
      'https://example.com/d',
    );
    await userEvent.click(within(form).getByRole('button', { name: 'Add link' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/resources')).toHaveLength(1));
    expect(callsTo(api, 'POST', '/resources')[0]!.body).toEqual({
      label: 'Doc',
      url: 'https://example.com/d',
    });
  });

  it('gives a member no controls', async () => {
    server('member');
    renderApp(`/orbit/initiatives/${I1}`);
    await screen.findByRole('link', { name: 'Alpha' });
    expect(screen.queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Add project' })).toBeNull();
    expect(screen.queryByRole('form', { name: 'Add a resource' })).toBeNull();
  });

  it('archives with the version and deletes after asking', async () => {
    const api = server('admin', {
      'PATCH /api/v1/orgs/:org/initiatives/:id': () => ({ json: goal }),
      'DELETE /api/v1/orgs/:org/initiatives/:id': () => ({ status: 204 }),
    });
    renderApp(`/orbit/initiatives/${I1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Archive' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', `/initiatives/${I1}`)).toHaveLength(1));
    expect(callsTo(api, 'PATCH', `/initiatives/${I1}`)[0]!.body).toEqual({ archived: true, version: 2 });
    await userEvent.click(screen.getByRole('button', { name: 'Delete' }));
    const dlg = await screen.findByRole('dialog');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Delete initiative' }));
    await waitFor(() => expect(callsTo(api, 'DELETE', `/initiatives/${I1}`)).toHaveLength(1));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/initiatives'));
  });

  it('says Not found for a hidden or missing initiative (404)', async () => {
    server('member', {
      'GET /api/v1/orgs/:org/initiatives/:id': () => ({
        status: 404,
        json: { error: 'x', code: 'not_found' },
      }),
    });
    renderApp(`/orbit/initiatives/${I2}`);
    expect(await screen.findByText('Initiative not found')).toBeInTheDocument();
  });
});

describe('Organisation switch', () => {
  it('saves initiativesEnabled at once', async () => {
    const api = server(
      'admin',
      {
        'GET /api/v1/orgs/:org/onboarding': () => ({ json: { steps: [], remaining: 0, capabilities: [] } }),
        'PATCH /api/v1/orgs/:org': (r: { body: unknown }) => ({
          json: {
            id: 'o1',
            slug: 'orbit',
            name: 'Orbit',
            role: 'admin',
            createdAt: '2026-01-01T00:00:00Z',
            timeZone: 'UTC',
            defaultTeam: null,
            avatarUrl: null,
            ...(r.body as object),
          },
        }),
      },
      false,
    );
    renderApp('/orbit/settings/organisation');
    const sw = await screen.findByRole('switch', { name: 'Show Initiatives in the sidebar' });
    expect(sw).toHaveAttribute('aria-checked', 'false');
    await userEvent.click(sw);
    await waitFor(() => expect(callsTo(api, 'PATCH', '/orgs/orbit')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/orgs/orbit')[0]!.body).toEqual({ initiativesEnabled: true });
    await waitFor(() =>
      expect(screen.getByRole('switch', { name: 'Show Initiatives in the sidebar' })).toHaveAttribute(
        'aria-checked',
        'true',
      ),
    );
  });
});

// LAUN-272: initiative updates and health.
const upd = (id: string, over: Record<string, unknown> = {}) => ({
  id,
  initiativeId: I1,
  author: { id: 'u1', username: 'chen', name: 'Chen' },
  health: 'at_risk' as const,
  body: 'Slipping a week',
  createdAt: '2026-11-01T00:00:00Z',
  editedAt: null,
  editedHealthChanged: false,
  ...over,
});

describe('Initiative health and updates (LAUN-272)', () => {
  it('shows the health pill in the list, "No update" when none was posted', async () => {
    const withHealth = init(I1, 'Ship v2', { health: 'off_track', healthUpdatedAt: '2026-11-01T00:00:00Z' });
    server('admin', { 'GET /api/v1/orgs/:org/initiatives': () => ({ json: page([withHealth, later]) }) });
    renderApp('/orbit/initiatives');
    expect(await screen.findByText('Off track')).toBeInTheDocument();
    expect(screen.getByText('No update')).toBeInTheDocument();
  });

  it('lists the updates, posts one with an Idempotency-Key and offers edit and delete to the author only', async () => {
    const api = server('member', {
      'GET /api/v1/orgs/:org/initiatives/:id/updates': () => ({
        json: page([
          upd('u-mine'),
          upd('u-theirs', { author: { id: 'u9', username: 'ann', name: 'Ann' }, body: 'Fine' }),
        ]),
      }),
      'POST /api/v1/orgs/:org/initiatives/:id/updates': () => ({ status: 201, json: upd('u-new') }),
    });
    const user = userEvent.setup();
    renderApp(`/orbit/initiatives/${I1}`);
    expect(await screen.findByText('Slipping a week')).toBeInTheDocument();
    const mine = document.getElementById('update-u-mine')!;
    const theirs = document.getElementById('update-u-theirs')!;
    expect(within(mine).getByRole('button', { name: 'Edit' })).toBeInTheDocument();
    expect(within(mine).getByRole('button', { name: 'Delete' })).toBeInTheDocument();
    expect(within(theirs).queryByRole('button', { name: 'Edit' })).toBeNull();
    expect(within(theirs).queryByRole('button', { name: 'Delete' })).toBeNull();
    await user.selectOptions(screen.getByRole('combobox', { name: 'Health' }), 'off_track');
    await user.type(screen.getByRole('textbox', { name: 'Optional text' }), 'Blocked');
    await user.click(screen.getByRole('button', { name: 'Post update' }));
    await waitFor(() =>
      expect(callsTo(api, 'POST', `/orgs/orbit/initiatives/${I1}/updates`)).toHaveLength(1),
    );
    const call = callsTo(api, 'POST', `/orgs/orbit/initiatives/${I1}/updates`)[0]!;
    expect(call.body).toEqual({ health: 'off_track', body: 'Blocked' });
    expect(call.headers.get('Idempotency-Key')).toBeTruthy();
  });

  it('shows the project health counts of the active projects', async () => {
    const g = init(I1, 'Ship v2', {
      rollup: rollup({ projectCount: 3, projectHealth: { onTrack: 1, atRisk: 1, offTrack: 0, none: 1 } }),
    });
    server('admin', { 'GET /api/v1/orgs/:org/initiatives/:id': () => ({ json: g }) });
    renderApp(`/orbit/initiatives/${I1}`);
    expect(await screen.findByText('1 on track, 1 at risk, 1 no update')).toBeInTheDocument();
  });
});

describe('sub-initiatives (LAUN-273)', () => {
  const root = init('r', 'Root');
  const kid = init('k', 'Kid', { parentId: 'r' });
  const grandkid = init('g', 'Grandkid', { parentId: 'k' });
  const orphan = init('o', 'Orphan', { parentId: 'hidden' });

  it('nests children under their parent and puts a child of an absent parent at the top', () => {
    const rows = nestInitiatives([grandkid, orphan, kid, root], new Set());
    expect(rows.map((r) => [r.initiative.id, r.depth])).toEqual([
      ['o', 0],
      ['r', 0],
      ['k', 1],
      ['g', 2],
    ]);
    expect(rows.find((r) => r.initiative.id === 'r')?.children).toBe(1);
  });

  it('hides the descendants of a folded parent', () => {
    const rows = nestInitiatives([root, kid, grandkid], new Set(['k']));
    expect(rows.map((r) => r.initiative.id)).toEqual(['r', 'k']);
  });

  it('offers no parent that is itself, below it, or too deep', () => {
    const all = [root, kid, grandkid, init('x', 'X')];
    expect(parentOptions(all, 'r').map((i) => i.id)).toEqual(['x']);
    expect(parentOptions(all).map((i) => i.id)).toEqual(['r', 'k', 'g', 'x']);
    const deep = ['a', 'b', 'c', 'd', 'e'].map((id, n, arr) =>
      init(id, id, { parentId: n === 0 ? null : arr[n - 1] }),
    );
    // A new initiative cannot go under the fifth level.
    expect(parentOptions(deep).map((i) => i.id)).toEqual(['a', 'b', 'c', 'd']);
  });
  it('hides Add sub-initiative on a level-5 initiative and shows it one level up', async () => {
    const chain = ['a', 'b', 'c', 'd', 'e'].map((id, n, arr) =>
      init(id, `Lvl ${id}`, { parentId: n === 0 ? null : arr[n - 1] }),
    );
    server('admin', {
      'GET /api/v1/orgs/:org/initiatives': () => ({ json: page(chain) }),
      'GET /api/v1/orgs/:org/initiatives/:id': (r: { params: Record<string, string> }) => ({
        json: chain.find((c) => c.id === r.params.id)!,
      }),
    });
    renderApp('/orbit/initiatives/d');
    expect(await screen.findByRole('button', { name: 'Add sub-initiative' })).toBeInTheDocument();
  });

  it('shows no Add sub-initiative on level 5, once the list has loaded', async () => {
    const chain = ['a', 'b', 'c', 'd', 'e'].map((id, n, arr) =>
      init(id, `Lvl ${id}`, { parentId: n === 0 ? null : arr[n - 1] }),
    );
    server('admin', {
      'GET /api/v1/orgs/:org/initiatives': () => ({ json: page(chain) }),
      'GET /api/v1/orgs/:org/initiatives/:id': (r: { params: Record<string, string> }) => ({
        json: chain.find((c) => c.id === r.params.id)!,
      }),
    });
    renderApp('/orbit/initiatives/e');
    // The parent link carries the parent's name only after the list has loaded.
    expect(await screen.findByRole('link', { name: 'Lvl d' })).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Sub-initiatives' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Add sub-initiative' })).not.toBeInTheDocument();
  });

  it('tells a version conflict to reload, not to pick another parent', async () => {
    server('admin', {
      'PATCH /api/v1/orgs/:org/initiatives/:id': () => ({
        status: 409,
        json: { error: 'x', code: 'version_conflict' },
      }),
    });
    const user = userEvent.setup();
    renderApp(`/orbit/initiatives/${I1}`);
    await user.click(await screen.findByRole('button', { name: 'Edit' }));
    await user.selectOptions(await screen.findByLabelText('Parent initiative'), I2);
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText(/Reload the page and try again/)).toBeInTheDocument();
    expect(screen.queryByText(/This parent is not possible/)).not.toBeInTheDocument();
  });
});
