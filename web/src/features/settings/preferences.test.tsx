import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { beforeEach, describe, expect, it } from 'vitest';
import { DEFAULT_PREFS } from '../../lib/prefs';
import {
  baseRoutes,
  makeComment,
  makeIssue,
  mockApi,
  type Handler,
  type MockRequest,
} from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';
import { searchSettings, settingsPages } from './settingsPages';

// LAUN-297 (decisions-T65-account-preferences.md): Settings > Preferences, the home view, the name display, the
// submit key, auto-assign, and the display switches of Settings > Appearance.

function server(stored: Record<string, unknown> | 'refuse' = {}, routes: Record<string, Handler> = {}) {
  const state = { ...DEFAULT_PREFS, ...(stored === 'refuse' ? {} : stored) };
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/me/preferences': () =>
      stored === 'refuse' ? { status: 403, json: { error: 'no', code: 'forbidden' } } : { json: state },
    'PUT /api/v1/me/preferences': (r) => {
      Object.assign(state, r.body as object);
      return { json: state };
    },
    ...routes,
  });
  return { api, state };
}
const puts = (api: { calls: MockRequest[] }) =>
  api.calls.filter((c) => c.method === 'PUT' && c.url.pathname === '/api/v1/me/preferences');

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('registry', () => {
  it('Preferences is an Account page for every member, searchable by its words', () => {
    expect(settingsPages.find((p) => p.path === 'preferences')).toMatchObject({
      label: 'Preferences',
      group: 'Account',
      access: 'member',
    });
    for (const q of [
      'home view',
      'first day of the week',
      'usernames',
      'enter to send',
      'date format',
      'assign me',
    ])
      expect(searchSettings(settingsPages, q).map((h) => h.page.path)).toContain('preferences');
  });
});

describe('Settings > Preferences', () => {
  it('shows the stored values and sends one field per change', async () => {
    const { api } = server({ nameDisplay: 'username' });
    const user = userEvent.setup();
    renderApp('/orbit/settings/preferences');
    await screen.findByRole('heading', { name: 'Preferences' });
    const names = await screen.findByLabelText('Show people as');
    await waitFor(() => expect(names).toHaveValue('username'));
    await user.selectOptions(screen.getByLabelText('Home view'), 'team:ORB');
    await user.selectOptions(screen.getByLabelText('First day of the week'), '1');
    await user.selectOptions(screen.getByLabelText('Send with'), 'enter');
    await user.selectOptions(screen.getByLabelText('Date format'), 'dmy');
    await user.click(screen.getByRole('switch', { name: 'Assign new issues to me' }));
    await user.click(screen.getByRole('switch', { name: 'Assign me when I start an issue' }));
    await waitFor(() => expect(puts(api)).toHaveLength(6));
    expect(puts(api).map((c) => c.body)).toEqual([
      { homeView: 'team:ORB' },
      { firstDayOfWeek: 1 },
      { submitKey: 'enter' },
      { dateFormat: 'dmy' },
      { autoAssignNew: true },
      { autoAssignStart: true },
    ]);
    expect(screen.getByRole('switch', { name: 'Assign new issues to me' })).toHaveAttribute(
      'aria-checked',
      'true',
    );
  });

  it('puts the old value back and says so when the save fails', async () => {
    server(
      {},
      { 'PUT /api/v1/me/preferences': () => ({ status: 500, json: { error: 'x', code: 'internal' } }) },
    );
    const user = userEvent.setup();
    renderApp('/orbit/settings/preferences');
    const names = await screen.findByLabelText('Show people as');
    await user.selectOptions(names, 'username');
    expect(await screen.findByText(/Could not save the preference/)).toBeInTheDocument();
    await waitFor(() => expect(names).toHaveValue('full'));
  });

  it('keeps a team key the organisation lacks as a choice', async () => {
    server({ homeView: 'team:GONE' });
    renderApp('/orbit/settings/preferences');
    const home = await screen.findByLabelText('Home view');
    await waitFor(() => expect(home).toHaveValue('team:GONE'));
    expect(within(home).getByRole('option', { name: /not in this organisation/ })).toBeInTheDocument();
  });
});

