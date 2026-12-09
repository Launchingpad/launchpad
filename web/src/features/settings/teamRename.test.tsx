import { renderHook, screen, waitFor, within } from '@testing-library/react';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import type { ReactNode } from 'react';
import { OrgProvider } from '../../api/org';
import { keys } from '../../api/keys';
import { useRenameTeam } from '../../api/queries';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, states, team } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-99: rename a team from Settings, Teams. The key is fixed; the sidebar follows.
describe('rename a team', () => {
  it('sends the new name, closes, and the table and sidebar show it', async () => {
    let current = { ...team };
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [current], nextCursor: null } }),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        current = { ...current, name: (r.body as { name: string }).name };
        return { json: current };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Rename team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const input = within(dialog).getByLabelText('Team name');
    await user.clear(input);
    await user.type(input, '  Orbit Apps ');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(
      await within(await screen.findByRole('table', { name: 'Teams' })).findByText('Orbit Apps'),
    ).toBeInTheDocument();
    expect(sent).toEqual({ name: 'Orbit Apps' });
    // Back in the app, the sidebar shows the new name (it reads the same teams query).
    await user.click(screen.getByRole('link', { name: /Back to app/ }));
    expect(
      await within(await screen.findByLabelText('Sidebar')).findByText('Orbit Apps'),
    ).toBeInTheDocument();
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('refuses an empty name before any call and shows a fixed sentence on a server error', async () => {
    let calls = 0;
    mockApi({
      ...baseRoutes(),
      'PATCH /api/v1/orgs/:org/teams/:team': () => {
        calls++;
        return { status: 403, json: { error: 'RAW', code: 'forbidden' } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Rename team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const input = within(dialog).getByLabelText('Team name');
    await user.clear(input);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Enter 1 to 200 characters.');
    expect(calls).toBe(0);
    await user.type(input, 'New');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'You need admin access to rename a team.',
    );
    expect(within(dialog).queryByText('RAW')).not.toBeInTheDocument();
  });

  // LAUN-343: the default status of a team.
  it('changes the default status and sends only that field', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        return { json: { ...team, defaultStateId: (r.body as { defaultStateId: string }).defaultStateId } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Rename team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const select = await within(dialog).findByLabelText('Default status');
    await waitFor(() => expect(select).toHaveValue(team.defaultStateId));
    const other = states.find((s) => s.id !== team.defaultStateId)!;
    await user.selectOptions(select, other.id);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(sent).toEqual({ defaultStateId: other.id });
  });

  // LAUN-259: sub-issue automation switches.
  it('turns the sub-issue switches on and sends only those fields', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        return { json: { ...team, ...(r.body as object) } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Rename team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const parent = within(dialog).getByLabelText('Close the parent when all sub-issues are done');
    const kids = within(dialog).getByLabelText('Close open sub-issues when the parent is done or canceled');
    expect(parent).not.toBeChecked();
    expect(kids).not.toBeChecked();
    await user.click(parent);
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(sent).toEqual({ autoCloseParent: true });
  });

  it('asks to confirm before turning the sub-issue close on, then sends the field', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        return { json: { ...team, ...(r.body as object) } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Rename team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(
      within(dialog).getByLabelText('Close open sub-issues when the parent is done or canceled'),
    );
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'Moving a parent to Done also marks ALL its open sub-issues Done. Use Canceled to drop work you did not do.',
    );
    expect(sent).toBeNull();
    // Back leaves the dialog open and sends nothing.
    await user.click(within(dialog).getByRole('button', { name: 'Back' }));
    expect(within(dialog).queryByRole('alert')).not.toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Confirm' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(sent).toEqual({ autoCloseChildren: true });
  });

  it('turning the sub-issue close off needs no confirm', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({
        json: { items: [{ ...team, autoCloseChildren: true }], nextCursor: null },
      }),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        return { json: { ...team, ...(r.body as object) } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Rename team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(
      within(dialog).getByLabelText('Close open sub-issues when the parent is done or canceled'),
    );
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(sent).toEqual({ autoCloseChildren: false });
  });

  it('a member gets no Rename button', async () => {
    const base = baseRoutes();
    mockApi({
      ...base,
      'GET /api/v1/auth/session': (r) => {
        const out = base['GET /api/v1/auth/session']!(r) as { json: { orgs: { role: string }[] } };
        out.json.orgs[0]!.role = 'member';
        return out;
      },
    });
    renderApp('/orbit/settings/teams');
    await screen.findByText('You need admin access.');
    expect(screen.queryByRole('button', { name: /Rename team/ })).not.toBeInTheDocument();
  });

  it('refreshes product team names and issue details, not only the teams list', async () => {
    document.cookie = 'odt_csrf=csrf-test; path=/';
    mockApi({
      ...baseRoutes(),
      'PATCH /api/v1/orgs/:org/teams/:team': () => ({ json: { ...team, name: 'Renamed' } }),
    });
    const qc = new QueryClient();
    qc.setQueryData(keys.teams('orbit'), [team]);
    qc.setQueryData(keys.products('orbit'), []);
    qc.setQueryData(keys.products('orbit').concat(['alpha']), {});
    qc.setQueryData(keys.issue('orbit', 'ORB-1'), {});
    qc.setQueryData(keys.labels('orbit'), []);
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>
        <OrgProvider slug="orbit">{children}</OrgProvider>
      </QueryClientProvider>
    );
    const { result } = renderHook(() => useRenameTeam(), { wrapper });
    await result.current.mutateAsync({ team: 'ORB', name: 'Renamed' });
    await waitFor(() => expect(qc.getQueryState(keys.products('orbit'))?.isInvalidated).toBe(true));
    expect(qc.getQueryState(keys.products('orbit').concat(['alpha']))?.isInvalidated).toBe(true);
    expect(qc.getQueryState(keys.issue('orbit', 'ORB-1'))?.isInvalidated).toBe(true);
    expect(qc.getQueryState(keys.labels('orbit'))?.isInvalidated).toBe(false);
  });
});
