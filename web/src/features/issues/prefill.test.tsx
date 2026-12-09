import { cleanup, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { parsePrefill, prefillPath, PREFILL_CAPS } from '../../lib/prefill';
import type { Cycle, Team } from '../../api/types';
import { baseRoutes, makeIssue, mockApi, states, team } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';

// LAUN-264: pre-filled create-issue links.

describe('parsePrefill', () => {
  const p = (q: string) => parsePrefill(new URLSearchParams(q));

  it('reads the known parameters', () => {
    expect(
      p(
        'title=Fix%20it&team=orb&priority=high&assignee=chen&labels=bug,%20ui&project=Site&cycle=3&status=Todo',
      ),
    ).toEqual({
      title: 'Fix it',
      team: 'ORB',
      priority: 2,
      assignee: 'chen',
      labels: ['bug', 'ui'],
      project: 'Site',
      cycle: '3',
      status: 'Todo',
    });
  });

  it('ignores unknown names and bad values', () => {
    expect(p('foo=1&priority=9&team=%3Cscript%3E&title=%20%20')).toEqual({});
    expect(p('priority=urgent').priority).toBe(1);
  });

  it('caps lengths, strips control characters and keeps text as text', () => {
    const long = 'x'.repeat(5000);
    const r = p(
      `title=${long}&description=${long}&labels=${Array.from({ length: 40 }, (_, i) => `l${i}`).join(',')}`,
    );
    expect([...r.title!].length).toBe(PREFILL_CAPS.title);
    expect([...r.description!].length).toBe(PREFILL_CAPS.description);
    expect(r.labels).toHaveLength(PREFILL_CAPS.labels);
    expect(p('title=a%00b%07c%0Ad').title).toBe('abc d');
    expect(p('title=%3Cimg%20src=x%20onerror=alert(1)%3E').title).toBe('<img src=x onerror=alert(1)>');
  });

  it('strips bidi and zero-width characters, keeps tab and newlines in the description', () => {
    const bad = '\u202eevil\u200b\u2066x\u2069\ufeff\u200f';
    expect(p(`title=${encodeURIComponent(bad)}`).title).toBe('evilx');
    expect(p(`labels=${encodeURIComponent(bad)}`).labels).toEqual(['evilx']);
    expect(p(`description=${encodeURIComponent('a\tb\r\nc\u202ed')}`).description).toBe('a\tb\r\ncd');
  });

  it('labels: one parameter is a comma list, repeated ones keep commas, and it round-trips', () => {
    expect(p('labels=a,b').labels).toEqual(['a', 'b']);
    expect(p('labels=a%2Cb&labels=c').labels).toEqual(['a,b', 'c']);
    for (const labels of [['a,b'], ['a,b', 'c'], ['a', 'b'], ['solo']]) {
      const path = prefillPath('orbit', { labels });
      expect(p(path.split('?')[1]!).labels).toEqual(labels);
    }
  });

  it('prefillPath round-trips', () => {
    const path = prefillPath('orbit', { title: 'A & B', team: 'ORB', priority: 3, labels: ['x y', 'z'] });
    expect(path.startsWith('/orbit/new?')).toBe(true);
    expect(p(path.split('?')[1]!)).toEqual({
      title: 'A & B',
      team: 'ORB',
      priority: 3,
      labels: ['x y', 'z'],
    });
  });
});

const ORB: Team = { ...team, cyclesEnabled: true };
const WEB: Team = { ...team, id: 'team2', key: 'WEB', name: 'Web', cyclesEnabled: true };
const cy = (n: number, teamRow: Team): Cycle => ({
  id: `cy${teamRow.key}${n}`,
  team: { id: teamRow.id, key: teamRow.key, name: teamRow.name },
  number: n,
  name: null,
  description: '',
  startsAt: '2026-10-11T00:00:00Z',
  endsAt: '2026-10-25T00:00:00Z',
  completedAt: null,
  createdAt: '2026-10-01T00:00:00Z',
  updatedAt: '2026-10-01T00:00:00Z',
  archivedAt: null,
});

function setup(path: string, over: Parameters<typeof makeIssue>[1] = {}, teamsGate?: Promise<void>) {
  const api = mockApi({
    ...baseRoutes([makeIssue(1, { title: 'Source issue', ...over })]),
    'GET /api/v1/orgs/:org/teams': async () => {
      if (teamsGate) await teamsGate;
      return { json: { items: [ORB, WEB], nextCursor: null } };
    },
    'GET /api/v1/orgs/:org/teams/:team/states': (r) =>
      // Like the server: a team the caller cannot see (SECRET) is 404, never its states. Answering them here let a
      // fast states reply beat the teams list and apply `status=` for the hidden team (LAUN-422).
      r.params.team !== 'ORB' && r.params.team !== 'WEB'
        ? { status: 404, json: { error: 'not found', code: 'not_found' } }
        : {
            json: {
              items:
                r.params.team === 'WEB'
                  ? [
                      { ...states[0]!, id: 'w1', name: 'Triage', teamId: 'team2' },
                      { ...states[1]!, id: 'w2', name: 'Doing', teamId: 'team2' },
                    ]
                  : states,
              nextCursor: null,
            },
          },
    'GET /api/v1/orgs/:org/projects': () => ({
      json: { items: [{ id: 'pr1', name: 'Alpha', state: 'started', teams: [] }], nextCursor: null },
    }),
    'GET /api/v1/orgs/:org/cycles': (r) => ({
      json: {
        items: [cy(3, r.url.searchParams.get('team') === 'WEB' ? WEB : ORB)],
        nextCursor: null,
      },
    }),
  });
  renderApp(path);
  return api;
}

beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
    configurable: true,
    get() {
      return (this as HTMLElement).parentNode;
    },
  });
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  delete (HTMLElement.prototype as { offsetParent?: unknown }).offsetParent;
});

