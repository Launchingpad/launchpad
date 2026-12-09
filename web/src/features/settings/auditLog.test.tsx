import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import ui from '../../styles/ui.module.css';

// LAUN-321: Settings, Audit log. The requests are the contract: GET /audit-log with filters and a cursor,
// PUT /audit-log/settings {retentionDays}.

const row = (id: string, action: string, over: Record<string, unknown> = {}) => ({
  id,
  action,
  actorId: 'u1',
  actorUsername: 'chen',
  actorName: 'Chen',
  via: 'pat',
  subjectType: 'token',
  subjectId: 't1',
  detail: null,
  at: '2026-11-19T10:00:00Z',
  ...over,
});

function server(routes: Record<string, Handler> = {}, role: 'admin' | 'member' = 'admin') {
  let days = 365;
  let pending: { days: number; at: string } | null = null;
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/auth/session': () => ({
      json: {
        user: { id: 'u1', username: 'chen', name: 'Chen', email: 'c@e.com', isPlatformAdmin: false },
        orgs: [{ id: 'o1', slug: 'orbit', name: 'Orbit', role }],
        csrfToken: 'csrf-test',
      },
    }),
    'GET /api/v1/orgs/:org/onboarding': () => ({ json: { steps: [], remaining: 0, capabilities: [] } }),
    'GET /api/v1/orgs/:org/audit-log': (r) =>
      r.url.searchParams.get('cursor')
        ? { json: { items: [row('a2', 'agent.created', { subjectType: 'user' })], nextCursor: null } }
        : {
            json: {
              items: [
                row('a1', 'token.created'),
                row('e3', 'team.updated', { via: 'feed', actorName: null, actorId: null }),
              ],
              nextCursor: 'next',
            },
          },
    'GET /api/v1/orgs/:org/audit-log/settings': () => ({
      json: {
        retentionDays: days,
        pendingDays: pending?.days ?? null,
        pendingEffectiveAt: pending?.at ?? null,
      },
    }),
    'PUT /api/v1/orgs/:org/audit-log/settings': (r) => {
      const n = (r.body as { retentionDays: number }).retentionDays;
      if (n < days) pending = { days: n, at: '2026-11-26T12:00:00Z' };
      else {
        days = n;
        pending = null;
      }
      return {
        json: {
          retentionDays: days,
          pendingDays: pending?.days ?? null,
          pendingEffectiveAt: pending?.at ?? null,
        },
      };
    },
    ...routes,
  });
}

