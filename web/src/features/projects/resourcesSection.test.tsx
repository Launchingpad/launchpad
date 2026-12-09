import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import type { Project } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { projectOf, type MockRequest } from '../../test/mockApi';
import { renderApp } from '../../test/render';

const ID = '01a00000-0000-7000-8000-000000000001';

const project = (over: Partial<Project> = {}): Project =>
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
    ...over,
  });

const res = (id: string, label: string, url: string, sortOrder: number) => ({
  id,
  projectId: ID,
  label,
  url,
  sortOrder,
  createdAt: '2026-10-30T10:00:00Z',
  updatedAt: '2026-10-30T10:00:00Z',
});

function server(routes = {}, p: Project = project()) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: p }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/projects/:project/dependencies': () => ({ json: { blocks: [], blockedBy: [] } }),
      'GET /api/v1/orgs/:org/projects/:project/graph': () => ({
        json: {
          projectId: 'p',
          startDate: null,
          targetDate: null,
          points: [],
          weeks: [],
          breakdown: { assignees: [], labels: [] },
          prediction: {
            status: 'inactive',
            velocity: 0,
            remainingPoints: 0,
            optimistic: null,
            expected: null,
            pessimistic: null,
          },
        },
      }),
      'GET /api/v1/orgs/:org/projects/:project/updates': () => ({ json: page([]) }),
      ...routes,
    },
  });
}

