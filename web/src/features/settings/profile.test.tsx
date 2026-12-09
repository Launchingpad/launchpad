import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, type Handler, type MockRequest } from '../../test/mockApi';
import { renderApp, testClient } from '../../test/render';
import { keys } from '../../api/keys';
import { searchSettings, settingsPages } from './settingsPages';

// LAUN-298 (decisions-T88): Settings > Profile, and the public old-address page.

const MARKER = 'RAW-SERVER-TEXT-MARKER';
const TOKEN = 'A'.repeat(43);

function server(routes: Record<string, Handler> = {}) {
  const state = { status: { pending: false } as Record<string, unknown> };
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/auth/session': () => ({
      json: {
        user: { id: 'u1', username: 'chen', name: 'Chen', email: 'c@example.com', isPlatformAdmin: false },
        orgs: [
          { id: 'o1', slug: 'orbit', name: 'Orbit', role: 'member' },
          { id: 'o2', slug: 'acme', name: 'Acme', role: 'member' },
        ],
        csrfToken: 'csrf-test',
      },
    }),
    'GET /api/v1/me/email-change': () => ({ json: state.status }),
    'POST /api/v1/email-change/old-address': (r) =>
      (r.body as { action: string }).action === 'show'
        ? { json: { status: 'pending', newEmailMasked: 'n***@example.com' } }
        : undefined,
    ...routes,
  });
  return { api, state };
}

const calls = (api: { calls: MockRequest[] }, method: string, suffix: string) =>
  api.calls.filter((c) => c.method === method && c.url.pathname.endsWith(suffix));

describe('settings registry', () => {
  it('Profile is an Account page for every member and searchable', () => {
    const p = settingsPages.find((x) => x.path === 'profile')!;
    expect(p.group).toBe('Account');
    expect(p.access).toBe('member');
    expect(searchSettings(settingsPages, 'change email').map((h) => h.page.path)).toContain('profile');
  });
});