describe('Settings > Appearance display switches', () => {
  it('sends the font size, underline and pointer choices and sets the page attributes', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/appearance');
    const font = await screen.findByLabelText('Font size');
    await user.selectOptions(font, 'large');
    await user.click(screen.getByRole('switch', { name: 'Underline links' }));
    await user.click(screen.getByRole('switch', { name: 'Pointer cursor' }));
    await waitFor(() => expect(puts(api)).toHaveLength(3));
    expect(puts(api).map((c) => c.body)).toEqual([
      { fontSize: 'large' },
      { underlineLinks: true },
      { pointerCursor: true },
    ]);
    const el = document.documentElement;
    await waitFor(() => expect(el.getAttribute('data-font-size')).toBe('large'));
    expect(el.hasAttribute('data-underline-links')).toBe(true);
    expect(el.hasAttribute('data-pointer')).toBe(true);
    await user.selectOptions(font, 'default');
    await user.click(screen.getByRole('switch', { name: 'Underline links' }));
    await user.click(screen.getByRole('switch', { name: 'Pointer cursor' }));
    await waitFor(() => expect(el.hasAttribute('data-pointer')).toBe(false));
    expect(el.hasAttribute('data-font-size')).toBe(false);
    expect(el.hasAttribute('data-underline-links')).toBe(false);
  });
});

describe('the home view', () => {
  it.each([
    ['issues', '/orbit/issues'],
    ['my-issues', '/orbit/my-issues'],
    ['inbox', '/orbit/inbox'],
    ['projects', '/orbit/projects'],
    ['team:ORB', '/orbit/team/ORB'],
    ['team:GONE', '/orbit/issues'],
  ])('opening the organisation with %s goes to %s', async (homeView, path) => {
    server({ homeView });
    renderApp('/orbit');
    await waitFor(() => expect(currentLocation.pathname).toBe(path));
  });
  it('an agent token (403) keeps the old default', async () => {
    server('refuse');
    renderApp('/orbit');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issues'));
  });
  it('the bare address goes through the organisation address', async () => {
    server({ homeView: 'inbox' });
    renderApp('/');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/inbox'));
  });
});

describe('names or usernames', () => {
  it('shows the username in a comment and the assignee when chosen, the full name by default', async () => {
    for (const [mode, shown, hidden] of [
      ['username', 'chen', 'Chen'],
      ['full', 'Chen', 'chen'],
    ] as const) {
      const issue = makeIssue(1, { assignee: { id: 'u1', username: 'chen', name: 'Chen' } });
      server(
        { nameDisplay: mode },
        {
          'GET /api/v1/orgs/:org/issues/:issue': () => ({
            json: {
              ...issue,
              relations: { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] },
              stateHistory: [],
              attachments: [],
            },
          }),
          'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({
            json: { items: [makeComment('c1', { body: 'Hello there' })], nextCursor: null },
          }),
        },
      );
      const { unmount } = renderApp('/orbit/issue/ORB-1');
      const body = await screen.findByText('Hello there');
      const card = body.closest('li, article, div')!.parentElement!;
      await waitFor(() =>
        expect(
          within(card.parentElement ?? card).getAllByText(shown, { exact: true }).length,
        ).toBeGreaterThan(0),
      );
      expect(screen.queryAllByText(hidden, { exact: true })).toHaveLength(0);
      unmount();
    }
  });
});

describe('the submit key', () => {
  function issueRoutes() {
    const issue = makeIssue(1);
    return {
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: {
          ...issue,
          relations: { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] },
          stateHistory: [],
          attachments: [],
        },
      }),
      'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
      'POST /api/v1/orgs/:org/issues/:issue/comments': () => ({
        status: 201,
        json: makeComment('c9', { body: 'Hi' }),
      }),
    };
  }
  const posts = (api: { calls: MockRequest[] }) =>
    api.calls.filter((c) => c.method === 'POST' && /comments$/.test(c.url.pathname));

  it('Enter sends and Shift plus Enter is a new line when the choice is Enter', async () => {
    const { api } = server({ submitKey: 'enter' }, issueRoutes());
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    const box = await screen.findByLabelText('Leave a comment');
    await user.type(box, 'Hi{Shift>}{Enter}{/Shift}more');
    expect(posts(api)).toHaveLength(0);
    await user.type(box, '{Enter}');
    await waitFor(() => expect(posts(api)).toHaveLength(1));
    expect(posts(api)[0]!.body).toMatchObject({ body: 'Hi\nmore' });
  });
  it('Enter is a new line by default; Ctrl plus Enter sends', async () => {
    const { api } = server({}, issueRoutes());
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    const box = await screen.findByLabelText('Leave a comment');
    await user.type(box, 'Hi{Enter}');
    expect(posts(api)).toHaveLength(0);
    await user.type(box, '{Control>}{Enter}{/Control}');
    await waitFor(() => expect(posts(api)).toHaveLength(1));
  });
});

