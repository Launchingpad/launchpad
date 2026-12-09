import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { baseRoutes, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

const hook = {
  id: '0191f0a0-0000-7000-8000-000000000001',
  teamId: '0191f0a0-0000-7000-8000-0000000000aa',
  name: 'Monitoring',
  kind: 'generic',
  enabled: true,
  createdBy: null,
  createdAt: '2026-11-20T10:00:00Z',
  updatedAt: '2026-11-20T10:00:00Z',
};

// LAUN-318: a team's inbound webhooks. The secret is shown once and is never in a list.
describe('team inbound hooks', () => {
  afterEach(() => vi.restoreAllMocks());

  it('adds a hook, shows the secret once, then lists it without the secret', async () => {
    let items: unknown[] = [];
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/inbound-hooks': () => ({ json: { items } }),
      'POST /api/v1/orgs/:org/teams/:team/inbound-hooks': (r) => {
        sent = r.body;
        items = [hook];
        return { status: 201, json: { ...hook, secret: 'lpin_example_secret' } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Webhooks for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText('This team has no webhooks.');
    await user.type(within(dialog).getByLabelText('Webhook name'), 'Monitoring');
    await user.click(within(dialog).getByRole('button', { name: 'Add webhook' }));
    const status = await within(dialog).findByRole('status');
    expect(status).toHaveTextContent('lpin_example_secret');
    expect(status).toHaveTextContent(`/api/v1/hooks/${hook.id}`);
    expect(sent).toEqual({ name: 'Monitoring', kind: 'generic' });
    await user.click(within(status).getByRole('button', { name: 'I saved the secret' }));
    expect(within(dialog).queryByRole('status')).toBeNull();
    expect(await within(dialog).findByText('Monitoring')).toBeInTheDocument();
    expect(dialog).not.toHaveTextContent('lpin_example_secret');
  });

  it('turns a hook off and rotates its secret after a confirmation', async () => {
    const calls: unknown[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/inbound-hooks': () => ({ json: { items: [hook] } }),
      'PATCH /api/v1/orgs/:org/teams/:team/inbound-hooks/:hook': (r) => {
        calls.push(r.body);
        const b = r.body as { rotateSecret?: boolean };
        return { json: b.rotateSecret ? { ...hook, secret: 'lpin_new' } : { ...hook, enabled: false } };
      },
    });
    vi.spyOn(window, 'confirm').mockReturnValue(true);
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Webhooks for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Turn off webhook Monitoring' }));
    await waitFor(() => expect(calls).toContainEqual({ enabled: false }));
    await user.click(within(dialog).getByRole('button', { name: 'New secret for webhook Monitoring' }));
    expect(await within(dialog).findByRole('status')).toHaveTextContent('lpin_new');
    expect(calls).toContainEqual({ rotateSecret: true });
  });

  it('shows the server text for a 400', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/inbound-hooks': () => ({ json: { items: [] } }),
      'POST /api/v1/orgs/:org/teams/:team/inbound-hooks': () => ({
        status: 400,
        json: { error: 'name must be 1-100 characters', code: 'validation_failed' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Webhooks for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.type(await within(dialog).findByLabelText('Webhook name'), 'x');
    await user.click(within(dialog).getByRole('button', { name: 'Add webhook' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('name must be 1-100 characters');
  });
});
