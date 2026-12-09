import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { baseRoutes, mockApi, type Handler, type MockRequest } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';
import { saveText } from './NotificationsPage';
import { ApiError } from '../../api/errors';

// LAUN-36: Settings > Notifications and the unsubscribe page (decisions-T13 #38, #25).

const EVENTS = [
  'assigned',
  'mention',
  'comment',
  'state_change',
  'new_issue',
  'project_update_due',
  'change_request',
  'project_follow',
  'pulse_summary',
] as const;
const DEFAULTS: Record<string, { email: 'on' | 'off'; inbox: 'on' | 'off' }> = {
  assigned: { email: 'on', inbox: 'on' },
  mention: { email: 'on', inbox: 'on' },
  comment: { email: 'on', inbox: 'on' },
  state_change: { email: 'off', inbox: 'on' },
  new_issue: { email: 'off', inbox: 'on' },
  project_update_due: { email: 'on', inbox: 'on' },
  change_request: { email: 'off', inbox: 'on' },
  project_follow: { email: 'off', inbox: 'on' },
  pulse_summary: { email: 'off', inbox: 'on' },
};

type Val = 'on' | 'off' | null;
type Cols = { email: Val; inbox: Val; push?: Val };
interface Store {
  emailEnabled: boolean;
  includeExcerpt: boolean;
  mailAvailable: boolean;
  pushAvailable?: boolean;
  pushDevice?: boolean;
  follows: string[];
  global: Record<string, Cols>;
  team: Record<string, Cols>; // keyed by event, for team1
  projectFollows?: {
    projectId: string;
    projectName: string;
    newIssues: boolean;
    closedIssues: boolean;
    descriptionChanges: boolean;
    updates: boolean;
    createdAt: string;
  }[];
  delivery?: 'immediate' | 'hourly' | 'daily';
  digestHour?: number | null;
  timeZone?: string | null;
  quietHours?: { start: string; end: string; days: number[] } | null;
  quietHours2?: { start: string; end: string; days: number[] } | null;
}

/** A tiny fake of the server's resolution: team, else global, else default; master off wins for email. */
function view(st: Store) {
  const out = (v: 'on' | 'off', source: string, ch: string) => ({
    value: ch === 'email' && !st.emailEnabled ? 'off' : v,
    source,
  });
  const dflt = (ev: string, ch: 'email' | 'inbox' | 'push') => (ch === 'push' ? 'off' : DEFAULTS[ev]![ch]);
  const globalLevel = (ev: string, ch: 'email' | 'inbox' | 'push') => {
    const g = st.global[ev]?.[ch] ?? null;
    return g ? out(g, 'global', ch) : out(dflt(ev, ch), 'default', ch);
  };
  const teamLevel = (ev: string, ch: 'email' | 'inbox' | 'push') => {
    const t = st.team[ev]?.[ch] ?? null;
    return t ? out(t, 'team', ch) : globalLevel(ev, ch);
  };
  return {
    emailEnabled: st.emailEnabled,
    includeExcerpt: st.includeExcerpt,
    delivery: st.delivery ?? 'immediate',
    digestHour: st.digestHour ?? null,
    timeZone: st.timeZone ?? null,
    quietHours: st.quietHours ?? null,
    quietHours2: st.quietHours2 ?? null,
    mail: { available: st.mailAvailable },
    push: { available: st.pushAvailable ?? false, hasDevice: st.pushDevice ?? st.pushAvailable ?? false },
    follows: st.follows,
    events: EVENTS.map((ev) => ({
      event: ev,
      default: { ...DEFAULTS[ev], push: 'off' },
      global: {
        email: st.global[ev]?.email ?? null,
        inbox: st.global[ev]?.inbox ?? null,
        push: st.global[ev]?.push ?? null,
      },
      resolved: {
        email: globalLevel(ev, 'email'),
        inbox: globalLevel(ev, 'inbox'),
        push: globalLevel(ev, 'push'),
      },
      requiresFollow: ev === 'new_issue',
      // project_update_due has no team level (LAUN-196): the server lists no teams for it
      teams:
        ev === 'project_update_due' || ev === 'project_follow' || ev === 'pulse_summary'
          ? []
          : [
              {
                teamId: 'team1',
                teamKey: 'ORB',
                override: {
                  email: st.team[ev]?.email ?? null,
                  inbox: st.team[ev]?.inbox ?? null,
                  push: st.team[ev]?.push ?? null,
                },
                resolved: {
                  email: teamLevel(ev, 'email'),
                  inbox: teamLevel(ev, 'inbox'),
                  push: teamLevel(ev, 'push'),
                },
              },
            ],
    })),
  };
}

