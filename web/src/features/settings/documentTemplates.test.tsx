import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { DocumentTemplate } from '../../api/types';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { NAME_RULE, NAME_TAKEN } from './documentTemplateText';

// LAUN-383 (decisions-T144): Settings, Document templates.

const tpl = (id: string, name: string, over: Partial<DocumentTemplate> = {}): DocumentTemplate => ({
  id,
  teamId: null,
  teamKey: null,
  name,
  title: '',
  content: '',
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  ...over,
});

function setup(opts: { role?: 'admin' | 'member'; routes?: Record<string, Handler> } = {}) {
  const rows = [
    tpl('t1', 'Notes', { content: 'Meeting notes' }),
    tpl('t2', 'Runbook', { teamId: 'team1', teamKey: 'ORB' }),
  ];
  const base = baseRoutes();
  const api = mockApi({
    ...base,
    'GET /api/v1/auth/session': (r) => {
      const s = base['GET /api/v1/auth/session']!(r) as { json: { orgs: { role: string }[] } };
      s.json.orgs[0]!.role = opts.role ?? 'admin';
      return s;
    },
    'GET /api/v1/orgs/:org/document-templates': () => ({ json: { items: rows } }),
    'POST /api/v1/orgs/:org/document-templates': (r) => {
      const b = r.body as { name: string; team?: string };
      const t = tpl(`t${rows.length + 1}`, b.name, b.team ? { teamKey: b.team, teamId: 'team1' } : {});
      rows.push(t);
      return { status: 201, json: t };
    },
    'DELETE /api/v1/orgs/:org/document-templates/:template': (r) => {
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
  api.calls.filter((c) => c.method === method && /\/document-templates(\/|$)/.test(c.url.pathname));

describe('Settings, Document templates (LAUN-383)', () => {
  it('a member gets the admin notice and no list request', async () => {
    const { api } = setup({ role: 'member' });
    renderApp('/orbit/settings/document-templates');
    expect(await screen.findByRole('heading', { name: 'You need admin access.' })).toBeInTheDocument();
    expect(sent(api, 'GET')).toHaveLength(0);
  });

  it('lists the org templates and each team', async () => {
    setup();
    renderApp('/orbit/settings/document-templates');
    await screen.findByRole('heading', { name: 'Document templates', level: 1 });
    const org = await screen.findByRole('list', { name: 'Whole org' });
    expect(within(org).getByText('Notes')).toBeInTheDocument();
    expect(within(screen.getByRole('list', { name: 'Team ORB' })).getByText('Runbook')).toBeInTheDocument();
  });

  it('creates a team template: the body holds the scope and the text', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/document-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.selectOptions(within(dlg).getByLabelText('Scope'), 'ORB');
    await user.type(within(dlg).getByLabelText('Name'), 'Spec');
    await user.type(within(dlg).getByLabelText('Content (markdown)'), 'Goal');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    await waitFor(() => expect(sent(api, 'POST')).toHaveLength(1));
    expect(sent(api, 'POST')[0]!.body).toEqual({ team: 'ORB', name: 'Spec', title: '', content: 'Goal' });
  });

  it('checks the name on the page and shows a fixed sentence for a name clash', async () => {
    setup({
      routes: {
        'POST /api/v1/orgs/:org/document-templates': () => ({
          status: 409,
          json: { error: 'secret server text', code: 'conflict' },
        }),
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/settings/document-templates');
    await user.click(await screen.findByRole('button', { name: 'Create a template' }));
    const dlg = await screen.findByRole('dialog');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(NAME_RULE)).toBeInTheDocument();
    await user.type(within(dlg).getByLabelText('Name'), 'Notes');
    await user.click(within(dlg).getByRole('button', { name: 'Create template' }));
    expect(await within(dlg).findByText(NAME_TAKEN)).toBeInTheDocument();
    expect(screen.queryByText(/secret server text/)).not.toBeInTheDocument();
  });

  it('deletes after a confirm', async () => {
    const { api } = setup();
    const user = userEvent.setup();
    renderApp('/orbit/settings/document-templates');
    await user.click(await screen.findByRole('button', { name: 'Delete Notes' }));
    const dlg = await screen.findByRole('dialog');
    expect(sent(api, 'DELETE')).toHaveLength(0);
    await user.click(within(dlg).getByRole('button', { name: 'Delete template' }));
    await waitFor(() => expect(sent(api, 'DELETE')).toHaveLength(1));
  });
});
