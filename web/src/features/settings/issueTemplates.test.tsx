import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { IssueTemplate } from '../../api/types';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { NAME_RULE, NAME_TAKEN, VALUE_TEXT } from './issueTemplateText';

// LAUN-255 (decisions-T79): Settings, Issue templates.

const tpl = (id: string, name: string, over: Partial<IssueTemplate> = {}): IssueTemplate => ({
  id,
  teamId: null,
  teamKey: null,
  name,
  title: '',
  description: '',
  priority: null,
  estimate: null,
  assigneeId: null,
  projectId: null,
  stateId: null,
  labelIds: [],
  subTemplateIds: [],
  isDefault: false,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  ...over,
});

function setup(opts: { role?: 'admin' | 'member'; routes?: Record<string, Handler> } = {}) {
  const rows = [
    tpl('t1', 'Chore', { description: 'Do the chore' }),
    tpl('t2', 'Bug', { teamId: 'team1', teamKey: 'ORB', isDefault: true }),
  ];
  const base = baseRoutes();
  const api = mockApi({
    ...base,
    'GET /api/v1/auth/session': (r) => {
      const s = base['GET /api/v1/auth/session']!(r) as { json: { orgs: { role: string }[] } };
      s.json.orgs[0]!.role = opts.role ?? 'admin';
      return s;
    },
    'GET /api/v1/orgs/:org/issue-templates': () => ({ json: { items: rows } }),
    'GET /api/v1/orgs/:org/projects': () => ({ json: { items: [], nextCursor: null } }),
    'POST /api/v1/orgs/:org/issue-templates': (r) => {
      const b = r.body as { name: string; team?: string };
      const t = tpl(`t${rows.length + 1}`, b.name, b.team ? { teamKey: b.team, teamId: 'team1' } : {});
      rows.push(t);
      return { status: 201, json: t };
    },
    'DELETE /api/v1/orgs/:org/issue-templates/:template': (r) => {
      rows.splice(
        rows.findIndex((x) => x.id === r.params.template),
        1,
      );
      return { status: 204 };
    },
    ...opts.routes,
  });
  return { api, rows };
}
const sent = (api: ReturnType<typeof mockApi>, method: string) =>
  api.calls.filter((c) => c.method === method && /\/issue-templates(\/|$)/.test(c.url.pathname));