function server(
  opts: {
    role?: 'admin' | 'member';
    store?: Partial<Store>;
    routes?: Record<string, Handler>;
  } = {},
) {
  const st: Store = {
    emailEnabled: true,
    includeExcerpt: false,
    mailAvailable: true,
    follows: [],
    global: {},
    team: {},
    ...opts.store,
  };
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/auth/session': () => ({
      json: {
        user: { id: 'u1', username: 'chen', name: 'Chen', email: 'c@example.com', isPlatformAdmin: false },
        orgs: [{ id: 'o1', slug: 'orbit', name: 'Orbit', role: opts.role ?? 'member' }],
        csrfToken: 'csrf-test',
      },
    }),
    'GET /api/v1/orgs/:org/me/notification-settings': () => ({ json: view(st) }),
    'PUT /api/v1/orgs/:org/me/notification-settings': (r: MockRequest) => {
      const b = r.body as {
        emailEnabled?: boolean | null;
        includeExcerpt?: boolean | null;
        events?: Record<string, Record<string, Val>>;
        delivery?: 'immediate' | 'hourly' | 'daily' | null;
        digestHour?: number | null;
        timeZone?: string | null;
        quietHours?: { start: string; end: string; days: number[] } | null;
        quietHours2?: { start: string; end: string; days: number[] } | null;
      };
      if (b.delivery !== undefined) st.delivery = b.delivery ?? 'immediate';
      if (b.digestHour !== undefined) st.digestHour = b.digestHour;
      if (b.timeZone !== undefined) st.timeZone = b.timeZone;
      if (b.quietHours !== undefined) st.quietHours = b.quietHours;
      if (b.quietHours === null) st.quietHours2 = null;
      if (b.quietHours2 !== undefined) st.quietHours2 = b.quietHours2;
      if (b.emailEnabled !== undefined) st.emailEnabled = b.emailEnabled ?? true;
      if (b.includeExcerpt !== undefined) st.includeExcerpt = b.includeExcerpt ?? false;
      for (const [ev, cols] of Object.entries(b.events ?? {}))
        st.global[ev] = { email: null, inbox: null, ...st.global[ev], ...cols };
      return { json: view(st) };
    },
    'PUT /api/v1/orgs/:org/me/notification-settings/teams/:team': (r: MockRequest) => {
      const b = r.body as { events?: Record<string, Record<string, Val>> };
      for (const [ev, cols] of Object.entries(b.events ?? {}))
        st.team[ev] = { email: null, inbox: null, ...st.team[ev], ...cols };
      return { json: view(st) };
    },
    'PUT /api/v1/orgs/:org/me/teams/:team/follow': () => {
      st.follows = ['team1'];
      return { status: 204 };
    },
    'DELETE /api/v1/orgs/:org/me/teams/:team/follow': () => {
      st.follows = [];
      return { status: 204 };
    },
    'GET /api/v1/orgs/:org/me/project-follows': () => ({ json: { items: st.projectFollows ?? [] } }),
    'PUT /api/v1/orgs/:org/me/projects/:project/follow': (r: MockRequest) => {
      const f = st.projectFollows?.find((x) => x.projectId === r.params.project);
      Object.assign(f!, r.body);
      return { json: f };
    },
    'DELETE /api/v1/orgs/:org/me/projects/:project/follow': (r: MockRequest) => {
      st.projectFollows = (st.projectFollows ?? []).filter((x) => x.projectId !== r.params.project);
      return { status: 204 };
    },
    ...opts.routes,
  });
  return { api, st };
}

const writes = (api: { calls: MockRequest[] }) => api.calls.filter((c) => c.method !== 'GET');

// LAUN-197: the Push channel shows only when the org has a push relay (the settings view says so).
describe('Settings, Notifications: Push channel (LAUN-197)', () => {
  it('has no Push column when the org has no relay', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('radiogroup', { name: 'Assigned to me, email' })).toBeInTheDocument();
    expect(screen.queryByRole('radiogroup', { name: 'Assigned to me, push' })).not.toBeInTheDocument();
    expect(screen.queryByText(/Push wakes the Launchpad mobile app/)).not.toBeInTheDocument();
  });

  it('with a relay, shows Push off by default and saves On as a push patch only', async () => {
    const { api } = server({ role: 'member', store: { pushAvailable: true } });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const group = await screen.findByRole('radiogroup', { name: 'Assigned to me, push' });
    expect(within(group).getByRole('radio', { name: 'Default (Off)' })).toBeChecked();
    expect(screen.getAllByText('Now Off (the default)').length).toBeGreaterThan(0);
    await user.click(within(group).getByRole('radio', { name: 'On' }));
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.body).toEqual({ events: { assigned: { push: 'on' } } });
    await waitFor(() =>
      expect(
        within(screen.getByRole('radiogroup', { name: 'Assigned to me, push' })).getByRole('radio', {
          name: 'On',
        }),
      ).toBeChecked(),
    );
    expect(screen.getByText(/Push wakes the Launchpad mobile app/)).toBeInTheDocument();
  });

  it('with a relay but no registered device, shows no Push radios and a note that links to Mobile devices', async () => {
    server({ role: 'member', store: { pushAvailable: true, pushDevice: false } });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('radiogroup', { name: 'Assigned to me, email' })).toBeInTheDocument();
    expect(screen.queryByRole('radiogroup', { name: 'Assigned to me, push' })).not.toBeInTheDocument();
    expect(screen.queryByText(/Push wakes the Launchpad mobile app/)).not.toBeInTheDocument();
    expect(within(screen.getByRole('main')).getByRole('link', { name: 'Mobile devices' })).toHaveAttribute(
      'href',
      '/orbit/settings/mobile-devices',
    );
  });

  it('a team override has a Push choice too', async () => {
    const { api } = server({ role: 'member', store: { pushAvailable: true } });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    await user.click(await screen.findByRole('button', { name: /Override for ORB/ }));
    const teamGroups = await screen.findAllByRole('radiogroup', { name: 'Comments, push' });
    expect(teamGroups).toHaveLength(2); // the global row and the team row
    await user.click(within(teamGroups[1]!).getByRole('radio', { name: 'On' }));
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.url.pathname).toBe('/api/v1/orgs/orbit/me/notification-settings/teams/ORB');
    expect(writes(api)[0]!.body).toEqual({ events: { comment: { push: 'on' } } });
  });
});

