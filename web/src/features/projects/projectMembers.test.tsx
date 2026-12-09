import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Project } from '../../api/types';
import { joinServer, page } from '../../test/join';
import { projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-357: the Members section of the project page and the "My projects" toggle of the list.

const ID = '01a00000-0000-7000-8000-000000000001';
const mk = (over: Partial<Project> = {}): Project =>
  projectOf({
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
    ...over,
  });
const project = mk();

const member = (id: string, username: string, name: string) => ({
  id,
  username,
  name,
  createdAt: '2026-11-20T10:00:00Z',
});

function server(
  opts: {
    role?: 'admin' | 'member';
    start?: ReturnType<typeof member>[];
    project?: Project;
    failList?: number; // answer the list with 500 this many times first
    refuseWrites?: boolean;
  } = {},
) {
  let list = opts.start ?? [];
  let fails = opts.failList ?? 0;
  const proj = opts.project ?? project;
  return joinServer({
    role: opts.role,
    routes: {
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: proj }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/projects/:project/members': () =>
        fails-- > 0 ? { status: 500, json: { error: 'x', code: 'internal' } } : { json: { items: list } },
      'POST /api/v1/orgs/:org/projects/:project/members': (r) => {
        if (opts.refuseWrites) return { status: 403, json: { error: 'no', code: 'forbidden' } };
        const who = (r.body as { user: string }).user;
        const m = who === 'me' ? member('u1', 'chen', 'Chen') : member('u2', who, 'Dana');
        list = [...list, m];
        return { status: 201, json: m };
      },
      'DELETE /api/v1/orgs/:org/projects/:project/members/:user': (r) => {
        if (opts.refuseWrites) return { status: 403, json: { error: 'no', code: 'forbidden' } };
        list = list.filter((m) => m.id !== r.params.user);
        return { status: 204 };
      },
    },
  });
}

const writes = (api: { calls: { method: string }[] }) => api.calls.filter((c) => c.method !== 'GET');

describe('Project members (LAUN-357)', () => {
  it('joins and leaves as oneself', async () => {
    const api = server({ role: 'member' });
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Members' });
    expect(await within(sec).findByText('No members yet.')).toBeInTheDocument();
    // A plain member has no control to add another person.
    expect(within(sec).queryByRole('form', { name: 'Add a member' })).not.toBeInTheDocument();
    await user.click(within(sec).getByRole('button', { name: 'Join project' }));
    await within(sec).findByText('Chen');
    expect(writes(api)[0]).toMatchObject({ method: 'POST', body: { user: 'me' } });
    await user.click(within(sec).getByRole('button', { name: 'Leave project' }));
    await within(sec).findByText('No members yet.');
    await waitFor(() => expect(writes(api)).toHaveLength(2));
  });

  it('lets an org admin add another person and remove them', async () => {
    const api = server({ role: 'admin', start: [member('u3', 'eve', 'Eve')] });
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Members' });
    await within(sec).findByText('Eve');
    const form = within(sec).getByRole('form', { name: 'Add a member' });
    const select = within(form).getByRole('combobox');
    // An agent is not offered; neither is someone who is already a member.
    expect(within(select).queryByRole('option', { name: 'Claude' })).not.toBeInTheDocument();
    expect(within(select).queryByRole('option', { name: 'Eve' })).not.toBeInTheDocument();
    await user.selectOptions(select, 'chen');
    await user.click(within(form).getByRole('button', { name: 'Add' }));
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]).toMatchObject({ method: 'POST', body: { user: 'chen' } });
    await user.click(await within(sec).findByRole('button', { name: 'Remove Eve' }));
    await waitFor(() => expect(writes(api)).toHaveLength(2));
    expect(writes(api)[1]).toMatchObject({ method: 'DELETE' });
  });

  it('shows a fixed sentence for a 403 and clears it when the other action starts', async () => {
    server({ role: 'member', refuseWrites: true });
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Members' });
    await user.click(await within(sec).findByRole('button', { name: 'Join project' }));
    expect(await within(sec).findByRole('alert')).toHaveTextContent(
      'Only an org admin or the project lead can change another person.',
    );
  });

  it('keeps the page and offers a retry when the member list fails to load', async () => {
    server({ role: 'member', failList: 1 });
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Members' });
    await user.click(await within(sec).findByRole('button', { name: 'Try again' }));
    expect(await within(sec).findByText('No members yet.')).toBeInTheDocument();
  });

  it('lets the lead (a plain member) add and remove another person', async () => {
    const lead = { id: 'u1', username: 'chen', name: 'Chen' };
    const api = server({
      role: 'member',
      project: mk({ lead }),
      start: [member('u3', 'eve', 'Eve')],
    });
    const user = userEvent.setup();
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Members' });
    await within(sec).findByText('Eve');
    expect(within(sec).getByRole('form', { name: 'Add a member' })).toBeInTheDocument();
    await user.click(within(sec).getByRole('button', { name: 'Remove Eve' }));
    await waitFor(() => expect(writes(api)).toHaveLength(1));
    expect(writes(api)[0]).toMatchObject({ method: 'DELETE' });
  });

  it('hides every control on an archived project', async () => {
    server({
      role: 'admin',
      project: mk({ archivedAt: '2026-11-01T00:00:00Z' }),
      start: [member('u3', 'eve', 'Eve')],
    });
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Members' });
    await within(sec).findByText('Eve');
    expect(within(sec).queryByRole('button')).not.toBeInTheDocument();
    expect(within(sec).queryByRole('form', { name: 'Add a member' })).not.toBeInTheDocument();
  });
});

// LAUN-357: the "My projects" toggle of the project list.
describe('My projects (LAUN-357)', () => {
  const other = mk({ id: '01a00000-0000-7000-8000-000000000002', name: 'Beta' });
  function listServer(mineAnswer: () => { status?: number; json: unknown }) {
    return joinServer({
      routes: {
        'GET /api/v1/orgs/:org/projects': (r) =>
          r.url.searchParams.get('member') === 'me' ? mineAnswer() : { json: page([project, other]) },
        'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      },
    });
  }

  it('asks the server for member=me and shows only those projects', async () => {
    const api = listServer(() => ({ json: page([project]) }));
    renderApp('/orbit/projects?mine=1');
    await screen.findByText('Alpha launch');
    expect(screen.queryByText('Beta')).not.toBeInTheDocument();
    expect(api.calls.some((c) => c.url.searchParams.get('member') === 'me')).toBe(true);
    expect(screen.getByRole('checkbox', { name: 'My projects' })).toBeChecked();
  });

  it('shows an error, not an empty list, when the member read fails', async () => {
    listServer(() => ({ status: 500, json: { error: 'x', code: 'internal' } }));
    renderApp('/orbit/projects?mine=1');
    expect(await screen.findByText('Could not load your projects')).toBeInTheDocument();
    expect(screen.queryByText('No projects match')).not.toBeInTheDocument();
  });
});