describe('the display CSS', () => {
  const css = readFileSync(resolve(process.cwd(), 'src/styles/prefs.css'), 'utf8').replace(
    /\/\*[\s\S]*?\*\//g,
    '',
  );
  it('every rule needs an attribute that only a changed preference sets (the default look is unchanged)', () => {
    // Split every comma list: each selector of a rule must be gated, not only the first.
    const selectors = [...css.matchAll(/([^{}]+)\{/g)]
      .flatMap((m) => m[1]!.split(/,(?![^(]*\))/))
      .map((x) => x.trim())
      .filter((x) => x && !x.startsWith('@media'));
    expect(selectors.length).toBeGreaterThan(0);
    for (const s of selectors) expect(s).toMatch(/^:root\[data-(font-size|underline-links|pointer|density)/);
  });
  it('is imported after the themes', () => {
    const g = readFileSync(resolve(process.cwd(), 'src/styles/global.css'), 'utf8');
    expect(g.indexOf('./prefs.css')).toBeGreaterThan(g.indexOf('./themeRules.css'));
  });
  it('theme-init.js applies the mirrored attributes before the first paint', () => {
    const js = readFileSync(resolve(process.cwd(), 'public/theme-init.js'), 'utf8');
    for (const k of ['launchpad-font-size', 'launchpad-underline-links', 'launchpad-pointer-cursor'])
      expect(js).toContain(k);
  });
});

describe('LAUN-242 adoptOtherTabTheme (decisions-T52 #12, T65 #9)', () => {
  it('keeps the other fields when another tab chooses a theme', async () => {
    const { QueryClient } = await import('@tanstack/react-query');
    const { adoptOtherTabTheme } = await import('../../api/queries');
    const { keys } = await import('../../api/keys');
    const qc = new QueryClient();
    qc.setQueryData(keys.myPreferences, { ...DEFAULT_PREFS, homeView: 'inbox', whatsNewSeen: 'e1' });
    adoptOtherTabTheme(qc, 'paper');
    expect(qc.getQueryData(keys.myPreferences)).toMatchObject({
      theme: 'paper',
      homeView: 'inbox',
      whatsNewSeen: 'e1',
    });
  });
});

describe('the home view while the preference loads', () => {
  it('shows a spinner (no flash of the default list) and redirects once the answer arrives', async () => {
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    server(
      {},
      {
        'GET /api/v1/me/preferences': async () => {
          await gate;
          return { json: { ...DEFAULT_PREFS, homeView: 'inbox' } };
        },
      },
    );
    renderApp('/orbit');
    await screen.findByRole('status');
    expect(currentLocation.pathname).toBe('/orbit');
    release();
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/inbox'));
  });
  it('no in-app link points at the bare organisation address', () => {
    // The logo and the navigation use /:org/issues and friends, so the redirect never re-runs by surprise.
    const shell = readFileSync(resolve(process.cwd(), 'src/features/shell/Shell.tsx'), 'utf8');
    expect(shell).not.toMatch(/to=\{`\/\$\{org\}`\}/);
  });
});

describe('two quick writes where the first fails (queued, in order)', () => {
  it('keeps the second value and rolls back only a field the cache still holds from the first', async () => {
    const calls: Record<string, unknown>[] = [];
    server(
      {},
      {
        'PUT /api/v1/me/preferences': (r) => {
          calls.push(r.body as Record<string, unknown>);
          return calls.length === 1
            ? { status: 500, json: { error: 'x', code: 'internal' } }
            : { json: { ...DEFAULT_PREFS, ...(r.body as object) } };
        },
      },
    );
    const user = userEvent.setup();
    renderApp('/orbit/settings/preferences');
    const names = await screen.findByLabelText('Show people as');
    const submit = screen.getByLabelText('Send with');
    await user.selectOptions(names, 'username'); // write A fails
    await user.selectOptions(names, 'full'); // write B on the SAME field, queued behind A
    await user.selectOptions(submit, 'enter'); // write C, another field
    await waitFor(() => expect(calls).toHaveLength(3));
    await waitFor(() => expect(names).toHaveValue('full'));
    expect(submit).toHaveValue('enter');
  });
});

describe('LAUN-354: density, times, emoticons', () => {
  it('Density sets data-density on the page and Default removes it', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/appearance');
    const sel = await screen.findByLabelText('Density');
    await user.selectOptions(sel, 'compact');
    const el = document.documentElement;
    await waitFor(() => expect(el.getAttribute('data-density')).toBe('compact'));
    expect(puts(api).map((c) => c.body)).toEqual([{ density: 'compact' }]);
    expect(localStorage.getItem('launchpad-density')).toBe('compact');
    await user.selectOptions(sel, 'default');
    await waitFor(() => expect(el.hasAttribute('data-density')).toBe(false));
    expect(localStorage.getItem('launchpad-density')).toBeNull();
  });
  it('the Preferences page sends the time format and zone (the date format is in T128)', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/preferences');
    await user.selectOptions(await screen.findByLabelText('Time format'), '24h');
    await user.selectOptions(screen.getByLabelText('Time zone'), 'Europe/London');
    await waitFor(() => expect(puts(api)).toHaveLength(2));
    expect(puts(api).map((c) => c.body)).toEqual([{ timeFormat: '24h' }, { timeZone: 'Europe/London' }]);
  });
  it('a zone the list does not hold stays selectable (the select stays controlled)', async () => {
    server({ timeZone: 'Pacific/Kiritimati' });
    renderApp('/orbit/settings/preferences');
    const zone = (await screen.findByLabelText('Time zone')) as HTMLSelectElement;
    await waitFor(() => expect(zone.value).toBe('Pacific/Kiritimati'));
  });
  it('the emoticon switch is sent', async () => {
    const { api } = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/preferences');
    await user.click(await screen.findByRole('switch', { name: 'Turn emoticons into emoji' }));
    await waitFor(() => expect(puts(api)).toHaveLength(1));
    expect(puts(api)[0]!.body).toEqual({ convertEmoticons: true });
  });
  it('compact rows never change a colour, and a touch screen keeps the default height', () => {
    const css = readFileSync(resolve(process.cwd(), 'src/styles/prefs.css'), 'utf8').replace(
      /\/\*[\s\S]*?\*\//g,
      '',
    );
    const block = css.slice(css.indexOf("data-density='compact'"));
    expect(block).not.toMatch(/color|background|border|outline|var\(--(?!row-min)/);
    expect(css).toMatch(/pointer: coarse[\s\S]*--row-min: 36px/);
  });
  it('theme-init.js reads the density mirror', () => {
    const js = readFileSync(resolve(process.cwd(), 'public/theme-init.js'), 'utf8');
    expect(js).toContain('launchpad-density');
  });
});

describe('LAUN-354: emoticons in the comment box', () => {
  const issueRoutes = () => {
    const issue = makeIssue(1);
    return {
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: {
          ...issue,
          relations: { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] },
          stateHistory: [],
          attachments: [],
        },
      }),
      'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
    };
  };
  it('converts when the preference is on, Backspace puts the text back, code stays', async () => {
    server({ convertEmoticons: true }, issueRoutes());
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    const box = (await screen.findByLabelText('Leave a comment')) as HTMLTextAreaElement;
    await user.type(box, 'ok :) done');
    expect(box.value).toBe('ok \u{1F642} done');
    await user.clear(box);
    await user.type(box, 'a :D {Backspace}');
    expect(box.value).toBe('a :D ');
    await user.clear(box);
    await user.type(box, '`x :) ');
    expect(box.value).toBe('`x :) ');
  });
  it('leaves the text alone when the preference is off', async () => {
    server({}, issueRoutes());
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    const box = (await screen.findByLabelText('Leave a comment')) as HTMLTextAreaElement;
    await user.type(box, 'ok :) done');
    expect(box.value).toBe('ok :) done');
  });
});