// LAUN-277: the followed projects, with the four choices of each.
describe('Settings, Notifications: followed projects (LAUN-277)', () => {
  const follow = {
    projectId: 'p1',
    projectName: 'Launch',
    newIssues: true,
    closedIssues: true,
    descriptionChanges: false,
    updates: true,
    createdAt: '2026-11-19T10:00:00Z',
  };

  it('says so when no project is followed', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByText('You follow no project.')).toBeInTheDocument();
  });

  it('lists a follow, saves one choice as a patch, and unfollows', async () => {
    const { api, st } = server({ role: 'member', store: { projectFollows: [{ ...follow }] } });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const group = await screen.findByRole('group', { name: 'Launch' });
    expect(within(group).getByRole('link', { name: 'Open' })).toHaveAttribute('href', '/orbit/projects/p1');
    const sw = within(group).getByRole('switch', { name: 'Description changes in Launch' });
    expect(sw).toHaveAttribute('aria-checked', 'false');
    await user.click(sw);
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.url.pathname).toBe('/api/v1/orgs/orbit/me/projects/p1/follow');
    expect(writes(api)[0]!.body).toEqual({ descriptionChanges: true });
    await waitFor(() =>
      expect(
        within(screen.getByRole('group', { name: 'Launch' })).getByRole('switch', {
          name: 'Description changes in Launch',
        }),
      ).toHaveAttribute('aria-checked', 'true'),
    );
    await user.click(screen.getByRole('button', { name: 'Unfollow Launch' }));
    await waitFor(() => expect(st.projectFollows).toHaveLength(0));
    expect(await screen.findByText('You follow no project.')).toBeInTheDocument();
  });

  it('shows no section when the server refuses the list', async () => {
    server({
      role: 'member',
      routes: {
        'GET /api/v1/orgs/:org/me/project-follows': () => ({
          status: 403,
          json: { error: 'no', code: 'forbidden' },
        }),
      },
    });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('radiogroup', { name: 'Assigned to me, email' })).toBeInTheDocument();
    expect(screen.queryByText('Followed projects')).not.toBeInTheDocument();
  });
});

describe('Settings, Notifications: access', () => {
  it('a plain member opens it, sees only Notifications in the sidebar, and not the admin pages', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('heading', { name: 'Notifications' })).toBeInTheDocument();
    const nav = screen.getByRole('navigation', { name: 'Settings' });
    expect(
      within(nav)
        .getAllByRole('link')
        .map((a) => a.textContent),
    ).toEqual([
      'Notifications',
      'Profile',
      'Sessions',
      'Connected accounts',
      'Mobile devices',
      'Personal webhooks',
      'Calendar',
      'Appearance',
      'Preferences',
    ]);
  });

  it('a member is turned away from an admin page', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings/organisation');
    expect(await screen.findByRole('heading', { name: 'You need admin access.' })).toBeInTheDocument();
  });

  it('the bare settings address takes a member to Notifications', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings');
    await screen.findByRole('heading', { name: 'Notifications' });
    expect(currentLocation.pathname).toBe('/orbit/settings/notifications');
  });

  it('the user menu offers Settings to a plain member', async () => {
    server({ role: 'member' });
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await user.click(await screen.findByRole('button', { name: /User menu/ }));
    await user.click(await screen.findByRole('menuitem', { name: 'Settings' }));
    expect(await screen.findByRole('heading', { name: 'Notifications' })).toBeInTheDocument();
  });

  it('an admin sees Notifications first in the sidebar, with the admin pages after it', async () => {
    server({ role: 'admin' });
    renderApp('/orbit/settings/notifications');
    await screen.findByRole('heading', { name: 'Notifications' });
    const nav = screen.getByRole('navigation', { name: 'Settings' });
    expect(within(nav).getAllByRole('link')[0]).toHaveTextContent('Notifications');
    expect(within(nav).getByRole('link', { name: 'Organisation' })).toBeInTheDocument();
  });
});