const open = async () => screen.findByRole('dialog', { name: 'New issue' });
const btn = (d: HTMLElement, n: string | RegExp) => within(d).findByRole('button', { name: n });
const gone = (d: HTMLElement, n: RegExp) => within(d).queryByRole('button', { name: n });

describe('/:org/new', () => {
  it('opens the dialog filled in, with a notice, and leaves the URL clean', async () => {
    const user = userEvent.setup();
    setup(
      '/orbit/new?title=From%20a%20link&description=Body%20text&team=ORB&priority=2&assignee=chen&labels=bug&status=Todo&project=Alpha&cycle=3',
    );
    const d = await open();
    expect(within(d).getByRole('textbox', { name: 'Title' })).toHaveValue('From a link');
    expect(within(d).getByPlaceholderText('Add description…')).toHaveValue('Body text');
    await btn(d, 'Priority: High');
    await btn(d, 'Status: Todo');
    await btn(d, 'Assignee: Chen');
    await btn(d, 'Project: Alpha');
    await btn(d, 'Cycle: Cycle 3');
    expect(await within(d).findByText('bug')).toBeInTheDocument();
    expect(currentLocation.pathname).toBe('/orbit/issues');
    expect(within(d).getByText('Filled in from a link. Check it before you create.')).toHaveAttribute(
      'role',
      'status',
    );
    await user.type(within(d).getByRole('textbox', { name: 'Title' }), '!');
    expect(within(d).queryByText(/Filled in from a link/)).not.toBeInTheDocument();
  });

  it('shows no notice when the dialog is opened by hand', async () => {
    const user = userEvent.setup();
    setup('/orbit/issues');
    await screen.findByText('Source issue');
    await user.keyboard('c');
    const d = await open();
    expect(within(d).queryByText(/Filled in from a link/)).not.toBeInTheDocument();
  });

  it('honours a valid non-default team and its own state', async () => {
    setup('/orbit/new?team=WEB&status=Doing&project=Alpha&cycle=3');
    const d = await open();
    await within(d).findByText('WEB · Web');
    await btn(d, 'Status: Doing');
    await btn(d, 'Project: Alpha');
    await btn(d, 'Cycle: Cycle 3');
  });

  it('a hidden team applies no team-bound value and no assignee, and shows no name', async () => {
    const api = setup(
      '/orbit/new?title=T&team=SECRET&status=Todo&labels=bug&project=Alpha&cycle=3&assignee=chen',
    );
    const d = await open();
    expect(within(d).getByRole('textbox', { name: 'Title' })).toHaveValue('T');
    await within(d).findByText('ORB · Orbit');
    await btn(d, 'Status: Backlog');
    // let every list load (wait for the requests, not for a fixed time: LAUN-393), then check nothing was applied
    for (const tail of ['/projects', '/cycles']) {
      await waitFor(() => expect(api.calls.some((c) => c.url.pathname.endsWith(tail))).toBe(true));
    }
    await new Promise((r) => setTimeout(r, 100));
    expect(gone(d, /^Project: /)).toBeNull();
    expect(gone(d, /^Cycle: /)).toBeNull();
    expect(gone(d, /^Assignee: /)).toBeNull();
    expect(within(d).queryByText('bug')).not.toBeInTheDocument();
    expect(d.textContent).not.toMatch(/SECRET/);
  });

  it('a hidden team applies nothing while the teams list is still loading (LAUN-423)', async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const api = setup(
      '/orbit/new?title=T&team=SECRET&status=Todo&labels=bug&project=Alpha&cycle=3&assignee=chen',
      {},
      gate,
    );
    const d = await open();
    // the members list and the others arrive while the teams reply is held back
    for (const tail of ['/users', '/projects']) {
      await waitFor(() => expect(api.calls.some((c) => c.url.pathname.endsWith(tail))).toBe(true));
    }
    await new Promise((r) => setTimeout(r, 50));
    expect(gone(d, /^Assignee: /)).toBeNull();
    expect(gone(d, /^Project: /)).toBeNull();
    expect(d.textContent).not.toMatch(/SECRET/);
    release();
    await within(d).findByText('ORB · Orbit');
    await new Promise((r) => setTimeout(r, 50));
    expect(gone(d, /^Assignee: /)).toBeNull();
    expect(gone(d, /^Project: /)).toBeNull();
    expect(gone(d, /^Cycle: /)).toBeNull();
    expect(d.textContent).not.toMatch(/SECRET/);
  });

  it('a visible team applies the link once the teams list arrives (LAUN-423)', async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    setup('/orbit/new?title=T&team=ORB&project=Alpha&assignee=chen', {}, gate);
    const d = await open();
    expect(gone(d, /^Project: /)).toBeNull();
    release();
    await btn(d, 'Project: Alpha');
    await btn(d, /^Assignee: /);
  });

  it('unknown values leave the defaults', async () => {
    setup('/orbit/new?assignee=nobody&labels=ghost&status=Nope&project=Nope&cycle=99');
    const d = await open();
    await btn(d, 'Status: Backlog');
    await new Promise((r) => setTimeout(r, 50));
    expect(gone(d, /^Assignee: /)).toBeNull();
    expect(d.textContent).not.toMatch(/nobody|ghost|Nope/);
  });

  it('the palette copies a link that fills the same form when opened', async () => {
    const user = userEvent.setup();
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } });
    const over = {
      priority: 2 as const,
      priorityLabel: 'High' as const,
      assignee: { id: 'u1', username: 'chen', name: 'Chen' },
      state: { id: 's2', name: 'Todo', type: 'unstarted' as const, color: '#e2e2e2' },
      labels: [{ id: 'l1', name: 'bug', color: '#d6481f' }],
      projectId: 'pr1',
      cycleId: 'cyORB3',
    };
    setup('/orbit/issue/ORB-1', over);
    await screen.findByText('Source issue');
    await user.keyboard('{Control>}k{/Control}');
    await user.click(await screen.findByText('Copy pre-filled link'));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    const url = new URL(writeText.mock.calls[0]![0] as string);
    expect(url.pathname).toBe('/orbit/new');
    expect(url.searchParams.get('title')).toBe('Source issue');
    expect(url.searchParams.get('team')).toBe('ORB');
    cleanup();
    setup(url.pathname + url.search, over);
    const d = await open();
    expect(within(d).getByRole('textbox', { name: 'Title' })).toHaveValue('Source issue');
    await btn(d, 'Priority: High');
    await btn(d, 'Status: Todo');
    await btn(d, 'Assignee: Chen');
    await btn(d, 'Project: Alpha');
    await btn(d, 'Cycle: Cycle 3');
    expect(await within(d).findByText('bug')).toBeInTheDocument();
  });

  it('the palette has no copy-link action off an issue page', async () => {
    const user = userEvent.setup();
    setup('/orbit/issues');
    await screen.findByText('Source issue');
    await user.keyboard('{Control>}k{/Control}');
    await screen.findByText('Create issue');
    expect(screen.queryByText('Copy pre-filled link')).not.toBeInTheDocument();
  });

  it('a signed-out visit goes to login and remembers the link with its query', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/auth/session': () => ({ status: 401, json: { error: 'x', code: 'unauthenticated' } }),
      'GET /api/v1/me': () => ({ status: 401, json: { error: 'x', code: 'unauthenticated' } }),
    });
    renderApp('/orbit/new?title=Hello&team=ORB');
    await waitFor(() => expect(currentLocation.pathname).toBe('/login'));
    expect(currentLocation.state).toEqual({ from: '/orbit/new?title=Hello&team=ORB' });
  });
});

describe('drafts and pre-filled links (LAUN-266)', () => {
  it('a link neither reads nor overwrites the saved draft', async () => {
    mockApi({ ...baseRoutes([makeIssue(1)]) });
    const { writeDraft, issueDraftKey } = await import('../../lib/drafts');
    const key = issueDraftKey('u1', 'orbit');
    writeDraft(key, { title: 'My draft', description: '' });
    renderApp('/orbit/new?title=From%20link');
    const dialog = await screen.findByRole('dialog', { name: 'New issue' });
    const title = within(dialog).getByRole('textbox', { name: 'Title' });
    expect(title).toHaveValue('From link');
    expect(within(dialog).getByText(/Filled in from a link/)).toBeInTheDocument();
    expect(within(dialog).queryByText(/Draft restored/)).not.toBeInTheDocument();
    await userEvent.setup().type(title, ' more');
    expect(JSON.parse(localStorage.getItem(key)!).v.title).toBe('My draft');
  });
});
