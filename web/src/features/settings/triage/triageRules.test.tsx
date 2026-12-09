import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { TriageRule, TriageRules } from '../../../api/types';
import { baseRoutes, labels, members, mockApi, team } from '../../../test/mockApi';
import { renderApp } from '../../../test/render';

// LAUN-282: Settings, Triage rules. The requests are the contract: PUT {rules: [...]}, POST .../preview {issue}.

const page = <T,>(items: T[]) => ({ items, nextCursor: null });

const rule = (over: Partial<TriageRule> = {}): TriageRule => ({
  id: 'r1',
  name: 'Intake',
  enabled: true,
  match: { labelIds: [], priorities: [1], unassigned: true, projectId: null },
  set: { assigneeId: members[0]!.id, projectId: null, priority: 2, addLabelIds: [] },
  problem: null,
  ...over,
});

function server(rules: TriageRule[]) {
  const cur: TriageRules = { teamId: team.id, mode: 'first', rules };
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/onboarding': () => ({ json: { steps: [], remaining: 0, capabilities: [] } }),
    'GET /api/v1/orgs/:org/teams': () => ({ json: page([team]) }),
    'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
    'GET /api/v1/orgs/:org/teams/:team/triage-rules': () => ({ json: cur }),
    'PUT /api/v1/orgs/:org/teams/:team/triage-rules': (r) => {
      const body = r.body as { rules: { name: string }[]; mode: 'first' | 'all' };
      cur.mode = body.mode;
      cur.rules = body.rules.map((x, i) => rule({ id: `n${i}`, name: x.name }));
      return { json: cur };
    },
    'POST /api/v1/orgs/:org/teams/:team/triage-rules/preview': () => ({
      json: {
        matched: true,
        ruleId: 'r1',
        ruleName: 'Intake',
        changes: ['priority'],
        skipped: [],
        rules: [{ ruleId: 'r1', ruleName: 'Intake', changes: ['priority'], skipped: [] }],
      },
    }),
  });
}

describe('Triage rules page (LAUN-282)', () => {
  it('shows a rule and its problem flag', async () => {
    server([rule({ problem: 'assignee_no_access' })]);
    renderApp('/orbit/settings/triage-rules');
    expect(await screen.findByRole('heading', { name: 'Triage rules' })).toBeInTheDocument();
    expect(await screen.findByLabelText('Rule 1 name')).toHaveValue('Intake');
    expect(screen.getByText(/cannot see this team now/)).toBeInTheDocument();
  });

  it('adds a rule, refuses one with no action, and saves the whole list', async () => {
    const api = server([rule()]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/triage-rules');
    await screen.findByLabelText('Rule 1 name');
    await user.click(screen.getByRole('button', { name: 'Add rule' }));
    await user.type(screen.getByLabelText('Rule 2 name'), 'Later');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(
      'Rule 2 needs a name and at least one action.',
    );
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(false);
    await user.selectOptions(screen.getAllByLabelText('set the priority to')[1]!, '3');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Saved.')).toBeInTheDocument();
    const put = api.calls.find((c) => c.method === 'PUT')!;
    expect(put.url.pathname).toBe('/api/v1/orgs/orbit/teams/ORB/triage-rules');
    expect(put.body).toEqual({
      mode: 'first',
      rules: [
        {
          name: 'Intake',
          enabled: true,
          match: { labelIds: [], priorities: [1], unassigned: true, projectId: null },
          set: { assigneeId: members[0]!.id, projectId: null, priority: 2, addLabelIds: [] },
        },
        {
          name: 'Later',
          enabled: true,
          match: { labelIds: [], priorities: [], unassigned: false, projectId: null },
          set: { assigneeId: null, projectId: null, priority: 3, addLabelIds: [] },
        },
      ],
    });
  });

  it('moves a rule down and removes one', async () => {
    const api = server([rule(), rule({ id: 'r2', name: 'Second' })]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/triage-rules');
    await screen.findByLabelText('Rule 1 name');
    await user.click(screen.getByRole('button', { name: 'Move rule 1 down' }));
    expect(screen.getByLabelText('Rule 1 name')).toHaveValue('Second');
    await user.click(screen.getByRole('button', { name: 'Remove rule 2' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Saved.');
    expect(
      (api.calls.find((c) => c.method === 'PUT')!.body as { rules: { name: string }[] }).rules.map(
        (r) => r.name,
      ),
    ).toEqual(['Second']);
    expect(labels.length).toBeGreaterThan(0);
  });

  it('saves the mode "all" (LAUN-390)', async () => {
    const api = server([rule()]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/triage-rules');
    await screen.findByLabelText('Rule 1 name');
    await user.selectOptions(screen.getByLabelText('When more than one rule matches'), 'all');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await screen.findByText('Saved.');
    expect((api.calls.find((c) => c.method === 'PUT')!.body as { mode: string }).mode).toBe('all');
  });

  it('previews an issue without saving', async () => {
    const api = server([rule()]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/triage-rules');
    await user.type(await screen.findByLabelText('ORB preview issue'), 'ORB-4');
    await user.click(screen.getByRole('button', { name: 'Preview' }));
    expect(
      await screen.findByText(/Rule "Intake" matches\. It would change: priority\./),
    ).toBeInTheDocument();
    expect(api.calls.find((c) => c.method === 'POST')?.body).toEqual({ issue: 'ORB-4' });
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(false);
  });

  it('Enter in the preview box runs the dry run and never saves the rules', async () => {
    const api = server([rule()]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/triage-rules');
    await user.type(await screen.findByLabelText('ORB preview issue'), 'ORB-4{Enter}');
    expect(await screen.findByText(/Rule "Intake" matches/)).toBeInTheDocument();
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(false);
    expect(api.calls.filter((c) => c.method === 'POST')).toHaveLength(1);
  });

  it('lets a rule that lost its action be saved as it is', async () => {
    const api = server([
      rule({
        problem: 'no_action',
        set: { assigneeId: null, projectId: null, priority: null, addLabelIds: [] },
      }),
    ]);
    const user = userEvent.setup();
    renderApp('/orbit/settings/triage-rules');
    expect(await screen.findByText(/no action left/)).toBeInTheDocument();
    await user.type(await screen.findByLabelText('Rule 1 name'), ' 2');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(await screen.findByText('Saved.')).toBeInTheDocument();
    expect(api.calls.some((c) => c.method === 'PUT')).toBe(true);
  });
});