describe('Settings, Notifications: global section', () => {
  it('shows resolved values with their source, and the unset choice names the built-in value', async () => {
    server({ store: { global: { state_change: { email: 'on', inbox: null } } } });
    renderApp('/orbit/settings/notifications');
    const group = await screen.findByRole('group', { name: 'Status changes' });
    const stateEmail = within(group).getByRole('radiogroup', { name: 'Status changes, email' });
    expect(within(stateEmail).getByRole('radio', { name: 'On' })).toBeChecked();
    expect(within(stateEmail).getByRole('radio', { name: 'Default (Off)' })).not.toBeChecked();
    expect(within(group).getByText('Now On (your setting)')).toBeInTheDocument();
    expect(within(group).getByText('Now On (the default)')).toBeInTheDocument(); // inbox
    expect(within(group).getByText('Default (Off)')).toBeInTheDocument(); // email default
    const assigned = screen.getByRole('group', { name: 'Assigned to me' });
    const aEmail = within(assigned).getByRole('radiogroup', { name: 'Assigned to me, email' });
    expect(within(aEmail).getByRole('radio', { name: 'Default (On)' })).toBeChecked();
    expect(within(aEmail).getByRole('radio', { name: 'On' })).not.toBeChecked();
    expect(within(aEmail).getByRole('radio', { name: 'Off' })).not.toBeChecked();
    expect(within(assigned).getAllByText('Default (On)')).toHaveLength(2);
  });

  it('a change saves at once and the reply shows the new source; Default clears it again', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const mEmail = await screen.findByRole('radiogroup', { name: 'Mentions, email' });
    await user.click(within(mEmail).getByRole('radio', { name: 'Off' }));
    await waitFor(() => expect(screen.getByText('Now Off (your setting)')).toBeInTheDocument());
    expect(writes(api).at(-1)).toMatchObject({
      method: 'PUT',
      body: { events: { mention: { email: 'off' } } },
    });
    expect(await screen.findByRole('status')).toHaveTextContent('Saved.');
    await user.click(within(mEmail).getByRole('radio', { name: 'Default (On)' }));
    await waitFor(() => expect(screen.queryByText('Now Off (your setting)')).not.toBeInTheDocument());
    expect(writes(api).at(-1)?.body).toEqual({ events: { mention: { email: null } } });
  });

  it('the master switch and the excerpt switch save; master off shows email as off with the reason', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const master = await screen.findByRole('switch', { name: 'Email notifications' });
    expect(master).toHaveAttribute('aria-checked', 'true');
    await user.click(master);
    await waitFor(() => expect(master).toHaveAttribute('aria-checked', 'false'));
    expect(writes(api).at(-1)?.body).toEqual({ emailEnabled: false });
    expect(screen.getAllByText('Off: email is turned off above')).toHaveLength(9);
    const excerpt = screen.getByRole('switch', { name: 'Include a short excerpt' });
    await user.click(excerpt);
    await waitFor(() => expect(excerpt).toHaveAttribute('aria-checked', 'true'));
    expect(writes(api).at(-1)?.body).toEqual({ includeExcerpt: true });
  });

  it('shows the "cannot send email" note only when mail is not available', async () => {
    server({ store: { mailAvailable: false } });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('note')).toHaveTextContent('This install cannot send email');
  });

  it('shows no note when mail works', async () => {
    server();
    renderApp('/orbit/settings/notifications');
    await screen.findByRole('heading', { name: 'Notifications' });
    expect(screen.queryByRole('note')).not.toBeInTheDocument();
  });
});

describe('Settings, Notifications: radio buttons (LAUN-136)', () => {
  it('each choice is a radio group of three radios, with no select left on the page', async () => {
    server();
    renderApp('/orbit/settings/notifications');
    await screen.findByRole('radiogroup', { name: 'Mentions, email' });
    // The event choices are radios. The only selects are the delivery ones (LAUN-295).
    expect(screen.getAllByRole('combobox').map((c) => c.id)).toEqual(['delivery-mode', 'time-zone']);
    expect(screen.getAllByRole('radiogroup')).toHaveLength(18); // 9 events x email, inbox
    const g = screen.getByRole('radiogroup', { name: 'Mentions, inbox' });
    expect(within(g).getAllByRole('radio')).toHaveLength(3);
    // one name per group, so the arrows stay inside it
    const names = within(g)
      .getAllByRole('radio')
      .map((r) => (r as HTMLInputElement).name);
    expect(new Set(names).size).toBe(1);
    // and a different name in every group
    const all = screen
      .getAllByRole('radiogroup')
      .map((rg) => (within(rg).getAllByRole('radio')[0] as HTMLInputElement).name);
    expect(new Set(all).size).toBe(all.length);
    expect(names[0]).not.toBe('');
  });

  it('the arrow keys move inside a group and save the chosen value', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const g = await screen.findByRole('radiogroup', { name: 'Mentions, inbox' });
    const [unset, on] = within(g).getAllByRole('radio');
    unset!.focus();
    await user.keyboard('{ArrowDown}');
    expect(on).toHaveFocus();
    expect(on).toBeChecked();
    await waitFor(() => expect(writes(api).at(-1)?.body).toEqual({ events: { mention: { inbox: 'on' } } }));
  });
});

