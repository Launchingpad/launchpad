import { screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Cycle, Document, Project } from '../../api/types';
import { invalidateForEvent } from '../../api/events';
import { keys } from '../../api/keys';
import { callsTo, joinServer, page } from '../../test/join';
import { makeIssue, projectOf, team, type Handler } from '../../test/mockApi';
import { renderApp, testClient } from '../../test/render';

const P1 = '01a00000-0000-7000-8000-000000000001';
const proj = (over: Partial<Project> = {}): Project =>
  projectOf({
    id: P1,
    name: 'Apollo',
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
const project = proj();
const doc = (id: string, title: string, over: Partial<Document> = {}): Document => ({
  id,
  title,
  content: 'text',
  contentTruncated: false,
  slug: id,
  projectId: null,
  teamId: null,
  issueId: null,
  cycleId: null,
  initiativeId: null,
  creator: null,
  version: 1,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-02T00:00:00Z',
  archivedAt: null,
  ...over,
});
const cycle: Cycle = {
  id: 'cy3',
  team: { id: 'team1', key: 'ORB', name: 'Orbit' },
  number: 3,
  name: null,
  description: '',
  startsAt: new Date(Date.now() - 86400_000).toISOString(),
  endsAt: new Date(Date.now() + 86400_000 * 10).toISOString(),
  completedAt: null,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-01T00:00:00Z',
  archivedAt: null,
};

const listBy = (r: { url: URL }) => {
  const q = r.url.searchParams;
  const rows = [
    doc('dp', 'Project doc', { projectId: P1 }),
    doc('di', 'Issue doc', { issueId: 'issue-1' }),
    doc('dc', 'Cycle doc', { cycleId: 'cy3' }),
  ];
  const f = rows.filter(
    (d) =>
      (!q.get('project') || d.projectId === q.get('project')) &&
      (!q.get('issue') || d.issueId === q.get('issue')) &&
      (!q.get('cycle') || d.cycleId === q.get('cycle')),
  );
  return { json: page(f) };
};

function server(routes: Record<string, Handler> = {}) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/documents': listBy,
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: project }),
      'GET /api/v1/orgs/:org/projects': () => ({ json: page([project]) }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/projects/:project/updates': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/teams': () => ({ json: page([{ ...team, cyclesEnabled: true }]) }),
      'GET /api/v1/orgs/:org/cycles': () => ({ json: page([cycle]) }),
      ...routes,
    },
  });
}

describe('project Documents tab', () => {
  it('switches to the documents of that project only, and back to the issues', async () => {
    const api = server();
    const user = userEvent.setup();
    renderApp('/orbit/projects/' + P1);
    const tab = await screen.findByRole('tab', { name: 'Documents' });
    expect(screen.getByRole('tab', { name: 'Issues' })).toHaveAttribute('aria-selected', 'true');
    await user.click(tab);
    expect(await screen.findByRole('link', { name: 'Project doc' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Issue doc' })).not.toBeInTheDocument();
    expect(callsTo(api, 'GET', '/documents').at(-1)!.url.searchParams.get('project')).toBe(P1);
    expect(screen.getByRole('tab', { name: 'Documents' })).toHaveAttribute('aria-selected', 'true');
    await user.click(screen.getByRole('tab', { name: 'Issues' }));
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Project doc' })).not.toBeInTheDocument());
  });

  it('opens on the documents from the address and moves between tabs with the arrow keys', async () => {
    server();
    const user = userEvent.setup();
    renderApp('/orbit/projects/' + P1 + '?tab=documents');
    expect(await screen.findByRole('link', { name: 'Project doc' })).toBeInTheDocument();
    screen.getByRole('tab', { name: 'Documents' }).focus();
    await user.keyboard('{ArrowLeft}');
    expect(await screen.findByRole('tab', { name: 'Issues' })).toHaveFocus();
    expect(screen.getByRole('tab', { name: 'Issues' })).toHaveAttribute('aria-selected', 'true');
  });

  it('creates a document in the project', async () => {
    let body: unknown;
    server({
      'POST /api/v1/orgs/:org/documents': (r) => {
        body = r.body;
        return { status: 201, json: doc('dn', 'New', { projectId: P1 }) };
      },
      'GET /api/v1/orgs/:org/documents/:document': () => ({ json: doc('dn', 'New', { projectId: P1 }) }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/projects/' + P1 + '?tab=documents');
    await user.click(await screen.findByRole('button', { name: 'New document' }));
    await user.type(screen.getByLabelText('Title'), 'New');
    await user.click(screen.getByRole('button', { name: 'Create document' }));
    await waitFor(() => expect(body).toEqual({ title: 'New', projectId: P1 }));
  });
});

describe('cycle and issue documents', () => {
  it('the cycle documents page asks for that cycle', async () => {
    const api = server();
    renderApp('/orbit/team/ORB/cycle/3/documents');
    expect(await screen.findByRole('link', { name: 'Cycle doc' })).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/documents').at(-1)!.url.searchParams.get('cycle')).toBe('cy3');
  });

  it('an unknown cycle is not found', async () => {
    server();
    renderApp('/orbit/team/ORB/cycle/9/documents');
    expect(await screen.findByText('Cycle not found')).toBeInTheDocument();
  });

  it('the cycle page links to its documents', async () => {
    server({ 'GET /api/v1/orgs/:org/cycles/:cycle/snapshots': () => ({ json: page([]) }) });
    renderApp('/orbit/team/ORB/cycle/3');
    await screen.findByRole('heading', { name: 'Cycle 3' });
    await waitFor(() =>
      expect(screen.getAllByRole('link', { name: 'Documents' }).map((l) => l.getAttribute('href'))).toContain(
        '/orbit/team/ORB/cycle/3/documents',
      ),
    );
  });

  it('the issue page has a Documents section for that issue', async () => {
    const issue = makeIssue(1, { id: 'issue-1' });
    const api = server({
      'GET /api/v1/orgs/:org/issues/:issue': () => ({ json: issue }),
    });
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByRole('link', { name: 'Issue doc' })).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/documents').at(-1)!.url.searchParams.get('issue')).toBe('issue-1');
  });
});

describe('change feed', () => {
  it('a document event refreshes the document queries', () => {
    const qc = testClient();
    const org = 'orbit';
    qc.setQueryData(keys.documentList(org, {}), 1);
    qc.setQueryData(keys.documentComments(org, 'd1'), 1);
    invalidateForEvent(qc, org, { type: 'document.updated' });
    expect(qc.getQueryState(keys.documentList(org, {}))!.isInvalidated).toBe(true);
    invalidateForEvent(qc, org, { type: 'comment.created' });
    expect(qc.getQueryState(keys.documentComments(org, 'd1'))!.isInvalidated).toBe(true);
  });
});
