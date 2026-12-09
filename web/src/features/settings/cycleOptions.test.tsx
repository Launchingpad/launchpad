import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, team } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-268 (decisions-T70): the cycle options dialog on the Teams page.
function server(extra: Parameters<typeof mockApi>[0] = {}) {
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/teams': () => ({
      json: { items: [{ ...team, cyclesEnabled: true }], nextCursor: null },
    }),
    ...extra,
  });
}

const patches = (api: ReturnType<typeof server>) => api.calls.filter((c) => c.method === 'PATCH');

describe('cycle options dialog (LAUN-268)', () => {
  it('sends only the changed fields', async () => {
    const api = server({
      'PATCH /api/v1/orgs/:org/teams/:team': () => ({
        json: { ...team, cyclesEnabled: true, cycleCooldownDays: 3, cycleAutoAdd: true },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Cycle options for ORB' }));
    const dialog = await screen.findByRole('dialog', { name: 'Cycle options for ORB' });
    const cooldown = within(dialog).getByLabelText('Cooldown (days)');
    await user.clear(cooldown);
    await user.type(cooldown, '3');
    await user.click(
      within(dialog).getByRole('switch', { name: 'Add started and completed issues to the current cycle' }),
    );
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    expect(patches(api)[0]!.body).toEqual({ cycleCooldownDays: 3, cycleAutoAdd: true });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('refuses a bad number on the page and sends nothing', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Cycle options for ORB' }));
    const dialog = await screen.findByRole('dialog', { name: 'Cycle options for ORB' });
    const upcoming = within(dialog).getByLabelText('Upcoming cycles');
    await user.clear(upcoming);
    await user.type(upcoming, '9');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Enter a whole number from 1 to 6.');
    expect(patches(api)).toHaveLength(0);
  });

  it('shows a fixed sentence when the server refuses', async () => {
    server({
      'PATCH /api/v1/orgs/:org/teams/:team': () => ({ status: 403, json: { error: 'x', code: 'forbidden' } }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Cycle options for ORB' }));
    const dialog = await screen.findByRole('dialog', { name: 'Cycle options for ORB' });
    await user.click(within(dialog).getByRole('switch', { name: 'Roll open issues over' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent(
      'You need admin access to change the cycle options.',
    );
  });
});