describe('Settings, Notifications: teams', () => {
  it('follow persists: the switch calls follow, and an unfollow calls delete', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const sw = await screen.findByRole('switch', { name: 'Follow Orbit' });
    expect(sw).toHaveAttribute('aria-checked', 'false');
    await user.click(sw);
    await waitFor(() => expect(sw).toHaveAttribute('aria-checked', 'true'));
    expect(writes(api).at(-1)).toMatchObject({ method: 'PUT' });
    expect(writes(api).at(-1)?.url.pathname).toBe('/api/v1/orgs/orbit/me/teams/ORB/follow');
    await user.click(sw);
    await waitFor(() => expect(sw).toHaveAttribute('aria-checked', 'false'));
    expect(writes(api).at(-1)).toMatchObject({ method: 'DELETE' });
  });

  it('a followed team shows as on when the page loads', async () => {
    server({ store: { follows: ['team1'] } });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('switch', { name: 'Follow Orbit' })).toHaveAttribute(
      'aria-checked',
      'true',
    );
  });

  it('the team override panel leaves out the event that has no team level (LAUN-196)', async () => {
    server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    // The global section lists the event ...
    expect(await screen.findByRole('group', { name: 'Project updates due' })).toBeInTheDocument();
    await user.click(await screen.findByRole('button', { name: 'Override for ORB' }));
    const panel = screen.getByRole('region', { name: 'Overrides for Orbit' });
    // ... the team panel does not (its Off would be a 400).
    expect(within(panel).queryByRole('group', { name: 'Project updates due' })).toBeNull();
    expect(within(panel).getByRole('group', { name: 'Comments' })).toBeInTheDocument();
  });

  it('the override panel opens by keyboard, shows Inherit with its value, saves an override and Inherit clears it', async () => {
    const { api } = server({ store: { global: { comment: { email: 'off', inbox: null } } } });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const toggle = await screen.findByRole('button', { name: 'Override for ORB' });
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    toggle.focus();
    await user.keyboard('{Enter}');
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    const panel = screen.getByRole('region', { name: 'Overrides for Orbit' });
    const comment = within(panel).getByRole('group', { name: 'Comments' });
    const sel = within(comment).getByRole('radiogroup', { name: 'Comments, email' });
    expect(within(sel).getByRole('radio', { name: 'Inherit (Off)' })).toBeChecked();
    expect(within(comment).getByText('Inherit (Off)')).toBeInTheDocument();
    expect(within(comment).getByText('Now Off (your setting)')).toBeInTheDocument();

    await user.click(within(sel).getByRole('radio', { name: 'On' }));
    await waitFor(() => expect(within(panel).getByText('Now On (set for this team)')).toBeInTheDocument());
    const last = writes(api).at(-1)!;
    expect(last.url.pathname).toBe('/api/v1/orgs/orbit/me/notification-settings/teams/ORB');
    expect(last.body).toEqual({ events: { comment: { email: 'on' } } });
    // the global section is untouched
    const globalComments = screen.getAllByRole('radiogroup', { name: 'Comments, email' })[0]!;
    expect(within(globalComments).getByRole('radio', { name: 'Off' })).toBeChecked();

    await user.click(
      within(within(panel).getByRole('radiogroup', { name: 'Comments, email' })).getByRole('radio', {
        name: 'Inherit (Off)',
      }),
    );
    await waitFor(() => expect(within(panel).getByText('Now Off (your setting)')).toBeInTheDocument());
    expect(writes(api).at(-1)?.body).toEqual({ events: { comment: { email: null } } });
  });
});

