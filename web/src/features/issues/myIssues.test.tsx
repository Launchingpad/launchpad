import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi, states, team } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';
import type { Issue } from '../../api/types';
import {
  FOCUS_GROUPS,
  focusGroupOf,
  groupByFocus,
  isMyTab,
  myPlace,
  readMyTab,
  saveMyTab,
  tabQuery,
} from './myIssues';

// LAUN-292 (decisions-T61): the My Issues tabs and the focus order.

const st = (type: string): Issue['state'] => ({ ...states[0]!, type }) as Issue['state'];
const issue = (n: number, over: Partial<Issue> = {}) => makeIssue(n, over);
const none = { blocked: new Set<string>(), cycle: new Set<string>() };

describe('focus order', () => {
  it('puts each issue in the first group of the order', () => {
    const sets = { blocked: new Set(['i2', 'i9']), cycle: new Set(['i3', 'i9']) };
    expect(focusGroupOf(issue(1, { priority: 1 }), sets)).toBe('Urgent');
    expect(focusGroupOf(issue(9, { priority: 1 }), sets)).toBe('Urgent'); // urgent beats blocked and cycle
    expect(focusGroupOf(issue(2), sets)).toBe('Blocked');
    expect(focusGroupOf(issue(9), sets)).toBe('Blocked'); // blocked beats the cycle
    expect(focusGroupOf(issue(3), sets)).toBe('Current cycle');
    expect(focusGroupOf(issue(4, { state: st('started') }), sets)).toBe('Active');
    expect(focusGroupOf(issue(5, { state: st('triage') }), sets)).toBe('Triage');
    expect(focusGroupOf(issue(6, { state: st('backlog') }), sets)).toBe('Backlog');
    expect(focusGroupOf(issue(7, { state: st('unstarted') }), sets)).toBe('Backlog');
  });

  it('finished work is Done, even when urgent or blocked', () => {
    const sets = { blocked: new Set(['i1']), cycle: new Set(['i1']) };
    expect(focusGroupOf(issue(1, { priority: 1, state: st('completed') }), sets)).toBe('Done');
    expect(focusGroupOf(issue(1, { state: st('canceled') }), sets)).toBe('Done');
  });

  it('hides empty groups and keeps the order', () => {
    const groups = groupByFocus(
      [issue(1, { state: st('completed') }), issue(2, { state: st('backlog') }), issue(3, { priority: 1 })],
      none,
      'updated',
    );
    expect(groups.map((g) => g.name)).toEqual(['Urgent', 'Backlog', 'Done']);
    expect(groups.every((g) => g.plain)).toBe(true);
    expect(FOCUS_GROUPS).toEqual([
      'Urgent',
      'Blocked',
      'Current cycle',
      'Active',
      'Triage',
      'Backlog',
      'Done',
    ]);
  });
});

describe('tabs', () => {
  beforeEach(() => localStorage.clear());

  it('knows the four tabs and one place each (Assigned keeps the old place)', () => {
    expect(isMyTab('subscribed')).toBe(true);
    expect(isMyTab('other')).toBe(false);
    expect(myPlace('assigned')).toBe('mine');
    expect(myPlace('created')).toBe('mine:created');
    expect(tabQuery('created')).toEqual({ createdBy: 'me' });
    expect(tabQuery('subscribed')).toEqual({ subscriber: 'me' });
    expect(tabQuery('activity')).toEqual({ involved: 'me' });
    expect(tabQuery('assigned')).toEqual({});
  });

  it('remembers the last tab per org and person, and ignores a bad value', () => {
    expect(readMyTab('orbit', 'u1')).toBe('assigned');
    saveMyTab('orbit', 'u1', 'created');
    expect(readMyTab('orbit', 'u1')).toBe('created');
    expect(readMyTab('orbit', 'u2')).toBe('assigned');
    expect(readMyTab('other', 'u1')).toBe('assigned');
    localStorage.setItem('launchpad.mytab.v1:orbit:u1', 'bogus');
    expect(readMyTab('orbit', 'u1')).toBe('assigned');
  });
});

function setup(items: Issue[] = [issue(1), issue(2)]) {
  const sub: Record<string, { state: string; reasons: string[] }> = {};
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues': (r) => {
      const q = r.url.searchParams;
      if (q.get('blocked') === 'true') return { json: { items: [issue(2)], nextCursor: null } };
      if (q.get('cycle') === 'active') return { json: { items: [], nextCursor: null } };
      return { json: { items, nextCursor: null } };
    },
    'GET /api/v1/orgs/:org/issues/:issue/subscription': (r) => ({
      json: sub[r.params.issue!] ?? { state: 'default', reasons: ['creator'] },
    }),
    'PUT /api/v1/orgs/:org/issues/:issue/subscription': (r) => {
      const on = (r.body as { subscribed: boolean }).subscribed;
      sub[r.params.issue!] = { state: on ? 'subscribed' : 'muted', reasons: on ? ['manual'] : [] };
      return { json: sub[r.params.issue!] };
    },
    'DELETE /api/v1/orgs/:org/issues/:issue/subscription': (r) => {
      delete sub[r.params.issue!];
      return { status: 204 };
    },
  });
  return api;
}

