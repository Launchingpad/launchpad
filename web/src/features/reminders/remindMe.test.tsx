import { act, fireEvent, screen, waitFor } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Project, Reminder } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { toLocalInput } from '../../lib/snooze';
import ui from '../../styles/ui.module.css';

const ID = '01a00000-0000-7000-8000-000000000001';

const project = (): Project =>
  projectOf({
    labels: [],
    id: ID,
    name: 'Alpha launch',
    description: '',
    content: '',
    contentTruncated: false,
    state: 'started',
    lead: null,
    startDate: null,
    targetDate: null,
    teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
    version: 1,
    createdAt: '2026-10-01T00:00:00Z',
    updatedAt: '2026-10-01T00:00:00Z',
    startedAt: null,
    completedAt: null,
    canceledAt: null,
    archivedAt: null,
    updateSchedule: { frequency: 'none', weekday: 5, hour: 9 },
    avatarUrl: null,
    emoji: null,
    issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
  }) as Project;

// LAUN-293: Remind me on the project page.
function server(reminders: Reminder[]) {
  const rows = [...reminders];
  const api = joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: project() }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/reminders': () => ({ json: { items: rows } }),
      'PUT /api/v1/orgs/:org/projects/:project/reminder': (r) => {
        const at = (r.body as { remindAt: string }).remindAt;
        rows.splice(0, rows.length, {
          id: 'r1',
          targetType: 'project',
          targetId: ID,
          remindAt: at,
          createdAt: '2026-11-19T10:00:00Z',
        });
        return { json: rows[0] };
      },
      'DELETE /api/v1/orgs/:org/reminders/:reminder': () => {
        rows.splice(0, rows.length);
        return { status: 204 };
      },
    },
  });
  return { api, rows };
}

describe('Remind me', () => {
  it('sets a reminder from a quick choice, then shows its time and can cancel it', async () => {
    const { api } = server([]);
    renderApp(`/orbit/projects/${ID}`);
    const trigger = await screen.findByRole('button', { name: 'Remind me' });
    act(() => trigger.click());
    act(() => screen.getByRole('menuitem', { name: /Tomorrow, 9:00/ }).click());
    await waitFor(() => expect(callsTo(api, 'PUT', `/projects/${ID}/reminder`)).toHaveLength(1));
    const sent = (callsTo(api, 'PUT', `/projects/${ID}/reminder`)[0]!.body as { remindAt: string }).remindAt;
    expect(Date.parse(sent)).toBeGreaterThan(Date.now());
    // The trigger now names the time.
    const set = await screen.findByRole('button', { name: /Change reminder/ });
    act(() => set.click());
    act(() => screen.getByRole('menuitem', { name: 'Cancel reminder' }).click());
    await waitFor(() => expect(callsTo(api, 'DELETE', '/reminders/r1')).toHaveLength(1));
    expect(await screen.findByRole('button', { name: 'Remind me' })).toBeInTheDocument();
  });

  it('shows the time of an existing reminder', async () => {
    server([
      {
        id: 'r1',
        targetType: 'project',
        targetId: ID,
        remindAt: '2099-01-01T09:00:00Z',
        createdAt: '2026-11-19T10:00:00Z',
      },
    ]);
    renderApp(`/orbit/projects/${ID}`);
    expect(await screen.findByRole('button', { name: /Change reminder/ })).toBeInTheDocument();
  });

  it('sets a picked time from the date box, and refuses a past time', async () => {
    const { api } = server([]);
    renderApp(`/orbit/projects/${ID}`);
    const trigger = await screen.findByRole('button', { name: 'Remind me' });
    act(() => trigger.click());
    act(() => screen.getByRole('menuitem', { name: 'Pick a date and time…' }).click());
    const box = await screen.findByLabelText('Date and time');
    expect(box).toHaveClass(ui.input!);
    expect(screen.getByLabelText('Reminder time')).toHaveClass(ui.input!);
    fireEvent.change(box, { target: { value: '2001-01-01' } });
    expect(screen.getByRole('button', { name: 'Set' })).toBeDisabled();
    expect(screen.getByText('Pick a time in the future.')).toBeInTheDocument();
    const day = new Date(Date.now() + 30 * 86_400_000);
    const iso = toLocalInput(day).slice(0, 10);
    fireEvent.change(box, { target: { value: iso } });
    act(() => screen.getByRole('button', { name: 'Set' }).click());
    await waitFor(() => expect(callsTo(api, 'PUT', `/projects/${ID}/reminder`)).toHaveLength(1));
    const sent = (callsTo(api, 'PUT', `/projects/${ID}/reminder`)[0]!.body as { remindAt: string }).remindAt;
    // The time part is the default 09:00 of the new day, in the browser's zone.
    expect(new Date(sent).getHours()).toBe(9);
    expect(Date.parse(sent)).toBe(new Date(day.getFullYear(), day.getMonth(), day.getDate(), 9, 0).getTime());
  });
});
