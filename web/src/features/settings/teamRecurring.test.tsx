import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, labels, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { inZone, recurringSummary, repeatsOn } from './TeamRecurring';

// LAUN-263: a team's recurring issues, from the Teams settings page and from an issue.
function sched(over: Record<string, unknown> = {}) {
  return {
    id: 'r1',
    teamId: 'team1',
    creatorId: 'u1',
    title: 'Rotate keys',
    description: '',
    priority: 0,
    estimate: null,
    assigneeId: null,
    dueInDays: null,
    frequency: 'weekly',
    interval: 2,
    startDate: '2026-11-20',
    paused: false,
    pausedReason: null,
    failCount: 0,
    lastError: null,
    timeZone: 'Europe/London',
    runTime: '00:01',
    weekdays: [],
    labelIds: [],
    waitForDone: false,
    lastIssueId: null,
    lastIssueIdentifier: null,
    nextRunAt: '2026-12-01T00:01:00Z',
    lastRunAt: null,
    createdAt: '2026-11-20T10:00:00Z',
    updatedAt: '2026-11-20T10:00:00Z',
    ...over,
  };
}

describe('recurring issues', () => {
  it('summarises a schedule in words', () => {
    expect(recurringSummary({ frequency: 'daily', interval: 1 })).toBe('Every day');
    expect(recurringSummary({ frequency: 'weekly', interval: 3 })).toBe('Every 3 weeks');
    expect(recurringSummary({ frequency: 'monthly', interval: 1 })).toBe('Every month');
    expect(recurringSummary({ frequency: 'weekly', interval: 2, startDate: '2026-11-20' })).toBe(
      'Every 2 weeks on Fridays',
    );
    expect(recurringSummary({ frequency: 'monthly', interval: 1, startDate: '2026-01-31' })).toBe(
      'Every month on the 31st (the last day in a shorter month)',
    );
    expect(repeatsOn('monthly', '2026-11-02')).toBe('on the 2nd');
    expect(repeatsOn('monthly', '2026-11-13')).toBe('on the 13th');
    expect(repeatsOn('daily', '2026-11-20')).toBe('');
  });

  it('shows a moment in the team time zone', () => {
    expect(inZone('2026-07-01T23:01:00Z', 'Europe/London')).toBe('2 Jul 2026, 00:01 (Europe/London)');
    expect(inZone('2026-07-01T23:01:00Z', 'Not/AZone')).toContain('(UTC)');
  });

  it('lists, pauses, resumes and deletes from the team settings', async () => {
    let rows = [sched()];
    const sent: unknown[] = [];
    mockApi({
      ...baseRoutes([makeIssue(1)]),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({ json: { items: rows } }),
      'PATCH /api/v1/orgs/:org/teams/:team/recurring-issues/:id': (r) => {
        sent.push(r.body);
        rows = [sched(r.body as Record<string, unknown>)];
        return { json: rows[0] };
      },
      'DELETE /api/v1/orgs/:org/teams/:team/recurring-issues/:id': () => {
        rows = [];
        return { status: 204 };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    expect(await within(dialog).findByText('Rotate keys')).toBeInTheDocument();
    expect(
      within(dialog).getByText(
        /Every 2 weeks on Fridays, from 2026-11-20, next 1 Dec 2026, 00:01 \(Europe\/London\)/,
      ),
    ).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Pause Rotate keys' }));
    await within(dialog).findByText(/Every 2 weeks on Fridays, from 2026-11-20, paused$/);
    expect(sent).toEqual([{ paused: true }]);
    await user.click(within(dialog).getByRole('button', { name: 'Resume Rotate keys' }));
    await waitFor(() => expect(sent).toEqual([{ paused: true }, { paused: false }]));
    await user.click(within(dialog).getByRole('button', { name: 'Delete Rotate keys' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('Issues it made stay');
    await user.click(within(dialog).getByRole('button', { name: 'Keep Rotate keys' }));
    expect(within(dialog).getByText('Rotate keys')).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Delete Rotate keys' }));
    await user.click(within(dialog).getByRole('button', { name: 'Confirm delete Rotate keys' }));
    await within(dialog).findByText('No recurring issues yet.');
  });

  it('says why a schedule is paused and when it last made an issue', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({
        json: {
          items: [
            sched({ paused: true, pausedReason: 'access', lastRunAt: '2026-11-19T00:01:00Z' }),
            sched({ id: 'r2', title: 'Flaky', failCount: 2, lastError: 'failed' }),
          ],
        },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    expect(
      await within(dialog).findByText(/paused: its creator lost access to this team/),
    ).toBeInTheDocument();
    expect(within(dialog).getByText(/Last made 19 Nov 2026, 00:01 \(Europe\/London\)/)).toBeInTheDocument();
    expect(within(dialog).getByText(/2 failed runs in a row, retrying/)).toBeInTheDocument();
  });

  it('adds a schedule with a title and a repeat', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({ json: { items: [] } }),
      'POST /api/v1/orgs/:org/teams/:team/recurring-issues': (r) => {
        sent = r.body;
        return { status: 201, json: sched() };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Add recurring issue' }));
    const add = within(dialog).getAllByRole('button', { name: 'Add recurring issue' }).at(-1)!;
    expect(add).toBeDisabled(); // no title yet
    await user.type(within(dialog).getByLabelText('Title'), 'Weekly report');
    await user.selectOptions(within(dialog).getByLabelText('Repeat unit'), 'monthly');
    await user.type(within(dialog).getByLabelText(/Start date/), '2026-12-15');
    expect(within(dialog).getByText('Repeats on the 15th.')).toBeInTheDocument();
    await user.click(add);
    await waitFor(() =>
      expect(sent).toEqual({
        frequency: 'monthly',
        interval: 1,
        title: 'Weekly report',
        startDate: '2026-12-15',
      }),
    );
  });

  it('summarises weekdays and a run time', () => {
    expect(
      recurringSummary({
        frequency: 'weekly',
        interval: 1,
        startDate: '2026-11-20',
        weekdays: [1, 3],
        runTime: '09:30',
      }),
    ).toBe('Every week on Mondays and Wednesdays at 09:30');
    expect(recurringSummary({ frequency: 'weekly', interval: 2, weekdays: [1, 3, 5] })).toBe(
      'Every 2 weeks on Mondays, Wednesdays and Fridays',
    );
    expect(recurringSummary({ frequency: 'daily', interval: 1, runTime: '00:01' })).toBe('Every day');
    expect(recurringSummary({ frequency: 'daily', interval: 1, runTime: '07:00' })).toBe(
      'Every day at 07:00',
    );
  });

  it('shows labels, the wait option and a link to the last issue made', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({
        json: {
          items: [
            sched({
              waitForDone: true,
              labelIds: ['l1', 'l2'],
              lastIssueId: 'i9',
              lastIssueIdentifier: 'ORB-9',
              lastRunAt: '2026-11-19T00:01:00Z',
            }),
          ],
        },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const link = await within(dialog).findByRole('link', { name: 'ORB-9' });
    expect(link).toHaveAttribute('href', '/orbit/issue/ORB-9');
    expect(within(dialog).getByText('Waits until the last issue is done, 2 labels')).toBeInTheDocument();
  });

  it('edits the title and the schedule and sends only what changed', async () => {
    let row = sched({ labelIds: ['l1'] });
    const sent: unknown[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({ json: { items: [row] } }),
      'PATCH /api/v1/orgs/:org/teams/:team/recurring-issues/:id': (r) => {
        sent.push(r.body);
        row = sched({ ...(r.body as Record<string, unknown>) });
        return { json: row };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Edit Rotate keys' }));
    const form = within(dialog).getByRole('form', { name: 'Edit Rotate keys' });
    const save = within(form).getByRole('button', { name: 'Save changes' });
    const title = within(form).getByLabelText('Title');
    expect(title).toHaveValue('Rotate keys');
    await user.clear(title);
    await user.type(title, 'Rotate all keys');
    await user.click(within(form).getByRole('checkbox', { name: 'Friday' }));
    fireEvent.change(within(form).getByLabelText('Time of day (team time zone)'), {
      target: { value: '08:15' },
    });
    await user.click(within(form).getByRole('checkbox', { name: /Wait until the last issue is done/ }));
    await user.click(save);
    await waitFor(() =>
      expect(sent).toEqual([
        { title: 'Rotate all keys', runTime: '08:15', weekdays: [5], waitForDone: true },
      ]),
    );
    await waitFor(() => expect(within(dialog).queryByRole('form')).not.toBeInTheDocument());
  });

  it('opens an edit on its title, disables Save without changes and returns focus to Edit', async () => {
    const sent: unknown[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({ json: { items: [sched()] } }),
      'PATCH /api/v1/orgs/:org/teams/:team/recurring-issues/:id': (r) => {
        sent.push(r.body);
        return { json: sched() };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Edit Rotate keys' }));
    const form = within(dialog).getByRole('form', { name: 'Edit Rotate keys' });
    expect(within(form).getByLabelText('Title')).toHaveFocus();
    expect(within(form).getByLabelText('Repeat unit')).toBeInTheDocument();
    expect(within(form).getByRole('button', { name: 'Save changes' })).toBeDisabled();
    expect(sent).toEqual([]);
    await user.click(within(form).getByRole('button', { name: 'Cancel' }));
    await waitFor(() =>
      expect(within(dialog).getByRole('button', { name: 'Edit Rotate keys' })).toHaveFocus(),
    );
  });

  it('refuses an empty title or a bad every-N in the edit form', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({ json: { items: [sched()] } }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Edit Rotate keys' }));
    const form = within(dialog).getByRole('form', { name: 'Edit Rotate keys' });
    await user.clear(within(form).getByLabelText('Title'));
    expect(within(form).getByRole('button', { name: 'Save changes' })).toBeDisabled();
    await user.type(within(form).getByLabelText('Title'), 'x');
    expect(within(form).getByRole('button', { name: 'Save changes' })).toBeEnabled();
    fireEvent.change(within(form).getByLabelText(/Repeat every/), { target: { value: '60' } }); // weekly: at most 52
    expect(within(form).getByRole('button', { name: 'Save changes' })).toBeDisabled();
  });

  it('adds a schedule with labels, weekdays and a run time', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/recurring-issues': () => ({ json: { items: [] } }),
      'POST /api/v1/orgs/:org/teams/:team/recurring-issues': (r) => {
        sent = r.body;
        return { status: 201, json: sched() };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Recurring issues for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Add recurring issue' }));
    await user.type(within(dialog).getByLabelText('Title'), 'Standup notes');
    await user.click(within(dialog).getByRole('checkbox', { name: 'Tuesday' }));
    await user.click(within(dialog).getByRole('checkbox', { name: 'Thursday' }));
    fireEvent.change(within(dialog).getByLabelText('Time of day (team time zone)'), {
      target: { value: '10:00' },
    });
    await user.click(await within(dialog).findByRole('checkbox', { name: labels[0]!.name }));
    await user.click(within(dialog).getAllByRole('button', { name: 'Add recurring issue' }).at(-1)!);
    await waitFor(() =>
      expect(sent).toEqual({
        frequency: 'weekly',
        interval: 1,
        weekdays: [2, 4],
        runTime: '10:00',
        title: 'Standup notes',
        labels: [labels[0]!.id],
      }),
    );
  });
});
