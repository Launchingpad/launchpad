import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { ProjectFollow } from '../../api/types';
import { joinServer, page } from '../../test/join';
import { makeIssue, projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-277: the follow control on the project page.

const ID = '01a00000-0000-7000-8000-000000000001';
const project = projectOf({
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
  labels: [],
  version: 1,
  createdAt: '2026-10-01T00:00:00Z',
  updatedAt: '2026-10-01T00:00:00Z',
  startedAt: null,
  completedAt: null,
  canceledAt: null,
  archivedAt: null,
  avatarUrl: null,
  emoji: null,
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
});

function server(opts: { follow?: ProjectFollow | null; refuse?: boolean } = {}) {
  let follow = opts.follow ?? null;
  const api = joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: project }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: page([makeIssue(1, { projectId: ID })]) }),
      'GET /api/v1/orgs/:org/me/project-follows': () =>
        opts.refuse
          ? { status: 403, json: { error: 'no', code: 'forbidden' } }
          : { json: { items: follow ? [follow] : [] } },
      'PUT /api/v1/orgs/:org/me/projects/:project/follow': (r) => {
        follow = {
          projectId: ID,
          projectName: 'Alpha launch',
          newIssues: true,
          closedIssues: true,
          descriptionChanges: false,
          updates: true,
          createdAt: '2026-11-19T10:00:00Z',
          ...follow,
          ...(r.body as object),
        };
        return { json: follow };
      },
      'DELETE /api/v1/orgs/:org/me/projects/:project/follow': () => {
        follow = null;
        return { status: 204 };
      },
    },
  });
  return api;
}

const writes = (api: { calls: { method: string }[] }) => api.calls.filter((c) => c.method !== 'GET');

describe('Project follow control (LAUN-277)', () => {
  it('follows with the defaults, shows the four choices, saves one and unfollows', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    await user.click(await screen.findByRole('button', { name: 'Follow' }));
    const btn = await screen.findByRole('button', { name: 'Following' });
    expect(writes(api)).toHaveLength(1);
    await user.click(btn);
    const group = await screen.findByRole('group', { name: 'What you hear about this project' });
    expect(within(group).getByRole('checkbox', { name: /New issues/ })).toBeChecked();
    expect(within(group).getByRole('checkbox', { name: /Description changes/ })).not.toBeChecked();
    await user.click(within(group).getByRole('checkbox', { name: /Description changes/ }));
    await waitFor(() => expect(writes(api)).toHaveLength(2));
    expect(writes(api)[1]).toMatchObject({ body: { descriptionChanges: true } });
    await waitFor(() =>
      expect(
        within(screen.getByRole('group', { name: 'What you hear about this project' })).getByRole(
          'checkbox',
          { name: /Description changes/ },
        ),
      ).toBeChecked(),
    );
    await user.click(screen.getByRole('button', { name: 'Unfollow' }));
    const again = await screen.findByRole('button', { name: 'Follow' });
    expect(again).toBeInTheDocument();
    await waitFor(() => expect(again).toHaveFocus());
  });

  it('closes the panel with Escape and gives focus back to the trigger', async () => {
    server();
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    await user.click(await screen.findByRole('button', { name: 'Follow' }));
    const btn = await screen.findByRole('button', { name: 'Following' });
    await user.click(btn);
    const box = await screen.findByRole('checkbox', { name: /New issues/ });
    box.focus();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('group', { name: 'What you hear about this project' })).not.toBeInTheDocument();
    expect(btn).toHaveFocus();
  });

  it('has no control when the server refuses the list (an agent token)', async () => {
    server({ refuse: true });
    renderApp(`/orbit/projects/${ID}`);
    await screen.findByRole('heading', { name: 'Alpha launch' });
    await screen.findByRole('button', { name: 'Edit project' });
    expect(screen.queryByRole('button', { name: 'Follow' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Following' })).not.toBeInTheDocument();
  });
});
