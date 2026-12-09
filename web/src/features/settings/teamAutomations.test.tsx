import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi, team } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { automationSummary } from './TeamAutomations';

// LAUN-257: the two team automations, off by default, with a warning step before the close turns on.
describe('team automations', () => {
  it('summarises the settings in words', () => {
    expect(automationSummary({ autoCloseDays: null, autoArchiveMonths: null })).toBe('Off');
    expect(automationSummary({ autoCloseDays: 60, autoArchiveMonths: 1 })).toBe(
      'Cancel after 60 days, Archive after 1 month',
    );
  });

  it('asks before the close automation turns on, then sends both fields', async () => {
    let sent: unknown = null;
    let current = { ...team };
    mockApi({
      ...baseRoutes([makeIssue(1)]),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [current], nextCursor: null } }),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        current = { ...current, ...(r.body as object) };
        return { json: current };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Automations for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const save = within(dialog).getByRole('button', { name: 'Save' });
    expect(save).toBeDisabled(); // nothing changed
    await user.click(within(dialog).getByLabelText('Cancel stale issues'));
    await user.selectOptions(within(dialog).getByLabelText('Cancel after days'), '60');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    // The warning step: nothing is sent yet.
    const alert = await within(dialog).findByRole('alert');
    expect(alert).toHaveTextContent('60 days');
    expect(alert).toHaveTextContent('up to 200 issues per hour');
    expect(alert).toHaveTextContent('SYSTEM move to Canceled');
    expect(alert).toHaveTextContent('Nobody is notified');
    await waitFor(() =>
      expect(within(dialog).getAllByRole('alert')[0]).toHaveTextContent('up to 1 issues match'),
    ); // the upper bound
    expect(alert).toHaveTextContent('over-estimate');
    expect(sent).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Confirm and save' }));
    await within(await screen.findByRole('table', { name: 'Teams' })).findByText('Cancel after 60 days');
    expect(sent).toEqual({ autoCloseDays: 60, autoArchiveMonths: null });
  });

  it('turning archive on also asks first', async () => {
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
    await user.click(await screen.findByRole('button', { name: 'Automations for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByLabelText('Archive closed issues'));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Archive after 6 months');
    await user.click(within(dialog).getByRole('button', { name: 'Confirm and save' }));
    await screen.findByRole('table', { name: 'Teams' });
    expect(sent).toEqual({ autoCloseDays: null, autoArchiveMonths: 6 });
  });

  it('shows a fixed sentence when the server refuses', async () => {
    mockApi({
      ...baseRoutes(),
      'PATCH /api/v1/orgs/:org/teams/:team': () => ({
        status: 403,
        json: { error: 'RAW', code: 'forbidden' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Automations for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(within(dialog).getByLabelText('Archive closed issues'));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await user.click(await within(dialog).findByRole('button', { name: 'Confirm and save' }));
    expect(
      await within(dialog).findByText('You need admin access to change the automations.'),
    ).toBeInTheDocument();
    expect(within(dialog).queryByText('RAW')).not.toBeInTheDocument();
  });

  it('warns when the archive setting is shortened', async () => {
    let sent: unknown = null;
    const withArchive = { ...team, autoArchiveMonths: 12 as const };
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [withArchive], nextCursor: null } }),
      'PATCH /api/v1/orgs/:org/teams/:team': (r) => {
        sent = r.body;
        return { json: { ...withArchive, ...(r.body as object) } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Automations for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.selectOptions(within(dialog).getByLabelText('Archive after months'), '1');
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Archive after 1 month');
    expect(sent).toBeNull();
    await user.click(within(dialog).getByRole('button', { name: 'Confirm and save' }));
    await screen.findByRole('table', { name: 'Teams' });
    expect(sent).toEqual({ autoCloseDays: null, autoArchiveMonths: 1 });
  });
});