describe('Settings, Issue templates (LAUN-255)', () => {
  it('a member gets the admin notice and no list request', async () => {
    const { api } = setup({ role: 'member' });
    renderApp('/orbit/settings/issue-templates');
    expect(await screen.findByRole('heading', { name: 'You need admin access.' })).toBeInTheDocument();
    expect(sent(api, 'GET')).toHaveLength(0);
  });

  it('lists the org templates and each team, and marks the default', async () => {
    setup();
    renderApp('/orbit/settings/issue-templates');
    await screen.findByRole('heading', { name: 'Issue templates', level: 1 });
    const org = await screen.findByRole('list', { name: 'Whole org' });
    expect(within(org).getByText('Chore')).toBeInTheDocument();
    const orb = screen.getByRole('list', { name: 'Team ORB' });
    expect(within(orb).getByText('Bug')).toBeInTheDocument();
    expect(within(orb).getByText('Default')).toBeInTheDocument();
  });

  it('creates a team template: the body holds the scope and what was set', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/issue-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.selectOptions(within(dlg).getByRole('combobox', { name: 'Scope' }), 'ORB');
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), '  Feature ');
    await user.selectOptions(within(dlg).getByRole('combobox', { name: 'Priority' }), '2');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    await waitFor(() => expect(sent(api, 'POST')).toHaveLength(1));
    expect(sent(api, 'POST')[0]!.body).toEqual({
      team: 'ORB',
      name: 'Feature',
      title: '',
      description: '',
      priority: 2,
      labelIds: [],
      isDefault: false,
    });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
  });

  it('says what is wrong with a blank name and a taken name, in fixed sentences', async () => {
    setup({
      routes: {
        'POST /api/v1/orgs/:org/issue-templates': () => ({
          status: 409,
          json: { error: 'server words', code: 'conflict' },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/issue-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(within(dlg).getByText(NAME_RULE)).toBeInTheDocument();
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Bug');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(NAME_TAKEN)).toBeInTheDocument();
    expect(screen.queryByText('server words')).not.toBeInTheDocument();
  });

  it('deletes after a confirm', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/issue-templates');
    await user.click(await screen.findByRole('button', { name: 'Delete Chore' }));
    const dlg = await screen.findByRole('dialog', { name: 'Delete Chore?' });
    expect(sent(api, 'DELETE')).toHaveLength(0);
    await user.click(within(dlg).getByRole('button', { name: 'Delete template' }));
    await waitFor(() => expect(sent(api, 'DELETE')).toHaveLength(1));
    expect(sent(api, 'DELETE')[0]!.url.pathname).toBe('/api/v1/orgs/orbit/issue-templates/t1');
  });

  it('edits a template with stale references: they show as removable and no server text reaches the screen', async () => {
    const stale = tpl('t9', 'Old', {
      teamId: 'team1',
      teamKey: 'ORB',
      assigneeId: 'gone-user',
      projectId: 'gone-project',
      stateId: 'gone-state',
      labelIds: ['gone-label'],
    });
    const { api } = setup({
      routes: {
        'GET /api/v1/orgs/:org/issue-templates': () => ({ json: { items: [stale] } }),
        'PATCH /api/v1/orgs/:org/issue-templates/:template': () => ({
          status: 400,
          json: { error: 'unknown label x', code: 'validation_failed' },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/issue-templates');
    await user.click(await screen.findByRole('button', { name: 'Edit Old' }));
    const dlg = await screen.findByRole('dialog');
    await within(dlg).findByRole('option', { name: 'Unavailable member (remove)' });
    expect(within(dlg).getByRole('option', { name: 'Unavailable project (remove)' })).toBeInTheDocument();
    expect(within(dlg).getByRole('option', { name: 'Unavailable status (remove)' })).toBeInTheDocument();
    await user.click(within(dlg).getByRole('checkbox', { name: /Unavailable label/ }));
    await user.selectOptions(within(dlg).getByRole('combobox', { name: 'Assignee' }), '');
    await user.click(within(dlg).getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(sent(api, 'PATCH')).toHaveLength(1));
    expect(sent(api, 'PATCH')[0]!.body).toMatchObject({ assigneeId: null, labelIds: [] });
    expect(await within(dlg).findByText(VALUE_TEXT)).toBeInTheDocument();
    expect(screen.queryByText('unknown label x')).not.toBeInTheDocument();
  });
});

describe('sub-issue templates (LAUN-360)', () => {
  const list = [
    tpl('s1', 'Design', { title: 'Design it' }),
    tpl('s2', 'No title'),
    tpl('s3', 'Parent', { title: 'p', subTemplateIds: ['s1'] }),
    tpl('s4', 'Other team sub', { teamId: 'team2', teamKey: 'WEB', title: 'w' }),
  ];

  it('an org template offers org templates with a title and no subs of their own, and sends the ticked ones in order', async () => {
    const { api } = setup({
      routes: { 'GET /api/v1/orgs/:org/issue-templates': () => ({ json: { items: list } }) },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/issue-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    const group = await within(dlg).findByRole('group', { name: 'Sub-issue templates' });
    expect(within(group).getByRole('checkbox', { name: /Design/ })).toBeInTheDocument();
    expect(within(group).queryByRole('checkbox', { name: /No title/ })).not.toBeInTheDocument();
    expect(within(group).queryByRole('checkbox', { name: /Parent/ })).not.toBeInTheDocument();
    expect(within(group).queryByRole('checkbox', { name: /Other team sub/ })).not.toBeInTheDocument();
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Feature');
    await user.click(within(group).getByRole('checkbox', { name: /Design/ }));
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    await waitFor(() => expect(sent(api, 'POST')).toHaveLength(1));
    expect(sent(api, 'POST')[0]!.body).toMatchObject({ name: 'Feature', subTemplateIds: ['s1'] });
  });

  it('shows a fixed sentence when the server refuses the list', async () => {
    setup({
      routes: {
        'GET /api/v1/orgs/:org/issue-templates': () => ({ json: { items: list } }),
        'POST /api/v1/orgs/:org/issue-templates': () => ({
          status: 400,
          json: { error: 'sub-issue template "x" has no title', code: 'validation_failed' },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/issue-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Feature');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByRole('alert')).toHaveTextContent(/sub-issue template must have a title/);
  });
});