const issueCalls = (api: ReturnType<typeof setup>) =>
  api.calls.filter((c) => c.method === 'GET' && c.url.pathname.endsWith('/issues'));

describe('the My issues page', () => {
  beforeEach(() => {
    localStorage.clear();
    document.cookie = 'odt_csrf=csrf-test; path=/';
  });

  it('Assigned groups the list in focus order and asks the server which issues are blocked', async () => {
    const api = setup();
    renderApp('/orbit/my-issues');
    await screen.findByText('Issue 1');
    expect(screen.getByRole('link', { name: 'Assigned' })).toHaveAttribute('aria-current', 'page');
    const groups = Array.from(document.querySelectorAll('section[data-group]')).map((s) =>
      s.getAttribute('data-group'),
    );
    expect(groups).toEqual(['Blocked', 'Backlog']);
    expect(issueCalls(api).some((c) => c.url.searchParams.get('blocked') === 'true')).toBe(true);
    expect(issueCalls(api).every((c) => c.url.searchParams.get('assignee') === 'me')).toBe(true);
  });

  it('the Created tab asks for createdBy=me, with no assignee lock, and is remembered', async () => {
    const api = setup();
    const { unmount } = renderApp('/orbit/my-issues');
    await screen.findByText('Issue 1');
    fireEvent.click(screen.getByRole('link', { name: 'Created' }));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/my-issues/created'));
    await waitFor(() =>
      expect(issueCalls(api).some((c) => c.url.searchParams.get('createdBy') === 'me')).toBe(true),
    );
    const created = issueCalls(api).filter((c) => c.url.searchParams.get('createdBy') === 'me');
    expect(created.every((c) => !c.url.searchParams.has('assignee'))).toBe(true);
    // a status list, not the focus groups
    expect(document.querySelector('section[data-group="Blocked"]')).toBeNull();
    unmount();
    // the next visit to /my-issues opens the same tab
    renderApp('/orbit/my-issues');
    await screen.findByRole('link', { name: 'Created' });
    expect(screen.getByRole('link', { name: 'Created' })).toHaveAttribute('aria-current', 'page');
  });

  it('Subscribed and Activity send their filters', async () => {
    const api = setup();
    renderApp('/orbit/my-issues/subscribed');
    await screen.findByText('Issue 1');
    expect(issueCalls(api).some((c) => c.url.searchParams.get('subscriber') === 'me')).toBe(true);
    fireEvent.click(screen.getByRole('link', { name: 'Activity' }));
    await waitFor(() =>
      expect(issueCalls(api).some((c) => c.url.searchParams.get('involved') === 'me')).toBe(true),
    );
  });

  it('an unknown tab goes to My issues', async () => {
    setup();
    renderApp('/orbit/my-issues/nonsense');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/my-issues'));
  });

  it('Shift+S subscribes the selected issues; Shift+U removes the row, or mutes when a reason holds', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/my-issues/created');
    await screen.findByText('Issue 1');
    fireEvent.click(screen.getAllByRole('checkbox')[0]!);
    fireEvent.click(screen.getAllByRole('checkbox')[1]!);
    const bar = screen.getByRole('status', { name: '' });
    expect(within(bar).getByText(/2 selected/)).toBeInTheDocument();
    await user.keyboard('S');
    await screen.findByText('Subscribed to 2 issues.');
    const puts = api.calls.filter((c) => c.method === 'PUT').map((c) => c.params.issue);
    expect(puts).toEqual(['ORB-1', 'ORB-2']);
    await user.keyboard('U');
    await screen.findByText('Unsubscribed from 2 issues.');
    // each issue has a stored manual row and no implicit reason: the row is deleted
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(2);
  });
});