// LAUN-276: the Resources section of the project page.
describe('Project resources', () => {
  it('lists links as plain anchors that open safely', async () => {
    server({
      'GET /api/v1/orgs/:org/projects/:project/resources': () => ({
        json: page([
          res('a', 'Design', 'https://example.com/d', 0),
          res('b', 'Spec', 'http://example.com/s', 1),
        ]),
      }),
    });
    renderApp(`/orbit/projects/${ID}`);
    const sec = await screen.findByRole('region', { name: 'Resources' });
    const a = await within(sec).findByRole('link', { name: 'Design' });
    expect(a).toHaveAttribute('href', 'https://example.com/d');
    expect(a).toHaveAttribute('rel', 'noopener noreferrer');
    expect(a).toHaveAttribute('target', '_blank');
    expect(within(sec).getByRole('link', { name: 'Spec' })).toBeInTheDocument();
  });

  it('shows an empty state', async () => {
    server({ 'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page([]) }) });
    renderApp(`/orbit/projects/${ID}`);
    expect(await screen.findByText('No links yet.')).toBeInTheDocument();
  });

  it('adds a link with the trimmed label and URL', async () => {
    let list = [] as ReturnType<typeof res>[];
    const api = server({
      'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page(list) }),
      'POST /api/v1/orgs/:org/projects/:project/resources': (r: MockRequest) => {
        const b = r.body as { label: string; url: string };
        list = [res('n', b.label, b.url, 0)];
        return { status: 201, json: list[0] };
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    const form = await screen.findByRole('form', { name: 'Add a link' });
    await userEvent.type(within(form).getByLabelText('Label'), ' Board ');
    await userEvent.type(within(form).getByLabelText('URL'), 'https://example.com/board');
    await userEvent.click(within(form).getByRole('button', { name: 'Add link' }));
    expect(await screen.findByRole('link', { name: 'Board' })).toBeInTheDocument();
    const posts = callsTo(api, 'POST', '/resources');
    expect(posts).toHaveLength(1);
    expect(posts[0]!.body).toEqual({ label: 'Board', url: 'https://example.com/board' });
  });

  it('shows the server message when an add fails', async () => {
    server({
      'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page([]) }),
      'POST /api/v1/orgs/:org/projects/:project/resources': () => ({
        status: 409,
        json: { error: 'a project holds at most 20 resources', code: 'conflict' },
      }),
    });
    renderApp(`/orbit/projects/${ID}`);
    const form = await screen.findByRole('form', { name: 'Add a link' });
    await userEvent.type(within(form).getByLabelText('Label'), 'X');
    await userEvent.type(within(form).getByLabelText('URL'), 'https://example.com/x');
    await userEvent.click(within(form).getByRole('button', { name: 'Add link' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('at most 20');
  });

  it('edits, reorders and removes', async () => {
    let list = [res('a', 'Design', 'https://example.com/d', 0), res('b', 'Spec', 'https://example.org/s', 1)];
    const api = server({
      'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page(list) }),
      'PATCH /api/v1/orgs/:org/projects/:project/resources/:resource': (r: MockRequest) => {
        list = list.map((x) => (x.id === 'a' ? { ...x, ...(r.body as object) } : x));
        return { json: list.find((x) => x.id === 'a') };
      },
      'PUT /api/v1/orgs/:org/projects/:project/resources/order': (r: MockRequest) => {
        const ids = (r.body as { ids: string[] }).ids;
        list = ids.map((id, n) => ({ ...list.find((x) => x.id === id)!, sortOrder: n }));
        return { json: page(list) };
      },
      'DELETE /api/v1/orgs/:org/projects/:project/resources/:resource': () => {
        list = list.filter((x) => x.id !== 'b');
        return { status: 204 };
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    await screen.findByRole('link', { name: 'Design' });
    expect(screen.getByRole('button', { name: /^Move Design .* up$/ })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    expect(screen.getByRole('button', { name: /^Move Spec .* down$/ })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    // the names are unique: the label, the host and the position
    expect(
      screen.getByRole('button', { name: 'Move Design (example.com, 1 of 2) down' }),
    ).toBeInTheDocument();

    const down = screen.getByRole('button', { name: 'Move Design (example.com, 1 of 2) down' });
    await userEvent.click(down);
    await vi.waitFor(() => expect(callsTo(api, 'PUT', '/resources/order')).toHaveLength(1));
    expect(callsTo(api, 'PUT', '/resources/order')[0]!.body).toEqual({ ids: ['b', 'a'] });
    expect(await screen.findByText('Moved Design to position 2 of 2')).toBeInTheDocument();
    // focus stays on the moved row (not body)
    await vi.waitFor(() => expect(screen.getByRole('link', { name: 'Design' })).toHaveFocus());

    await userEvent.click(screen.getByRole('button', { name: 'Edit Design (example.com, 2 of 2)' }));
    expect(screen.getByLabelText('Label')).toHaveFocus();
    const form = screen.getByRole('form', { name: 'Edit link' });
    await userEvent.clear(within(form).getByLabelText('Label'));
    await userEvent.type(within(form).getByLabelText('Label'), 'Mockups');
    await userEvent.click(within(form).getByRole('button', { name: 'Save link' }));
    await vi.waitFor(() => expect(callsTo(api, 'PATCH', '/resources/a')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/resources/a')[0]!.body).toEqual({
      label: 'Mockups',
      url: 'https://example.com/d',
    });

    // after a remove, focus moves to the neighbour row
    await userEvent.click(await screen.findByRole('button', { name: 'Remove Spec (example.org, 1 of 2)' }));
    await vi.waitFor(() => expect(callsTo(api, 'DELETE', '/resources/b')).toHaveLength(1));
    await vi.waitFor(() => expect(screen.getByRole('link', { name: 'Mockups' })).toHaveFocus());
  });

  it('computes a second move from the order the first one made (the PUT answer is cached)', async () => {
    let list = [
      res('a', 'A', 'https://example.com/a', 0),
      res('b', 'B', 'https://example.com/b', 1),
      res('c', 'C', 'https://example.com/c', 2),
    ];
    const api = server({
      'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page(list) }),
      'PUT /api/v1/orgs/:org/projects/:project/resources/order': (r: MockRequest) => {
        const ids = (r.body as { ids: string[] }).ids;
        list = ids.map((id, n) => ({ ...list.find((x) => x.id === id)!, sortOrder: n }));
        return { json: page(list) };
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    await screen.findByRole('link', { name: 'A' });
    await userEvent.click(screen.getByRole('button', { name: 'Move A (example.com, 1 of 3) down' }));
    await screen.findByText('Moved A to position 2 of 3');
    expect(callsTo(api, 'PUT', '/resources/order')[0]!.body).toEqual({ ids: ['b', 'a', 'c'] });
    await userEvent.click(await screen.findByRole('button', { name: /^Move C .* up$/ }));
    await vi.waitFor(() =>
      expect(callsTo(api, 'PUT', '/resources/order').at(-1)!.body).toEqual({ ids: ['b', 'c', 'a'] }),
    );
  });

  it('shows an error outside the form when the project is full, and clears it on the next action', async () => {
    const list = Array.from({ length: 20 }, (_, n) => res(`r${n}`, `L${n}`, `https://example.com/${n}`, n));
    let fail = true;
    server({
      'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page(list) }),
      'PUT /api/v1/orgs/:org/projects/:project/resources/order': () => {
        if (fail)
          return {
            status: 400,
            json: {
              error: 'ids must list every resource of the project exactly once',
              code: 'validation_failed',
            },
          };
        return { json: page(list) };
      },
    });
    renderApp(`/orbit/projects/${ID}`);
    await screen.findByRole('link', { name: 'L0' });
    expect(screen.queryByRole('form', { name: 'Add a link' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: /^Move L0 .* down$/ }));
    expect(await screen.findByRole('alert')).toHaveTextContent('exactly once');
    fail = false;
    await userEvent.click(screen.getByRole('button', { name: /^Move L0 .* down$/ }));
    await vi.waitFor(() => expect(screen.queryByRole('alert')).toBeNull());
  });

  it('has no controls on an archived project', async () => {
    server(
      {
        'GET /api/v1/orgs/:org/projects/:project/resources': () => ({
          json: page([res('a', 'Design', 'https://example.com/d', 0)]),
        }),
      },
      project({ archivedAt: '2026-10-31T00:00:00Z' }),
    );
    renderApp(`/orbit/projects/${ID}`);
    await screen.findByRole('link', { name: 'Design' });
    expect(screen.queryByRole('form', { name: 'Add a link' })).toBeNull();
    expect(screen.queryByRole('button', { name: 'Edit Design' })).toBeNull();
  });
});
