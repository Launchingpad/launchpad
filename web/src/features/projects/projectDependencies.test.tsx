import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { ApiError } from '../../api/errors';
import type { Project } from '../../api/types';
import { dependencyErrorText } from './ProjectDependencies';
import { joinServer, page } from '../../test/join';
import { projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { emptyProjectFilters, filterProjects, parseView } from './projectsView';

// LAUN-274 (decisions-T76-project-dependencies.md): dependencies on the project page, the badges in the list,
// and the filter.

const A = '01a00000-0000-7000-8000-000000000001';
const B = '01a00000-0000-7000-8000-000000000002';
const C = '01a00000-0000-7000-8000-000000000003';

const proj = (id: string, name: string, dependencies: Project['dependencies']): Project =>
  projectOf({
    id,
    name,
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
    createdAt: '',
    updatedAt: '',
    startedAt: null,
    completedAt: null,
    canceledAt: null,
    archivedAt: null,
    avatarUrl: null,
    emoji: null,
    priority: null,
    priorityLabel: 'x',
    issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
    dependencies,
  }) as unknown as Project;

const none = { blocks: 0, blockedBy: 0, violated: 0 };
const list = [
  proj(A, 'Alpha', { blocks: 1, blockedBy: 0, violated: 1 }),
  proj(B, 'Beta', { blocks: 0, blockedBy: 1, violated: 1 }),
  proj(C, 'Gamma', none),
];

const edge = (type: 'blocks' | 'blockedBy', id: string, name: string, violated: boolean) => ({
  id: `dep-${id}`,
  type,
  violated,
  createdAt: '2026-01-01T00:00:00Z',
  createdBy: null,
  project: { id, name, state: 'started', emoji: null, startDate: '2026-03-01', targetDate: '2026-03-31' },
});

beforeEach(() => localStorage.clear());

describe('project dependency filter', () => {
  it('matches any chosen kind, from the counts the server sends', () => {
    const f = (dependencies: ('any' | 'blockedBy' | 'blocks' | 'violated')[]) =>
      filterProjects(list, { ...emptyProjectFilters, dependencies }, new Map()).map((p) => p.name);
    expect(f(['any'])).toEqual(['Alpha', 'Beta']);
    expect(f(['blocks'])).toEqual(['Alpha']);
    expect(f(['blockedBy'])).toEqual(['Beta']);
    expect(f(['violated'])).toEqual(['Alpha', 'Beta']);
    expect(f(['blocks', 'blockedBy'])).toEqual(['Alpha', 'Beta']);
    expect(f([])).toHaveLength(3);
  });
  it('remembers the filter and drops unknown values', () => {
    const v = parseView(JSON.stringify({ filters: { dependencies: ['violated', 'x', 3] } }));
    expect(v.filters.dependencies).toEqual(['violated']);
  });
});

describe('Projects list dependency marks', () => {
  it('says it in words: Blocked by, Blocking, Dependency violated', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/projects': () => ({ json: page(list) }),
        'GET /api/v1/orgs/:org/products': () => ({ json: page([]) }),
      },
    });
    renderApp('/orbit/projects');
    const table = await screen.findByRole('table', { name: 'Projects' });
    const alpha = within(within(table).getByRole('link', { name: /Alpha/ }).closest('th')!);
    expect(alpha.getByText('Blocking 1')).toBeInTheDocument();
    expect(alpha.getByText(/Dependency violated/)).toBeInTheDocument();
    const beta = within(within(table).getByRole('link', { name: /Beta/ }).closest('th')!);
    expect(beta.getByText('Blocked by 1')).toBeInTheDocument();
    const gamma = within(within(table).getByRole('link', { name: /Gamma/ }).closest('th')!);
    expect(gamma.queryByText(/Block/)).toBeNull();
  });
});