describe('bulk subscription and the focus reads', () => {
  beforeEach(() => {
    localStorage.clear();
    document.cookie = 'odt_csrf=csrf-test; path=/';
  });

  type Sub = { state: string; reasons: string[] };
  function bulkApi(subs: Record<string, Sub>, opts: { failPut?: string } = {}) {
    return mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [issue(1), issue(2)], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues/:issue/subscription': (r) => ({ json: subs[r.params.issue!] }),
      'PUT /api/v1/orgs/:org/issues/:issue/subscription': (r) =>
        r.params.issue === opts.failPut
          ? { status: 500, json: { error: 'boom', code: 'internal' } }
          : { json: { state: 'subscribed', reasons: ['manual'] } },
      'DELETE /api/v1/orgs/:org/issues/:issue/subscription': () => ({ status: 204 }),
    });
  }
  const selectBoth = () => {
    fireEvent.click(screen.getAllByRole('checkbox')[0]!);
    fireEvent.click(screen.getAllByRole('checkbox')[1]!);
  };

  it('Shift+U mutes an issue with an implicit reason and skips one that is already muted', async () => {
    const api = bulkApi({
      'ORB-1': { state: 'default', reasons: ['assignee'] },
      'ORB-2': { state: 'muted', reasons: ['creator'] },
    });
    const user = userEvent.setup();
    renderApp('/orbit/my-issues/created');
    await screen.findByText('Issue 1');
    selectBoth();
    await user.keyboard('U');
    await screen.findByText('Unsubscribed from 2 issues.');
    const puts = api.calls.filter((c) => c.method === 'PUT');
    expect(puts.map((c) => [c.params.issue, c.body])).toEqual([['ORB-1', { subscribed: false }]]);
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
  });

  it('counts a failed issue and says so in an error toast', async () => {
    bulkApi({}, { failPut: 'ORB-2' });
    const user = userEvent.setup();
    renderApp('/orbit/my-issues/created');
    await screen.findByText('Issue 1');
    selectBoth();
    await user.keyboard('S');
    await screen.findByText('Subscribed to 1 issue. 1 could not be changed.');
  });

  it('typing in the search box does not subscribe', async () => {
    const api = bulkApi({});
    const user = userEvent.setup();
    renderApp('/orbit/my-issues/created');
    await screen.findByText('Issue 1');
    selectBoth();
    await user.click(screen.getByRole('searchbox'));
    await user.keyboard('SU');
    expect(api.calls.filter((c) => c.method === 'PUT' || c.method === 'DELETE')).toHaveLength(0);
    expect(screen.getByRole('searchbox')).toHaveValue('SU');
  });

  it('a tab switch drops the selection', async () => {
    bulkApi({});
    renderApp('/orbit/my-issues/created');
    await screen.findByText('Issue 1');
    selectBoth();
    expect(screen.getByText(/2 selected/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole('link', { name: 'Subscribed' }));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/my-issues/subscribed'));
    await waitFor(() => expect(screen.queryByText(/selected/)).not.toBeInTheDocument());
  });

  function focusApi(over: { failBlocked?: boolean; pages?: boolean }) {
    return mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues': (r) => {
        const q = r.url.searchParams;
        if (q.get('blocked') === 'true') {
          if (over.failBlocked) return { status: 500, json: { error: 'boom', code: 'internal' } };
          if (over.pages && !q.get('cursor')) return { json: { items: [issue(1)], nextCursor: 'c2' } };
          return { json: { items: [issue(2)], nextCursor: null } };
        }
        if (q.get('cycle') === 'active') return { json: { items: [], nextCursor: null } };
        return { json: { items: [issue(1), issue(2)], nextCursor: null } };
      },
    });
  }

  it('reads open issues only and follows the cursor past 250 ids', async () => {
    const api = focusApi({ pages: true });
    renderApp('/orbit/my-issues');
    await screen.findByText('Issue 1');
    await waitFor(() => expect(document.querySelector('section[data-group="Blocked"]')).not.toBeNull());
    const blocked = api.calls.filter((c) => c.url.searchParams.get('blocked') === 'true');
    expect(blocked.map((c) => c.url.searchParams.get('cursor'))).toEqual([null, 'c2']);
    for (const c of blocked) {
      expect(c.url.searchParams.get('stateType')).toBe('triage,backlog,unstarted,started');
      expect(c.url.searchParams.get('limit')).toBe('250');
    }
    // both pages count: issue 1 (page one) and issue 2 (page two) are Blocked
    const g = document.querySelector('section[data-group="Blocked"]')!;
    expect(within(g as HTMLElement).getByText('Issue 1')).toBeInTheDocument();
    expect(within(g as HTMLElement).getByText('Issue 2')).toBeInTheDocument();
  });

  it('a failed focus read falls back: the list still shows, with no Blocked group', async () => {
    focusApi({ failBlocked: true });
    renderApp('/orbit/my-issues');
    await screen.findByText('Issue 1');
    expect(document.querySelector('section[data-group="Blocked"]')).toBeNull();
    expect(document.querySelector('section[data-group="Backlog"]')).not.toBeNull();
  });
});
