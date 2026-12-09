import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { absoluteFeedUrl } from './CalendarPage';
import { searchSettings, settingsPages } from './settingsPages';

// LAUN-269 (decisions-T77): Settings > Calendar. The requests are the contract: GET, PUT (make or rotate)
// and DELETE of /me/calendar-feed. The URL is in the PUT answer only, once.

const URL1 = '/api/v1/calendar/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA.ics';
const URL2 = '/api/v1/calendar/BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB.ics';

function server(enabled: boolean, routes: Record<string, Handler> = {}) {
  const cur = { enabled, n: 0 };
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/auth/session': () => ({
      json: {
        user: { id: 'u1', username: 'ann', name: 'Ann', email: 'ann@example.com', isPlatformAdmin: false },
        orgs: [{ id: 'o1', slug: 'orbit', name: 'Orbit', role: 'member' }],
        csrfToken: 'csrf-test',
      },
    }),
    'GET /api/v1/orgs/:org/onboarding': () => ({ json: { steps: [], remaining: 0, capabilities: [] } }),
    'GET /api/v1/orgs/:org/me/calendar-feed': () => ({
      json: { enabled: cur.enabled, createdAt: cur.enabled ? '2026-11-01T10:00:00Z' : null },
    }),
    'PUT /api/v1/orgs/:org/me/calendar-feed': () => {
      cur.enabled = true;
      cur.n += 1;
      return { json: { enabled: true, createdAt: '2026-11-19T10:00:00Z', url: cur.n === 1 ? URL1 : URL2 } };
    },
    'DELETE /api/v1/orgs/:org/me/calendar-feed': () => {
      cur.enabled = false;
      return { status: 204 };
    },
    ...routes,
  });
}

const PATH = '/orbit/settings/calendar';

describe('Calendar settings page (LAUN-269)', () => {
  it('is open to a plain member, in the Account group and the search', async () => {
    server(false);
    renderApp(PATH);
    expect(await screen.findByRole('heading', { name: 'Calendar' })).toBeInTheDocument();
    expect(screen.queryByText('You need admin access.')).toBeNull();
    const page = settingsPages.find((p) => p.path === 'calendar')!;
    expect(page.access).toBe('member');
    expect(page.group).toBe('Account');
    expect(searchSettings(settingsPages, 'subscribe').map((h) => h.page.path)).toContain('calendar');
  });

  it('makes a link, shows it once with a copy button, and never reads it back', async () => {
    const api = server(false);
    renderApp(PATH);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Make a calendar link' }));
    const input = await screen.findByLabelText('Your calendar link');
    expect(input).toHaveAttribute('readonly');
    expect((input as HTMLInputElement).value).toBe(absoluteFeedUrl(URL1));
    expect(screen.getByText(/shown only once/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Copy link' })).toBeInTheDocument();
    // The state read after the PUT holds no URL, and no request put the URL in a path.
    expect(api.calls.filter((c) => c.method === 'PUT')).toHaveLength(1);
    expect(await screen.findByText(/The calendar is on/)).toBeInTheDocument();
    // The URL is in memory only: no storage holds it.
    for (const store of [localStorage, sessionStorage]) {
      for (let i = 0; i < store.length; i++) {
        expect(store.getItem(store.key(i)!) ?? '').not.toContain('AAAAAAAAAAAA');
      }
    }
  });

  it('asks before it rotates, and shows the new link', async () => {
    const api = server(true);
    renderApp(PATH);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Make a new link' }));
    const dlg = await screen.findByRole('dialog');
    expect(within(dlg).getByText(/old link stops working at once/)).toBeInTheDocument();
    expect(api.calls.filter((c) => c.method === 'PUT')).toHaveLength(0);
    await user.click(within(dlg).getByRole('button', { name: 'Make a new link' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect((await screen.findByLabelText('Your calendar link')) as HTMLInputElement).toHaveValue(
      absoluteFeedUrl(URL1),
    );
    expect(api.calls.filter((c) => c.method === 'PUT')).toHaveLength(1);
  });

  it('asks before it turns the feed off, then DELETEs and drops the link', async () => {
    const api = server(true);
    renderApp(PATH);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Turn off' }));
    const dlg = await screen.findByRole('dialog');
    await user.click(within(dlg).getByRole('button', { name: 'Cancel' }));
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Turn off' }));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Turn off' }));
    await waitFor(() => expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(1));
    expect(await screen.findByRole('button', { name: 'Make a calendar link' })).toBeInTheDocument();
    expect(screen.queryByLabelText('Your calendar link')).toBeNull();
  });

  it('offers the one-off download as a plain link', async () => {
    server(false);
    renderApp(PATH);
    const link = await screen.findByRole('link', { name: 'Download .ics file' });
    expect(link.getAttribute('href')).toMatch(/\/api\/v1\/orgs\/orbit\/cycles\.ics$/);
  });

  it('says so, and offers no button, for an agent token (403)', async () => {
    server(false, {
      'GET /api/v1/orgs/:org/me/calendar-feed': () => ({
        status: 403,
        json: { error: 'no', code: 'forbidden' },
      }),
    });
    renderApp(PATH);
    expect(await screen.findByText('No calendar link for this account')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Make a calendar link' })).toBeNull();
  });

  it('shows a server error as an alert', async () => {
    server(false, {
      'PUT /api/v1/orgs/:org/me/calendar-feed': () => ({
        status: 403,
        json: { error: 'the calendar feed is made from a login', code: 'forbidden' },
      }),
    });
    renderApp(PATH);
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Make a calendar link' }));
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    expect(screen.queryByLabelText('Your calendar link')).toBeNull();
  });
});