describe('Profile page: login email', () => {
  it('shows the current email and sends the new address; the text says nothing about the address', async () => {
    const { api, state } = server({
      'POST /api/v1/me/email-change': () => {
        state.status = {
          pending: true,
          newEmail: 'new@example.com',
          expiresAt: '2026-11-19T12:00:00Z',
          newAddressConfirmed: false,
          oldAddressApproved: false,
        };
        return { status: 202, json: {} };
      },
    });
    renderApp('/orbit/settings/profile');
    const user = userEvent.setup();
    expect(await screen.findByText('c@example.com')).toBeInTheDocument();
    await user.type(screen.getByLabelText('New email address'), 'new@example.com');
    await user.click(screen.getByRole('button', { name: 'Send the codes' }));
    expect(await screen.findByText('new@example.com')).toBeInTheDocument();
    expect(calls(api, 'POST', '/me/email-change')[0]!.body).toEqual({ email: 'new@example.com' });
    expect(screen.getByText(/enter the code sent to that address/)).toBeInTheDocument();
    expect(screen.getByText(/open the link in the email sent to it/)).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/taken|already has|exists/i);
  });

  it('a malformed address is refused in the browser with no request', async () => {
    const { api } = server();
    renderApp('/orbit/settings/profile');
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText('New email address'), 'nope');
    await user.click(screen.getByRole('button', { name: 'Send the codes' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('Enter a valid email address.');
    expect(calls(api, 'POST', '/me/email-change')).toHaveLength(0);
  });

  it('a wrong code shows a fixed sentence and does NOT sign the person out', async () => {
    const client = testClient();
    server({
      'POST /api/v1/me/email-change/confirm': () => ({
        status: 401,
        json: { error: MARKER, code: 'invalid_code' },
      }),
    }).state.status = {
      pending: true,
      newEmail: 'new@example.com',
      expiresAt: '2026-11-19T12:00:00Z',
      newAddressConfirmed: false,
      oldAddressApproved: false,
    };
    renderApp('/orbit/settings/profile', client);
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText('Code from the new address'), '123456');
    await user.click(screen.getByRole('button', { name: 'Confirm code' }));
    expect(await screen.findByText(/The code is wrong, expired or already used/)).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(MARKER);
    expect(client.getQueryData(keys.session)).not.toBeNull();
  });

  it('a right code that waits for the old address says so; an applied change says it too', async () => {
    let status = 'waiting_for_old_address';
    const { api, state } = server({
      'POST /api/v1/me/email-change/confirm': () => ({ json: { status } }),
    });
    state.status = {
      pending: true,
      newEmail: 'new@example.com',
      expiresAt: '2026-11-19T12:00:00Z',
      newAddressConfirmed: false,
      oldAddressApproved: false,
    };
    renderApp('/orbit/settings/profile');
    const user = userEvent.setup();
    await user.type(await screen.findByLabelText('Code from the new address'), '123456');
    await user.click(screen.getByRole('button', { name: 'Confirm code' }));
    expect(await screen.findByText(/The change finishes when you approve it/)).toBeInTheDocument();
    expect(calls(api, 'POST', '/me/email-change/confirm')[0]!.body).toEqual({ code: '123456' });
    status = 'applied';
    await user.type(screen.getByLabelText('Code from the new address'), '654321');
    await user.click(screen.getByRole('button', { name: 'Confirm code' }));
    expect(await screen.findByText(/Your login email changed/)).toBeInTheDocument();
    expect(screen.getByText(/Personal access tokens are kept/)).toBeInTheDocument();
    expect(screen.getByRole('link', { name: 'Settings, Tokens' })).toHaveAttribute(
      'href',
      '/orbit/settings/tokens',
    );
  });

  it('cancel sends DELETE', async () => {
    const { api, state } = server({
      'DELETE /api/v1/me/email-change': () => {
        state.status = { pending: false };
        return { status: 204 };
      },
    });
    state.status = {
      pending: true,
      newEmail: 'new@example.com',
      expiresAt: '2026-11-19T12:00:00Z',
      newAddressConfirmed: true,
      oldAddressApproved: false,
    };
    renderApp('/orbit/settings/profile');
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Cancel the change' }));
    expect(await screen.findByLabelText('New email address')).toBeInTheDocument();
    expect(calls(api, 'DELETE', '/me/email-change')).toHaveLength(1);
  });

  it('resend posts and tells the person', async () => {
    const { api, state } = server({
      'POST /api/v1/me/email-change/resend': () => ({ status: 202, json: {} }),
    });
    state.status = {
      pending: true,
      newEmail: 'new@example.com',
      expiresAt: '2026-11-19T12:00:00Z',
      newAddressConfirmed: false,
      oldAddressApproved: false,
    };
    renderApp('/orbit/settings/profile');
    await userEvent
      .setup()
      .click(await screen.findByRole('button', { name: 'Send the old-address link again' }));
    expect(await screen.findByText(/A new link was sent to your old address/)).toBeInTheDocument();
    expect(calls(api, 'POST', '/me/email-change/resend')).toHaveLength(1);
  });

  it('no resend button once the old address approved', async () => {
    const { state } = server({});
    state.status = {
      pending: true,
      newEmail: 'new@example.com',
      expiresAt: '2026-11-19T12:00:00Z',
      newAddressConfirmed: false,
      oldAddressApproved: true,
    };
    renderApp('/orbit/settings/profile');
    await screen.findByRole('button', { name: 'Cancel the change' });
    expect(screen.queryByRole('button', { name: 'Send the old-address link again' })).toBeNull();
  });

  it('an agent or PAT (403) gets a fixed sentence', async () => {
    server({
      'GET /api/v1/me/email-change': () => ({ status: 403, json: { error: MARKER, code: 'forbidden' } }),
    });
    renderApp('/orbit/settings/profile');
    expect(await screen.findByText(/needs a login session/)).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(MARKER);
  });
});