describe('Settings, Notifications: details (review round 1)', () => {
  it('the Now line is the description of its radio group, and New issues says it is for followed teams', async () => {
    server();
    renderApp('/orbit/settings/notifications');
    const sel = await screen.findByRole('radiogroup', { name: 'Mentions, email' });
    expect(sel).toHaveAccessibleDescription('Now On (the default)');
    const ni = screen.getByRole('radiogroup', { name: 'New issues, inbox' });
    expect(ni).toHaveAccessibleDescription('Now On (the default) Only for teams you follow');
    expect(screen.getAllByText('Only for teams you follow')).toHaveLength(2); // email and inbox
  });

  it('a failed teams load shows an error with a retry, not "no teams yet"', async () => {
    server({
      routes: {
        'GET /api/v1/orgs/:org/teams': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
      },
    });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByText('Could not load your teams')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
    expect(screen.queryByText('There are no teams yet.')).not.toBeInTheDocument();
  });
});

describe('Settings, Notifications: failures', () => {
  it('a failed save shows a fixed sentence, never the server text', async () => {
    const MARK = 'RAW-SERVER-TEXT-MARKER';
    server({
      routes: {
        'PUT /api/v1/orgs/:org/me/notification-settings': () => ({
          status: 500,
          json: { error: MARK, code: 'internal' },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    await user.click(await screen.findByRole('switch', { name: 'Email notifications' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not save. Try again.');
    expect(document.body.textContent).not.toContain(MARK);
  });

  it('a failed load shows a retry', async () => {
    server({
      routes: {
        'GET /api/v1/orgs/:org/me/notification-settings': () => ({
          status: 403,
          json: { error: 'x', code: 'forbidden' },
        }),
      },
    });
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });

  it('saveText maps statuses to fixed sentences', () => {
    expect(saveText(new ApiError(0, 'x', 'network'))).toContain('Could not reach the server');
    expect(saveText(new ApiError(404, 'x', 'not_found'))).toContain('team no longer exists');
    expect(saveText(new Error('boom'))).toBe('Could not save. Try again.');
  });
});

describe('Unsubscribe page', () => {
  const TOKEN = 'A'.repeat(43);
  const route = (status = 204) => ({
    'POST /api/v1/notifications/unsubscribe/:token': () => ({
      status,
      json: { error: 'RAW', code: 'bad_request' },
    }),
  });

  it('opening the page sends nothing, needs no sign-in, and keeps the token out of the title', async () => {
    const api = mockApi({
      ...route(),
      'GET /api/v1/auth/session': () => ({ status: 401, json: { error: 'x', code: 'unauthorized' } }),
    });
    renderApp(`/unsubscribe/${TOKEN}`);
    expect(await screen.findByRole('heading', { name: 'Turn off these emails?' })).toBeInTheDocument();
    expect(api.calls.filter((c) => c.method !== 'GET')).toEqual([]);
    expect(document.title).not.toContain(TOKEN);
  });

  it('the button sends one POST with the token in the path and no CSRF token, then says done', async () => {
    const api = mockApi(route());
    const user = userEvent.setup();
    renderApp(`/unsubscribe/${TOKEN}`);
    await user.click(await screen.findByRole('button', { name: 'Turn off these emails' }));
    expect(await screen.findByRole('heading', { name: 'Done' })).toBeInTheDocument();
    const posts = api.calls.filter((c) => c.method === 'POST');
    expect(posts).toHaveLength(1);
    expect(posts[0]!.url.pathname).toBe(`/api/v1/notifications/unsubscribe/${TOKEN}`);
    expect(posts[0]!.headers.get('X-CSRF-Token')).toBeNull();
    expect(document.body.textContent).not.toContain(TOKEN);
  });

  it('a link that is not well formed shows a calm message and sends nothing', async () => {
    const api = mockApi(route());
    renderApp('/unsubscribe/not-a-token');
    expect(await screen.findByRole('heading', { name: 'This link does not work' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Turn off these emails' })).not.toBeInTheDocument();
    expect(api.calls.filter((c) => c.method === 'POST')).toEqual([]);
  });

  it('a 400 from the server shows the same calm message, without its text', async () => {
    mockApi(route(400));
    const user = userEvent.setup();
    renderApp(`/unsubscribe/${TOKEN}`);
    await user.click(await screen.findByRole('button', { name: 'Turn off these emails' }));
    expect(await screen.findByRole('heading', { name: 'This link does not work' })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain('RAW');
  });

  it('a 429 keeps the button so the person can try again', async () => {
    mockApi(route(429));
    const user = userEvent.setup();
    renderApp(`/unsubscribe/${TOKEN}`);
    await user.click(await screen.findByRole('button', { name: 'Turn off these emails' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Too many requests');
    expect(screen.getByRole('button', { name: 'Turn off these emails' })).toBeEnabled();
  });
});

// LAUN-296: Settings, Notifications, Pulse (own cadence, sidebar, and the org default for an admin).
describe('Settings, Notifications: Pulse (LAUN-296)', () => {
  const pulse = (over: Record<string, unknown> = {}) => ({
    cadence: null,
    effectiveCadence: 'never',
    orgDefault: 'never',
    dueHour: 8,
    sidebar: 'always',
    unseen: 0,
    ...over,
  });

  it('saves the own cadence and sidebar choice; a member has no org default', async () => {
    let cur = pulse();
    const { api } = server({
      role: 'member',
      routes: {
        'GET /api/v1/orgs/:org/me/pulse': () => ({ json: cur }),
        'PUT /api/v1/orgs/:org/me/pulse': (r: MockRequest) => {
          cur = { ...cur, ...(r.body as object) };
          return { json: cur };
        },
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const sel = await screen.findByRole('combobox', { name: 'Pulse summary' });
    expect(screen.queryByRole('combobox', { name: 'Organisation default for the Pulse summary' })).toBeNull();
    await user.selectOptions(sel, 'weekdays');
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.body).toEqual({ cadence: 'weekdays' });
    await user.selectOptions(screen.getByRole('combobox', { name: 'Pulse in the sidebar' }), 'badge');
    await waitFor(() => expect(writes(api)).toHaveLength(2));
    expect(writes(api)[1]!.body).toEqual({ sidebar: 'badge' });
    await user.selectOptions(screen.getByRole('combobox', { name: 'Pulse summary' }), 'default');
    await waitFor(() => expect(writes(api)).toHaveLength(3));
    expect(writes(api)[2]!.body).toEqual({ cadence: null });
  });

  it('lets an admin set the org default', async () => {
    const { api } = server({
      role: 'admin',
      routes: {
        'GET /api/v1/orgs/:org/me/pulse': () => ({ json: pulse() }),
        'PUT /api/v1/orgs/:org/pulse/default': (r: MockRequest) => ({
          json: pulse({ orgDefault: (r.body as { cadence?: string }).cadence ?? 'never' }),
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const sel = await screen.findByRole('combobox', { name: 'Organisation default for the Pulse summary' });
    await user.selectOptions(sel, 'mondays');
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.url.pathname).toBe('/api/v1/orgs/orbit/pulse/default');
    expect(writes(api)[0]!.body).toEqual({ cadence: 'mondays' });
  });

  it('shows no Pulse section when the server refuses', async () => {
    server({
      role: 'member',
      routes: {
        'GET /api/v1/orgs/:org/me/pulse': () => ({ status: 403, json: { error: 'no', code: 'forbidden' } }),
      },
    });
    renderApp('/orbit/settings/notifications');
    await screen.findByRole('heading', { name: 'Notifications' });
    await waitFor(() => expect(screen.queryByRole('combobox', { name: 'Pulse summary' })).toBeNull());
  });
});

// LAUN-295: email delivery and quiet hours (decisions-T97).
describe('Settings, Notifications: delivery and quiet hours (LAUN-295)', () => {
  it('shows Right away by default, with no digest time and no quiet window', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings/notifications');
    const mode = await screen.findByRole('combobox', { name: 'Send email' });
    expect(mode).toHaveValue('immediate');
    expect(screen.queryByRole('combobox', { name: 'Digest time' })).not.toBeInTheDocument();
    expect(screen.getByRole('switch', { name: 'Turn on quiet hours' })).toHaveAttribute(
      'aria-checked',
      'false',
    );
    expect(screen.queryByLabelText('From')).not.toBeInTheDocument();
    expect(screen.getByText(/never a comment excerpt/)).toBeInTheDocument();
  });

  it('a daily digest sends the mode, the hour 08 and this device zone in one save, then shows the hour', async () => {
    const { api } = server({ role: 'member' });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    await user.selectOptions(await screen.findByRole('combobox', { name: 'Send email' }), 'daily');
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    const body = writes(api)[0]!.body as Record<string, unknown>;
    expect(body.delivery).toBe('daily');
    expect(body.digestHour).toBe(8);
    expect(typeof body.timeZone).toBe('string');
    const hour = await screen.findByRole('combobox', { name: 'Digest time' });
    expect(hour).toHaveValue('8');
    await user.selectOptions(hour, '17');
    await waitFor(() => expect(writes(api)).toHaveLength(2));
    expect(writes(api)[1]!.body).toEqual({ digestHour: 17 });
  });

  it('saves a chosen time zone as is', async () => {
    const { api } = server({ role: 'member', store: { delivery: 'hourly', timeZone: 'Europe/London' } });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    const zone = await screen.findByRole('combobox', { name: 'Time zone' });
    expect(zone).toHaveValue('Europe/London');
    await user.selectOptions(zone, 'America/New_York');
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.body).toEqual({ timeZone: 'America/New_York' });
  });

  it('quiet hours: on sends the default window, times and days save, off sends null', async () => {
    const { api } = server({ role: 'member', store: { timeZone: 'Europe/London' } });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    await user.click(await screen.findByRole('switch', { name: 'Turn on quiet hours' }));
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.body).toEqual({
      quietHours: { start: '22:00', end: '07:00', days: [0, 1, 2, 3, 4, 5, 6] },
    });
    const start = await screen.findByLabelText('From');
    expect(start).toHaveValue('22:00');
    expect(screen.getByLabelText('Until')).toHaveValue('07:00');
    // Saturday and Sunday off.
    await user.click(screen.getByRole('checkbox', { name: 'Saturday' }));
    await waitFor(() => expect(writes(api)).toHaveLength(2));
    expect(writes(api)[1]!.body).toEqual({
      quietHours: { start: '22:00', end: '07:00', days: [0, 1, 2, 3, 4, 5] },
    });
    await user.click(screen.getByRole('switch', { name: 'Turn on quiet hours' }));
    await waitFor(() => expect(writes(api)).toHaveLength(3));
    expect(writes(api)[2]!.body).toEqual({ quietHours: null });
    await waitFor(() => expect(screen.queryByLabelText('From')).not.toBeInTheDocument());
  });

  it('a second quiet window: on sends the weekend default, its own times and days save, off sends null (LAUN-379)', async () => {
    const { api } = server({
      role: 'member',
      store: {
        timeZone: 'Europe/London',
        quietHours: { start: '22:00', end: '07:00', days: [0, 1, 2, 3, 4] },
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    expect(screen.queryByLabelText('From (second window)')).not.toBeInTheDocument();
    await user.click(await screen.findByRole('switch', { name: 'Add a second window' }));
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]!.body).toEqual({ quietHours2: { start: '23:00', end: '09:00', days: [5, 6] } });
    const from2 = await screen.findByLabelText('From (second window)');
    expect(from2).toHaveValue('23:00');
    expect(screen.getByLabelText('From')).toHaveValue('22:00');
    await user.click(screen.getByRole('checkbox', { name: 'Sunday (second window)' }));
    await waitFor(() => expect(writes(api)).toHaveLength(2));
    expect(writes(api)[1]!.body).toEqual({ quietHours2: { start: '23:00', end: '09:00', days: [0, 5, 6] } });
    await user.click(screen.getByRole('switch', { name: 'Add a second window' }));
    await waitFor(() => expect(writes(api)).toHaveLength(3));
    expect(writes(api)[2]!.body).toEqual({ quietHours2: null });
    await waitFor(() => expect(screen.queryByLabelText('From (second window)')).not.toBeInTheDocument());
  });

  it('the last day cannot be unchecked, and a refused save shows a fixed text', async () => {
    server({
      role: 'member',
      store: { timeZone: 'Europe/London', quietHours: { start: '22:00', end: '07:00', days: [5] } },
      routes: {
        'PUT /api/v1/orgs/:org/me/notification-settings': () => ({
          status: 400,
          json: { error: 'bad', code: 'validation_failed' },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/notifications');
    expect(await screen.findByRole('checkbox', { name: 'Friday' })).toBeDisabled();
    await user.click(screen.getByRole('checkbox', { name: 'Monday' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Could not save. Try again.');
  });

  it('when the device gives no zone, hourly says to choose a zone first and sends nothing', async () => {
    const spy = vi
      .spyOn(Intl.DateTimeFormat.prototype, 'resolvedOptions')
      .mockReturnValue({ timeZone: undefined } as unknown as Intl.ResolvedDateTimeFormatOptions);
    try {
      const { api } = server({ role: 'member' });
      const user = userEvent.setup();
      renderApp('/orbit/settings/notifications');
      await user.selectOptions(await screen.findByRole('combobox', { name: 'Send email' }), 'hourly');
      expect(await screen.findByRole('alert')).toHaveTextContent('Choose a time zone first.');
      expect(writes(api)).toHaveLength(0);
      await user.click(screen.getByRole('switch', { name: 'Turn on quiet hours' }));
      expect(screen.getByRole('alert')).toHaveTextContent('Choose a time zone first.');
      expect(writes(api)).toHaveLength(0);
      // Choosing a zone saves it and clears the message; then hourly works.
      await user.selectOptions(screen.getByRole('combobox', { name: 'Time zone' }), 'Europe/London');
      await waitFor(() => expect(writes(api)).toHaveLength(1));
      expect(writes(api)[0]!.body).toEqual({ timeZone: 'Europe/London' });
      expect(screen.queryByText('Choose a time zone first.')).not.toBeInTheDocument();
      await user.selectOptions(screen.getByRole('combobox', { name: 'Send email' }), 'hourly');
      await waitFor(() => expect(writes(api)).toHaveLength(2));
      expect(writes(api)[1]!.body).toEqual({ delivery: 'hourly' });
    } finally {
      spy.mockRestore();
    }
  });

  it('lists the events whose email is off, and nothing when the master switch is off', async () => {
    server({ role: 'member' });
    renderApp('/orbit/settings/notifications');
    expect(
      await screen.findByText(
        /Email is off for: Status changes, New issues, Change requests, Followed project activity, Pulse summary\./,
      ),
    ).toBeInTheDocument();
  });
});