describe('Audit log page (LAUN-321)', () => {
  it('lists rows as fixed sentences and loads more with the cursor', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/audit-log');
    const table = await screen.findByRole('table', { name: 'Audit log' });
    expect(within(table).getByText('Created a token')).toBeInTheDocument();
    expect(within(table).getByText('Changed a team')).toBeInTheDocument();
    expect(within(table).getByText('A removed member')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await within(table).findByText('Created an agent')).toBeInTheDocument();
    const gets = api.calls.filter((c) => c.method === 'GET' && c.url.pathname.endsWith('/audit-log'));
    expect(gets.at(-1)!.url.searchParams.get('cursor')).toBe('next');
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });

  it('filters by action and date and sends them to the server', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/audit-log');
    await screen.findByRole('table', { name: 'Audit log' });
    await user.selectOptions(screen.getByLabelText('Action'), 'token.created');
    const gets = () => api.calls.filter((c) => c.method === 'GET' && c.url.pathname.endsWith('/audit-log'));
    await screen.findByRole('table', { name: 'Audit log' });
    expect(gets().at(-1)!.url.searchParams.get('action')).toBe('token.created');
    expect(gets().at(-1)!.url.searchParams.get('limit')).toBe('50');
    // LAUN-403: the date fields keep the shared input style the old native inputs had.
    expect(screen.getByLabelText('From')).toHaveClass(ui.input!);
    expect(screen.getByLabelText('To')).toHaveClass(ui.input!);
    await user.type(screen.getByLabelText('From'), '2026-11-01');
    await screen.findByRole('table', { name: 'Audit log' });
    expect(gets().at(-1)!.url.searchParams.get('from')).toMatch(/^2026-11-0[12]T/);
    await user.click(screen.getByRole('button', { name: 'Clear filters' }));
  });

  it('raises the retention at once and refuses a value out of range before it sends', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/audit-log');
    const box = await screen.findByLabelText('Keep rows for (days)');
    expect(box).toHaveValue('365');
    await user.clear(box);
    await user.type(box, '10');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.clear(box);
    await user.type(box, '730');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Saved.')).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
    expect(api.calls.find((c) => c.method === 'PUT')!.body).toEqual({ retentionDays: 730 });
  });

  it('asks before a shorter retention, sends nothing on Cancel, and shows the pending change', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/audit-log');
    const box = await screen.findByLabelText('Keep rows for (days)');
    await user.clear(box);
    await user.type(box, '30');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const dialog = await screen.findByRole('dialog', { name: 'Keep rows for a shorter time?' });
    expect(within(dialog).getByText(/deleted for good, 7 days from now/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(false);
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await user.click(await screen.findByRole('button', { name: 'Shorten after 7 days' }));
    expect(await screen.findByText(/Saved\. The shorter time starts in 7 days/)).toBeInTheDocument();
    expect(api.calls.find((c) => c.method === 'PUT')!.body).toEqual({ retentionDays: 30 });
    expect(
      await screen.findByText(/Will change to 30 days on .*Until then the current value stays in force/),
    ).toBeInTheDocument();
  });

  it('names the object from the loaded members and teams, and says so when it is gone', async () => {
    server({
      'GET /api/v1/orgs/:org/audit-log': () => ({
        json: {
          items: [
            row('a1', 'member.removed', { subjectType: 'user', subjectId: 'u1' }),
            row('a2', 'member.removed', { subjectType: 'user', subjectId: 'gone' }),
            row('a7', 'member.removed', {
              subjectType: 'user',
              subjectId: 'left1',
              actorId: 'left1',
              detail: 'self',
            }),
            row('e3', 'team.updated', { via: 'feed', subjectType: 'team', subjectId: 'team1' }),
            row('e4', 'team.deleted', { via: 'feed', subjectType: 'team', subjectId: 'gone-team' }),
            row('e5', 'team.created', {
              via: 'feed',
              actorId: null,
              actorName: null,
              actorUsername: null,
              subjectType: 'team',
              subjectId: 'team1',
            }),
            row('a6', 'audit.retention_changed', { subjectType: 'org', detail: 'lowered_d365_to_d30' }),
          ],
          nextCursor: null,
        },
      }),
    });
    renderApp('/orbit/settings/audit-log');
    const table = await screen.findByRole('table', { name: 'Audit log' });
    expect((await within(table).findAllByText('Orbit (ORB)', { selector: 'td' })).length).toBe(2);
    expect(within(table).getAllByText('Chen', { selector: 'td' }).length).toBeGreaterThan(0);
    expect(within(table).getByText('A deleted or unknown person')).toBeInTheDocument();
    expect(within(table).getByText('A deleted or unknown team')).toBeInTheDocument();
    expect(within(table).getByText('Left the organisation')).toBeInTheDocument(); // a historic member.removed/self
    expect(within(table).getByText('Themselves')).toBeInTheDocument();
    expect(within(table).queryByText('this session')).not.toBeInTheDocument();
    expect(within(table).getByText('A removed member')).toBeInTheDocument();
    expect(within(table).getByText('The organisation')).toBeInTheDocument();
    expect(within(table).getByText('lowered from up to 365 days to up to 30 days')).toBeInTheDocument();
  });

  it('shows an empty state', async () => {
    server({ 'GET /api/v1/orgs/:org/audit-log': () => ({ json: { items: [], nextCursor: null } }) });
    renderApp('/orbit/settings/audit-log');
    expect(await screen.findByText('Nothing is recorded yet')).toBeInTheDocument();
  });

  it('is not in the settings for a member', async () => {
    server({}, 'member');
    renderApp('/orbit/settings/audit-log');
    expect(screen.queryByRole('table', { name: 'Audit log' })).not.toBeInTheDocument();
  });

  it('LAUN-373: the CSV button downloads with the filters, says how many rows, and shows a failure', async () => {
    const api = server({
      'GET /api/v1/orgs/:org/audit-log/export': (r) =>
        r.url.searchParams.get('action') === 'agent.created'
          ? { status: 403, json: { error: 'no', code: 'forbidden' } }
          : { json: 'time,action', headers: { 'Content-Type': 'text/csv' } },
    });
    const create = vi.fn(() => 'blob:x');
    const revoke = vi.fn();
    vi.stubGlobal('URL', Object.assign(URL, { createObjectURL: create, revokeObjectURL: revoke }));
    const user = userEvent.setup();
    renderApp('/orbit/settings/audit-log');
    await screen.findByRole('table', { name: 'Audit log' });
    expect(screen.getByText('Newest 10,000 rows')).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText('Action'), 'token.created');
    await user.click(screen.getByRole('button', { name: 'Download CSV' }));
    await waitFor(() => expect(create).toHaveBeenCalled());
    const got = api.calls.find((c) => c.url.pathname.endsWith('/audit-log/export'))!;
    expect(got.url.searchParams.get('action')).toBe('token.created');
    await user.selectOptions(screen.getByLabelText('Action'), 'agent.created');
    await user.click(screen.getByRole('button', { name: 'Download CSV' }));
    expect(await screen.findByText(/Could not download the file/)).toBeInTheDocument();
    expect(create).toHaveBeenCalledTimes(1);
  });
});