describe('Project page dependencies', () => {
  function server(opts: { addStatus?: number; addText?: string } = {}) {
    return joinServer({
      routes: {
        'GET /api/v1/orgs/:org/projects': () => ({ json: page(list) }),
        'GET /api/v1/orgs/:org/projects/:project': (r) => ({
          json: list.find((p) => r.url.pathname.endsWith(p.id)),
        }),
        'GET /api/v1/orgs/:org/products': () => ({ json: page([]) }),
        'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
        'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
        'GET /api/v1/orgs/:org/projects/:project/resources': () => ({ json: page([]) }),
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
        'GET /api/v1/orgs/:org/projects/:project/dependencies': () => ({
          json: { blocks: [edge('blocks', B, 'Beta', true)], blockedBy: [] },
        }),
        'POST /api/v1/orgs/:org/projects/:project/dependencies': () =>
          opts.addStatus
            ? {
                status: opts.addStatus,
                json: { error: opts.addText ?? 'secret server words', code: 'conflict' },
              }
            : { status: 201, json: edge('blockedBy', C, 'Gamma', false) },
        'DELETE /api/v1/orgs/:org/projects/:project/dependencies/:dep': () => ({ status: 204 }),
      },
    });
  }

  it('lists the edges with a violated mark and removes one', async () => {
    const api = server();
    renderApp(`/orbit/projects/${A}`);
    const blocking = await screen.findByRole('list', { name: 'Blocking' });
    expect(within(blocking).getByRole('link', { name: /Beta/ })).toBeInTheDocument();
    expect(within(blocking).getByText(/Dependency violated/)).toBeInTheDocument();
    await userEvent.click(within(blocking).getByRole('button', { name: 'Remove the dependency on Beta' }));
    await waitFor(() => expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(1));
    expect(api.calls.find((c) => c.method === 'DELETE')!.url.pathname).toContain(`/dependencies/dep-${B}`);
  });

  it('adds a dependency; a project already linked is not offered', async () => {
    const api = server();
    renderApp(`/orbit/projects/${A}`);
    await screen.findByRole('list', { name: 'Blocking' });
    const choose = screen.getByRole('combobox', { name: 'Project' });
    await waitFor(() => expect(within(choose).getByRole('option', { name: 'Gamma' })).toBeInTheDocument());
    expect(within(choose).queryByRole('option', { name: 'Beta' })).toBeNull();
    expect(within(choose).queryByRole('option', { name: 'Alpha' })).toBeNull();
    await userEvent.selectOptions(choose, 'Gamma');
    await userEvent.click(screen.getByRole('button', { name: 'Add dependency' }));
    await waitFor(() => expect(api.calls.filter((c) => c.method === 'POST')).toHaveLength(1));
    expect(api.calls.find((c) => c.method === 'POST')!.body).toEqual({ type: 'blockedBy', projectId: C });
  });

  it('shows a fixed sentence when the server refuses, never its text', async () => {
    server({ addStatus: 409 });
    renderApp(`/orbit/projects/${A}`);
    await screen.findByRole('list', { name: 'Blocking' });
    const choose = screen.getByRole('combobox', { name: 'Project' });
    await waitFor(() => expect(within(choose).getByRole('option', { name: 'Gamma' })).toBeInTheDocument());
    await userEvent.selectOptions(choose, 'Gamma');
    await userEvent.click(screen.getByRole('button', { name: 'Add dependency' }));
    const alert = await screen.findByRole('alert');
    expect(alert).toHaveTextContent('already depend on each other');
    expect(alert).not.toHaveTextContent('secret server words');
  });
});

describe('dependencyErrorText', () => {
  const err = (status: number, text: string) => new ApiError(status, 'x', text);
  it('picks a fixed sentence by the kind of refusal', () => {
    expect(dependencyErrorText(err(400, 'unknown projectId'), true)).toBe('That project is not available.');
    expect(dependencyErrorText(err(400, 'a project cannot depend on itself'), true)).toBe(
      'A project cannot depend on itself.',
    );
    expect(dependencyErrorText(err(400, 'a project holds at most 50 dependencies'), true)).toBe(
      'A project holds at most 50 dependencies.',
    );
    expect(dependencyErrorText(err(400, 'something else'), true)).toBe(
      'Could not add the dependency. Try again.',
    );
    expect(dependencyErrorText(err(409, 'that dependency would make a loop'), true)).toContain('loop');
    expect(dependencyErrorText(err(409, 'these projects already have a dependency'), true)).toContain(
      'already',
    );
  });
});
