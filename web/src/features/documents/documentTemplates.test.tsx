import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Document, DocumentTemplate } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { renderApp } from '../../test/render';

// LAUN-383 (decisions-T144): the Template picker of the New document dialog, and heading links on the page.

const tpl = (id: string, name: string, title: string, content: string, teamKey: string | null = null) =>
  ({
    id,
    teamId: teamKey ? 'team1' : null,
    teamKey,
    name,
    title,
    content,
    createdAt: '2026-11-01T00:00:00Z',
    updatedAt: '2026-11-01T00:00:00Z',
  }) satisfies DocumentTemplate;

const templates = [tpl('t1', 'Spec', 'Spec: ', '## Goal\n'), tpl('t2', 'Runbook', '', 'Steps', 'ORB')];

function server(items: DocumentTemplate[] = templates) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/documents': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/document-templates': () => ({ json: { items } }),
      'POST /api/v1/orgs/:org/documents': (r) => ({
        status: 201,
        json: {
          id: 'dnew',
          title: (r.body as { title: string }).title,
          content: '',
          contentTruncated: false,
          slug: 'x',
          projectId: null,
          teamId: null,
          issueId: null,
          cycleId: null,
          initiativeId: null,
          creator: null,
          version: 1,
          createdAt: '2026-11-01T00:00:00Z',
          updatedAt: '2026-11-01T00:00:00Z',
          archivedAt: null,
        } satisfies Document,
      }),
    },
  });
}

describe('New document dialog, Template picker (LAUN-383)', () => {
  it('fills the title and text, and sends the form without a templateId', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/documents');
    await user.click(await screen.findByRole('button', { name: /New document/ }));
    const dlg = await screen.findByRole('dialog');
    await user.selectOptions(await within(dlg).findByLabelText('Template'), 't1');
    expect(within(dlg).getByLabelText('Title')).toHaveValue('Spec: ');
    expect(within(dlg).getByLabelText(/Content/)).toHaveValue('## Goal\n');
    await user.type(within(dlg).getByLabelText('Title'), 'Auth');
    await user.click(within(dlg).getByRole('button', { name: 'Create document' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/documents')).toHaveLength(1));
    expect(callsTo(api, 'POST', '/documents')[0]!.body).toEqual({
      title: 'Spec: Auth',
      content: '## Goal\n',
    });
  });

  it('never overwrites what the person typed, and "No template" clears only the template text', async () => {
    server();
    const user = userEvent.setup();
    renderApp('/orbit/documents');
    await user.click(await screen.findByRole('button', { name: /New document/ }));
    const dlg = await screen.findByRole('dialog');
    const pick = await within(dlg).findByLabelText('Template');
    await user.type(within(dlg).getByLabelText('Title'), 'My own title');
    await user.selectOptions(pick, 't1');
    expect(within(dlg).getByLabelText('Title')).toHaveValue('My own title');
    expect(within(dlg).getByLabelText(/Content/)).toHaveValue('## Goal\n');
    await user.selectOptions(pick, 't2');
    expect(within(dlg).getByLabelText(/Content/)).toHaveValue('Steps');
    await user.selectOptions(pick, '');
    expect(within(dlg).getByLabelText(/Content/)).toHaveValue('');
    expect(within(dlg).getByLabelText('Title')).toHaveValue('My own title');
  });

  it('shows no picker when there is no template', async () => {
    server([]);
    const user = userEvent.setup();
    renderApp('/orbit/documents');
    await user.click(await screen.findByRole('button', { name: /New document/ }));
    const dlg = await screen.findByRole('dialog');
    await within(dlg).findByLabelText('Title');
    expect(within(dlg).queryByLabelText('Template')).not.toBeInTheDocument();
  });
});