describe('Platform audit log page (LAUN-373)', () => {
  function platformServer(platform: boolean) {
    return mockApi({
      ...baseRoutes(),
      'GET /api/v1/auth/session': () => ({
        json: {
          user: { id: 'u1', username: 'chen', name: 'Chen', email: 'c@e.com', isPlatformAdmin: platform },
          orgs: [{ id: 'o1', slug: 'orbit', name: 'Orbit', role: 'admin' }],
          csrfToken: 'csrf-test',
        },
      }),
      'GET /api/v1/orgs/:org/onboarding': () => ({ json: { steps: [], remaining: 0, capabilities: [] } }),
      'GET /api/v1/platform/audit-log': (r) => ({
        json: {
          items: r.url.searchParams.get('action')
            ? []
            : [
                row('a1', 'platform_admin.added', {
                  subjectType: 'user',
                  actorName: null,
                  actorId: null,
                  via: 'cli',
                }),
                row('b1', 'backup.destination_added', { subjectType: 'backup_destination', via: 'system' }),
              ],
          nextCursor: null,
        },
      }),
    });
  }

  it('lists the install rows as fixed sentences, names a CLI operator and filters', async () => {
    const api = platformServer(true);
    const user = userEvent.setup();
    renderApp('/orbit/settings/platform-audit-log');
    const table = await screen.findByRole('table', { name: 'Platform audit log' });
    expect(within(table).getByText('Added a platform admin')).toBeInTheDocument();
    expect(within(table).getByText('An operator on the server')).toBeInTheDocument();
    expect(within(table).getByText('Backups: destination added')).toBeInTheDocument();
    await user.selectOptions(screen.getByLabelText('Action'), 'Backup changes');
    await screen.findByText('No rows match these filters');
    expect(
      api.calls
        .filter((c) => c.url.pathname === '/api/v1/platform/audit-log')
        .at(-1)!
        .url.searchParams.get('action'),
    ).toBe('backup.');
    await user.selectOptions(screen.getByLabelText('Action'), 'move.restored');
    expect(await screen.findByText('No rows match these filters')).toBeInTheDocument();
    const gets = api.calls.filter((c) => c.url.pathname === '/api/v1/platform/audit-log');
    expect(gets.at(-1)!.url.searchParams.get('action')).toBe('move.restored');
  });

  it('refuses a person who is not a platform admin and calls no platform route', async () => {
    const api = platformServer(false);
    renderApp('/orbit/settings/platform-audit-log');
    expect(await screen.findByText('You need platform admin access.')).toBeInTheDocument();
    expect(api.calls.some((c) => c.url.pathname.startsWith('/api/v1/platform'))).toBe(false);
  });
});