describe('Profile page: leave the organization', () => {
  it('confirms, posts, and goes to another org', async () => {
    const { api } = server({ 'POST /api/v1/orgs/:org/leave': () => ({ status: 204 }) });
    renderApp('/orbit/settings/profile');
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Leave…' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/This cannot be undone/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Leave organization' }));
    await waitFor(() => expect(calls(api, 'POST', '/orgs/orbit/leave')).toHaveLength(1));
  });

  it('a 409 shows the server sentence (fixed, names nobody) and keeps the dialog', async () => {
    server({
      'POST /api/v1/orgs/:org/leave': () => ({
        status: 409,
        json: { error: 'this is your only org; ask an admin to remove you', code: 'conflict' },
      }),
    });
    renderApp('/orbit/settings/profile');
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Leave…' }));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Leave organization' }),
    );
    expect(await screen.findByText(/ask an admin to remove you/)).toBeInTheDocument();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });
});

describe('old-address page', () => {
  function open(hash: string) {
    window.history.replaceState(null, '', `/email-change${hash}`);
  }

  const decide = (final: string) => (r: MockRequest) => ({
    json:
      (r.body as { action: string }).action === 'show'
        ? { status: 'pending', newEmailMasked: 'n***@example.com' }
        : { status: final },
  });
  const actions = (api: { calls: MockRequest[] }) =>
    calls(api, 'POST', '/email-change/old-address').map((c) => (c.body as { action: string }).action);

  it('opening the link only shows (a read); Approve posts the token in the body and clears the fragment', async () => {
    const { api } = server({ 'POST /api/v1/email-change/old-address': decide('approved') });
    open(`#${TOKEN}`);
    renderApp('/email-change');
    const user = userEvent.setup();
    await screen.findByRole('heading', { name: 'Change your login email?' });
    // The masked new address shows after the token was checked, and only `show` has been sent.
    expect(screen.getByText('n***@example.com')).toBeInTheDocument();
    expect(actions(api)).toEqual(['show']);
    expect(window.location.hash).toBe('');
    await user.click(screen.getByRole('button', { name: 'Approve' }));
    expect(await screen.findByRole('heading', { name: 'Approved' })).toBeInTheDocument();
    const c = calls(api, 'POST', '/email-change/old-address');
    expect(c.map((x) => x.body)).toEqual([
      { token: TOKEN, action: 'show' },
      { token: TOKEN, action: 'approve' },
    ]);
    expect(c[1]!.url.toString()).not.toContain(TOKEN);
    expect(document.body.textContent).not.toContain(TOKEN);
  });

  it('Cancel posts the cancel action', async () => {
    const { api } = server({ 'POST /api/v1/email-change/old-address': decide('cancelled') });
    open(`#${TOKEN}`);
    renderApp('/email-change');
    await userEvent.setup().click(await screen.findByRole('button', { name: 'Cancel the change' }));
    expect(await screen.findByRole('heading', { name: 'Change cancelled' })).toBeInTheDocument();
    expect(actions(api)).toEqual(['show', 'cancel']);
  });

  it('a missing or malformed token shows the dead-link page and sends nothing', async () => {
    const { api } = server();
    open('#short');
    renderApp('/email-change');
    expect(await screen.findByRole('heading', { name: 'This link does not work' })).toBeInTheDocument();
    expect(calls(api, 'POST', '/email-change/old-address')).toHaveLength(0);
  });

  it('a 401 on show is the dead-link page: no address, no buttons, fixed text', async () => {
    server({
      'POST /api/v1/email-change/old-address': () => ({
        status: 401,
        json: { error: MARKER, code: 'invalid_code' },
      }),
    });
    open(`#${TOKEN}`);
    renderApp('/email-change');
    expect(await screen.findByRole('heading', { name: 'This link does not work' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Approve' })).not.toBeInTheDocument();
    expect(document.body.textContent).not.toContain(MARKER);
  });
});
