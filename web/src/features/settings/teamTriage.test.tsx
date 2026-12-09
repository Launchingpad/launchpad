import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { states } from '../../test/mockApi';
import { baseRoutes, mockApi, team } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { pickableStates } from '../issues/pickableStates';
import { triageSummary } from './TeamTriage';

// LAUN-283: the per-team Triage settings (decisions-T106).
describe('team triage settings', () => {
  it('summarises the switch in words', () => {
    expect(triageSummary({ triageEnabled: true, triageRequirePriority: false })).toBe('On');
    expect(triageSummary({ triageEnabled: true, triageRequirePriority: true })).toBe('On, priority required');
    expect(triageSummary({ triageEnabled: false, triageRequirePriority: true })).toBe('Off');
  });

  it('hides Triage states in a picker when the team turned Triage off, but keeps the issue own state', () => {
    const triage = { ...states[0]!, id: 'tri', type: 'triage' as const, name: 'Triage' };
    const all = [triage, ...states.slice(1)];
    expect(pickableStates(all, { triageEnabled: true })).toHaveLength(all.length);
    expect(pickableStates(all, { triageEnabled: false }).some((s) => s.type === 'triage')).toBe(false);
    expect(pickableStates(all, { triageEnabled: false }, 'tri').some((s) => s.id === 'tri')).toBe(true);
  });

  it('saves the switch, the required priority, the mode, the rotation and the duty list', async () => {
    let sent: unknown = null;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/triage': () => ({
        json: {
          teamId: team.id,
          enabled: true,
          requirePriority: false,
          mode: 'none',
          rotation: 'none',
          duty: [],
          onDuty: [],
        },
      }),
      'PUT /api/v1/orgs/:org/teams/:team/triage': (r) => {
        sent = r.body;
        return { json: { teamId: team.id, ...(r.body as object), onDuty: [] } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Triage for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    const save = await within(dialog).findByRole('button', { name: 'Save' });
    expect(save).toBeDisabled(); // nothing changed
    await user.click(within(dialog).getByLabelText('Require a priority before an issue leaves Triage'));
    await user.selectOptions(within(dialog).getByLabelText('Triage responsibility'), 'assign');
    await user.selectOptions(within(dialog).getByLabelText('Triage rotation'), 'week');
    await user.selectOptions(within(dialog).getByLabelText('Add a person on duty'), 'u1');
    await user.click(within(dialog).getByRole('button', { name: 'Add' }));
    await user.click(within(dialog).getByRole('button', { name: 'Save' }));
    await screen.findByRole('table', { name: 'Teams' });
    expect(sent).toEqual({
      enabled: true,
      requirePriority: true,
      mode: 'assign',
      rotation: 'week',
      duty: ['u1'],
    });
  });

  it('flags a person on duty who is no longer eligible and offers a retry when the load fails', async () => {
    let calls = 0;
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams/:team/triage': () => {
        calls += 1;
        if (calls === 1) return { status: 500, json: { error: 'x', code: 'internal' } };
        return {
          json: {
            teamId: team.id,
            enabled: true,
            requirePriority: false,
            mode: 'notify',
            rotation: 'none',
            duty: [{ userId: 'u1', eligible: false }],
            onDuty: [],
          },
        };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/teams');
    await user.click(await screen.findByRole('button', { name: 'Triage for team ORB' }));
    const dialog = await screen.findByRole('dialog');
    await user.click(await within(dialog).findByRole('button', { name: 'Retry' }));
    expect(await within(dialog).findByText(/not eligible/)).toBeInTheDocument();
  });
});
