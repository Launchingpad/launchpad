import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { ProjectTemplate } from '../../api/types';
import { callsTo, joinServer, MARKER } from '../../test/join';
import { type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { NAME_RULE, NAME_TAKEN, TITLE_RULE, VALUE_TEXT } from './projectTemplateText';

// LAUN-278 (decisions-T98): Settings, Project templates.

const T1 = '01c00000-0000-7000-8000-000000000001';
const STATE = '01c00000-0000-7000-8000-0000000000aa';

const tpl = (over: Partial<ProjectTemplate> = {}): ProjectTemplate => ({
  id: T1,
  teamId: null,
  teamKey: null,
  name: 'Launch',
  description: 'Ship it',
  content: '',
  emoji: null,
  statusId: null,
  leadId: null,
  startOffsetDays: 1,
  targetOffsetDays: 30,
  teamIds: ['team1'],
  labelIds: [],
  milestones: [{ name: 'Alpha', description: '', targetOffsetDays: 7 }],
  issues: [
    {
      teamId: 'team1',
      title: 'Design',
      description: 'keep me',
      priority: 2,
      stateId: STATE,
      milestoneIndex: 0,
      subIssues: [{ teamId: 'team1', title: 'Sketch', description: '' }],
    },
  ],
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  ...over,
});

function setup(
  opts: { role?: 'admin' | 'member'; routes?: Record<string, Handler>; rows?: ProjectTemplate[] } = {},
) {
  const rows = opts.rows ?? [tpl()];
  const api = joinServer({
    role: opts.role,
    routes: {
      'GET /api/v1/orgs/:org/project-templates': () => ({ json: { items: rows } }),
      'GET /api/v1/orgs/:org/project-labels': () => ({ json: { items: [], nextCursor: null } }),
      'POST /api/v1/orgs/:org/project-templates': (r) => {
        const t = tpl({
          ...(r.body as object),
          id: `01c00000-0000-7000-8000-0000000000${rows.length + 10}`,
        } as Partial<ProjectTemplate>);
        rows.push(t);
        return { status: 201, json: t };
      },
      'PATCH /api/v1/orgs/:org/project-templates/:template': (r) => {
        const t = rows.find((x) => x.id === r.params.template)!;
        Object.assign(t, r.body);
        return { json: t };
      },
      'DELETE /api/v1/orgs/:org/project-templates/:template': (r) => {
        rows.splice(
          rows.findIndex((x) => x.id === r.params.template),
          1,
        );
        return { status: 204 };
      },
      ...opts.routes,
    },
  });
  return { api, rows };
}

describe('Settings, Project templates (LAUN-278)', () => {
  it('a member gets the admin notice and no list request', async () => {
    const { api } = setup({ role: 'member' });
    renderApp('/orbit/settings/project-templates');
    expect(await screen.findByRole('heading', { name: 'You need admin access.' })).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/project-templates')).toHaveLength(0);
  });

  it('lists templates by scope with a summary of what they make', async () => {
    setup({
      rows: [
        tpl(),
        tpl({ id: '01c00000-0000-7000-8000-000000000002', name: 'Squad', teamKey: 'ORB', teamId: 'team1' }),
      ],
    });
    renderApp('/orbit/settings/project-templates');
    const org = await screen.findByRole('list', { name: 'Whole org' });
    expect(within(org).getByText('Launch')).toBeInTheDocument();
    expect(within(org).getByText(/1 milestone, 2 issues/)).toBeInTheDocument();
    expect(within(screen.getByRole('list', { name: 'Team ORB' })).getByText('Squad')).toBeInTheDocument();
  });

  it('creates a template with a milestone, an issue and a sub-issue: the body holds exactly those', async () => {
    const { api } = setup({ rows: [] });
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), '  Kickoff ');
    await user.click(within(dlg).getByRole('checkbox', { name: /ORB Orbit/ }));
    await user.click(within(dlg).getByRole('button', { name: 'Add a milestone' }));
    await user.type(within(dlg).getByRole('textbox', { name: 'Milestone 1 name' }), 'Beta');
    await user.type(
      within(dlg).getByRole('textbox', { name: 'Milestone 1 target (days after creation)' }),
      '14',
    );
    await user.click(within(dlg).getByRole('button', { name: 'Add an issue' }));
    await user.type(within(dlg).getByRole('textbox', { name: 'Issue 1 title' }), 'Plan');
    await user.selectOptions(within(dlg).getByRole('combobox', { name: 'Issue 1 milestone' }), 'Beta');
    await user.click(within(dlg).getByRole('button', { name: 'Add a sub-issue to issue 1' }));
    await user.type(within(dlg).getByRole('textbox', { name: 'Issue 1 sub-issue 1 title' }), 'Outline');
    await user.type(within(dlg).getByRole('textbox', { name: /^Target/ }), '30');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const posts = callsTo(api, 'POST', '/project-templates');
    expect(posts).toHaveLength(1);
    expect(posts[0]!.body).toEqual({
      name: 'Kickoff',
      description: '',
      content: '',
      teamIds: ['team1'],
      labelIds: [],
      targetOffsetDays: 30,
      milestones: [{ name: 'Beta', description: '', targetOffsetDays: 14 }],
      issues: [
        {
          teamId: 'team1',
          title: 'Plan',
          description: '',
          milestoneIndex: 0,
          subIssues: [{ teamId: 'team1', title: 'Outline', description: '' }],
        },
      ],
    });
  });

  it('an edit keeps the issue fields the editor does not show', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Edit Launch' }));
    const dlg = await screen.findByRole('dialog');
    const title = within(dlg).getByRole('textbox', { name: 'Issue 1 title' });
    await user.clear(title);
    await user.type(title, 'Design v2');
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const body = callsTo(api, 'PATCH', `/project-templates/${T1}`)[0]!.body as {
      issues: Record<string, unknown>[];
    };
    expect(body.issues[0]).toMatchObject({
      title: 'Design v2',
      description: 'keep me',
      stateId: STATE,
      priority: 2,
      milestoneIndex: 0,
    });
    expect(body.issues[0]!.subIssues).toEqual([{ teamId: 'team1', title: 'Sketch', description: '' }]);
  });

  it('edits an issue description, estimate and due offset, and the template content and emoji', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Edit Launch' }));
    const dlg = await screen.findByRole('dialog');
    const desc = within(dlg).getByRole('textbox', { name: 'Issue 1 description' });
    await user.clear(desc);
    await user.type(desc, 'new text');
    await user.type(within(dlg).getByRole('textbox', { name: 'Issue 1 estimate' }), '5');
    await user.type(within(dlg).getByRole('textbox', { name: 'Issue 1 due in days' }), '7');
    await user.type(within(dlg).getByRole('textbox', { name: 'Content' }), 'body');
    await user.type(within(dlg).getByRole('textbox', { name: 'Emoji' }), '🚀');
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const body = callsTo(api, 'PATCH', `/project-templates/${T1}`)[0]!.body as {
      issues: Record<string, unknown>[];
    };
    expect(body).toMatchObject({ content: expect.stringContaining('body'), emoji: '🚀' });
    expect(body.issues[0]).toMatchObject({
      description: 'new text',
      estimate: 5,
      dueOffsetDays: 7,
      stateId: STATE,
    });
  });

  it('refuses a bad estimate before any request', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Edit Launch' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByRole('textbox', { name: 'Issue 1 estimate' }), 'x');
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    expect(await within(dlg).findByText(/whole number of points/)).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', `/project-templates/${T1}`)).toHaveLength(0);
  });

  it('refuses an estimate above 1000 before any request', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Edit Launch' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByRole('textbox', { name: 'Issue 1 estimate' }), '1001');
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    expect(await within(dlg).findByText(/whole number of points/)).toBeInTheDocument();
    expect(callsTo(api, 'PATCH', `/project-templates/${T1}`)).toHaveLength(0);
  });

  it('refuses a blank name, a blank issue title and a team that an issue uses, before any request', async () => {
    const { api } = setup({ rows: [] });
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(NAME_RULE)).toBeInTheDocument();
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'X');
    await user.click(within(dlg).getByRole('checkbox', { name: /ORB Orbit/ }));
    await user.click(within(dlg).getByRole('button', { name: 'Add an issue' }));
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(TITLE_RULE)).toBeInTheDocument();
    expect(callsTo(api, 'POST', '/project-templates')).toHaveLength(0);
  });

  it('shows fixed sentences for a 409 and a 400, never the server text', async () => {
    setup({
      rows: [],
      routes: {
        'POST /api/v1/orgs/:org/project-templates': (r) =>
          (r.body as { name: string }).name === 'Dup'
            ? { status: 409, json: { error: MARKER, code: 'conflict' } }
            : { status: 400, json: { error: MARKER, code: 'validation_failed' } },
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Dup');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(NAME_TAKEN)).toBeInTheDocument();
    await user.clear(within(dlg).getByRole('textbox', { name: 'Name' }));
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Other');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(VALUE_TEXT)).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(MARKER);
  });

  it('duplicates into a copy in the same scope, and deletes after a confirm', async () => {
    const { api, rows } = setup({ rows: [tpl({ teamKey: 'ORB', teamId: 'team1' })] });
    const user = userEvent.setup();
    renderApp('/orbit/settings/project-templates');
    await user.click(await screen.findByRole('button', { name: 'Duplicate Launch' }));
    let dlg = await screen.findByRole('dialog');
    expect(within(dlg).getByRole('textbox', { name: 'Name of the copy' })).toHaveValue('Launch (copy)');
    await user.click(within(dlg).getByRole('button', { name: 'Duplicate template' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    const body = callsTo(api, 'POST', '/project-templates')[0]!.body as Record<string, unknown>;
    expect(body).toMatchObject({
      team: 'ORB',
      name: 'Launch (copy)',
      description: 'Ship it',
      teamIds: ['team1'],
    });
    expect(rows).toHaveLength(2);
    await user.click(await screen.findByRole('button', { name: 'Delete Launch (copy)' }));
    dlg = await screen.findByRole('dialog');
    await user.click(within(dlg).getByRole('button', { name: 'Delete template' }));
    await waitFor(() => expect(rows).toHaveLength(1));
  });
});
