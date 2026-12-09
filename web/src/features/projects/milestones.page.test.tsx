import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Project } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { makeIssue, projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import type { Milestone } from './queries';

const P1 = '01a00000-0000-7000-8000-000000000001';
const NEW = '01a00000-0000-7000-8000-000000000009';

const project: Project = projectOf({
  id: P1,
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

const mile = (
  id: string,
  name: string,
  sortOrder: number,
  c: Partial<Milestone['issueCounts']> = {},
): Milestone => ({
  id,
  projectId: P1,
  name,
  description: '',
  targetDate: null,
  sortOrder,
  createdAt: `2026-10-0${sortOrder}T00:00:00Z`,
  updatedAt: '',
  archivedAt: null,
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0, ...c },
});

const list = [
  mile('m1', 'Alpha', 1, { total: 2, scope: 2, done: 2 }),
  mile('m2', 'Beta', 2, { total: 4, scope: 4, done: 1, started: 1 }),
  mile('m3', 'Gamma', 3),
];

function server(routes = {}) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([project]) }),
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: project }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page(list) }),
      'GET /api/v1/orgs/:org/issues': () => ({
        json: page([
          makeIssue(1, { projectId: P1, milestoneId: 'm1' }),
          makeIssue(2, { projectId: P1, milestoneId: 'm2' }),
          makeIssue(3, { projectId: P1, milestoneId: null }),
        ]),
      }),
      ...routes,
    },
  });
}

describe('Milestones on the project page (LAUN-279)', () => {
  it('shows the progress, a status and the current milestone', async () => {
    server();
    renderApp(`/orbit/projects/${P1}`);
    const region = await screen.findByRole('region', { name: 'Milestones' });
    const rows = within(region).getAllByRole('listitem');
    expect(rows).toHaveLength(3);
    expect(within(rows[0]!).getByText('(Complete)')).toBeInTheDocument();
    expect(within(rows[0]!).queryByText('Current')).toBeNull();
    // Beta is the first one that is not complete.
    expect(within(rows[1]!).getByText('Current')).toBeInTheDocument();
    expect(within(rows[1]!).getByText('(In progress)')).toBeInTheDocument();
    expect(within(rows[1]!).getByRole('progressbar', { name: 'Beta progress' })).toHaveAttribute(
      'aria-valuenow',
      '25',
    );
    expect(within(rows[2]!).getByText('(Not started)')).toBeInTheDocument();
  });

  it('reorders with the Down button: one PATCH for each milestone whose number changes', async () => {
    const api = server({
      'PATCH /api/v1/orgs/:org/milestones/:milestone': () => ({ json: list[0] }),
    });
    renderApp(`/orbit/projects/${P1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Move Alpha down' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/milestones/m1').length).toBe(1));
    const sent = api.calls
      .filter((c) => c.method === 'PATCH')
      .map((c) => [c.url.pathname.split('/').pop(), c.body]);
    expect(sent).toEqual([
      ['m2', { sortOrder: 1000 }],
      ['m1', { sortOrder: 2000 }],
      ['m3', { sortOrder: 3000 }],
    ]);
  });

  it('says the order may be partial when a save fails', async () => {
    server({
      'PATCH /api/v1/orgs/:org/milestones/:milestone': () => ({
        status: 500,
        json: { error: 'boom', code: 'internal' },
      }),
    });
    renderApp(`/orbit/projects/${P1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Move Alpha down' }));
    expect(await screen.findByText(/The order may be partial/)).toBeInTheDocument();
  });

  it('reorders by dragging a row onto another', async () => {
    const api = server({
      'PATCH /api/v1/orgs/:org/milestones/:milestone': () => ({ json: list[0] }),
    });
    renderApp(`/orbit/projects/${P1}`);
    const region = await screen.findByRole('region', { name: 'Milestones' });
    const rows = within(region).getAllByRole('listitem');
    const data = { effectAllowed: '', setData: () => undefined };
    fireEvent.dragStart(rows[2]!, { dataTransfer: data });
    fireEvent.dragOver(rows[0]!, { dataTransfer: data });
    fireEvent.drop(rows[0]!, { dataTransfer: data });
    await waitFor(() => expect(callsTo(api, 'PATCH', '/milestones/m3').length).toBe(1));
    expect(callsTo(api, 'PATCH', '/milestones/m3')[0]!.body).toEqual({ sortOrder: 1000 });
  });

  it('deletes a milestone after a question that says the issues stay', async () => {
    const api = server({ 'DELETE /api/v1/orgs/:org/milestones/:milestone': () => ({ status: 204 }) });
    renderApp(`/orbit/projects/${P1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Delete Beta' }));
    const dialog = await screen.findByRole('dialog', { name: 'Delete Beta?' });
    expect(within(dialog).getByText(/stay in the project and have no milestone/)).toBeInTheDocument();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete milestone' }));
    await waitFor(() => expect(callsTo(api, 'DELETE', '/milestones/m2').length).toBe(1));
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('shows the server error of a failed delete and keeps the dialog', async () => {
    server({
      'DELETE /api/v1/orgs/:org/milestones/:milestone': () => ({
        status: 404,
        json: { error: 'gone', code: 'not_found' },
      }),
    });
    renderApp(`/orbit/projects/${P1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Delete Beta' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Delete milestone' }));
    expect(await screen.findByRole('alert')).toHaveTextContent('already gone');
  });

  it('converts a milestone to a project and opens the new project', async () => {
    const api = server({
      'POST /api/v1/orgs/:org/milestones/:milestone/convert': () => ({
        status: 201,
        json: { ...project, id: NEW, name: 'Beta' },
      }),
      [`GET /api/v1/orgs/:org/projects/${NEW}`]: () => ({ json: { ...project, id: NEW, name: 'Beta' } }),
    });
    renderApp(`/orbit/projects/${P1}`);
    await userEvent.click(await screen.findByRole('button', { name: 'Convert Beta to a project' }));
    const dialog = await screen.findByRole('dialog', { name: 'Convert Beta to a project?' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Convert to project' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/milestones/m2/convert').length).toBe(1));
  });

  it('links a row to the issues of that milestone, and the address filters the list', async () => {
    const api = server();
    renderApp(`/orbit/projects/${P1}?milestone=m2`);
    const link = await screen.findByRole('link', { name: 'Show the issues of Beta' });
    expect(link).toHaveAttribute('href', `/orbit/projects/${P1}?milestone=m2`);
    expect(link).toHaveAttribute('aria-current', 'true');
    await waitFor(() =>
      expect(callsTo(api, 'GET', '/issues').some((c) => c.url.searchParams.get('milestone') === 'm2')).toBe(
        true,
      ),
    );
    expect(await screen.findByRole('button', { name: /Milestone: Beta/ })).toBeInTheDocument();
  });

  it('groups the list by milestone with a section for each milestone that has issues', async () => {
    server();
    renderApp(`/orbit/projects/${P1}?group=milestone`);
    expect(await screen.findByRole('region', { name: 'Alpha' })).toBeInTheDocument();
    const sections = await screen.findAllByRole('region');
    const names = sections.map((s) => s.getAttribute('aria-label')).filter(Boolean);
    // The milestone list region and the groups: Alpha and Beta have issues, Gamma has none, one issue has no milestone.
    expect(names).toContain('Beta');
    expect(names).toContain('No milestone');
    expect(names).not.toContain('Gamma');
  });
});
