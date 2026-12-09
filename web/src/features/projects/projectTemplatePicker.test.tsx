import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { ProjectTemplate } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { statusRef } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-278 (decisions-T98 #20): the Template picker in the New project dialog.

const NEW = '01a00000-0000-7000-8000-0000000000aa';
const TPL = '01c00000-0000-7000-8000-000000000001';
const LABEL = '01c00000-0000-7000-8000-0000000000bb';
const created = {
  id: NEW,
  name: 'Apollo',
  priority: null,
  priorityLabel: 'No priority',
  description: '',
  content: '',
  contentTruncated: false,
  state: 'planned',
  status: statusRef('planned'),
  lead: null,
  startDate: null,
  targetDate: null,
  teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
  labels: [],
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
};
const template: ProjectTemplate = {
  id: TPL,
  teamId: null,
  teamKey: null,
  name: 'Launch',
  description: 'Ship it',
  content: '',
  emoji: null,
  statusId: null,
  leadId: 'u1',
  startOffsetDays: null,
  targetOffsetDays: null,
  teamIds: ['team1'],
  labelIds: [LABEL],
  milestones: [{ name: 'Alpha', description: '' }],
  issues: [{ teamId: 'team1', title: 'Design', description: '' }],
  createdAt: '',
  updatedAt: '',
};

function server(items: ProjectTemplate[] = [template]) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: created }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/project-templates': () => ({ json: { items } }),
      'GET /api/v1/orgs/:org/project-labels': () => ({
        json: page([
          { id: LABEL, name: 'Risk', color: '#ff0000', parentId: null, projectCount: 0, createdAt: '' },
        ]),
      }),
      'POST /api/v1/orgs/:org/projects': () => ({ status: 201, json: created }),
    },
  });
}

async function openNew() {
  renderApp('/orbit/projects');
  await userEvent.click(await screen.findByRole('button', { name: 'New project' }));
  return screen.findByRole('dialog');
}

beforeEach(() => localStorage.clear());

describe('New project dialog, Template picker', () => {
  it('has no picker when no template is readable', async () => {
    server([]);
    const dlg = await openNew();
    await screen.findByRole('textbox', { name: 'Name' });
    expect(within(dlg).queryByRole('button', { name: /^Template/ })).toBeNull();
  });

  it('fills the empty fields from the template and sends templateId with the label set', async () => {
    const api = server();
    const dlg = await openNew();
    await userEvent.click(await within(dlg).findByRole('button', { name: /^Template/ }));
    await userEvent.click(await within(dlg).findByRole('option', { name: /Launch/ }));
    if (within(dlg).queryByRole('listbox')) await userEvent.keyboard('{Escape}');
    expect(within(dlg).getByRole('textbox', { name: 'Description' })).toHaveValue('Ship it');
    expect(within(dlg).getByText(/1 milestone, 1 issue are made with the project/)).toBeInTheDocument();
    expect(within(dlg).getByRole('button', { name: /^Teams/ })).toHaveTextContent('ORB');
    expect(within(dlg).getByRole('button', { name: /^Labels/ })).toHaveTextContent('Risk');
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Name' }), 'Apollo');
    await userEvent.click(within(dlg).getByRole('button', { name: 'Create project' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/projects')).toHaveLength(1));
    expect(callsTo(api, 'POST', '/projects')[0]!.body).toMatchObject({
      name: 'Apollo',
      templateId: TPL,
      teams: ['ORB'],
      labelIds: [LABEL],
      lead: 'chen',
      description: 'Ship it',
    });
  });

  it('does not overwrite what the person typed', async () => {
    server();
    const dlg = await openNew();
    await userEvent.type(within(dlg).getByRole('textbox', { name: 'Description' }), 'mine');
    await userEvent.click(await within(dlg).findByRole('button', { name: /^Template/ }));
    await userEvent.click(await within(dlg).findByRole('option', { name: /Launch/ }));
    expect(within(dlg).getByRole('textbox', { name: 'Description' })).toHaveValue('mine');
  });
});
