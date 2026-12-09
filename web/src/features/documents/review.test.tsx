import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { applyTeamList } from '../../api/events';
import { keys } from '../../api/keys';
import type { Document } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { makeIssue, team, type Handler } from '../../test/mockApi';
import { renderApp, testClient } from '../../test/render';

const P1 = '01a00000-0000-7000-8000-000000000001';
const doc = (over: Partial<Document> = {}): Document => ({
  id: 'd1',
  title: 'Charter',
  content: 'Body',
  contentTruncated: false,
  slug: 'charter',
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
function server(routes: Record<string, Handler> = {}) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/documents': () => ({ json: page([doc()]) }),
      'GET /api/v1/orgs/:org/documents/:document/comments': () => ({ json: page([]) }),
      ...routes,
    },
  });
}

afterEach(() => vi.useRealTimers());

describe('edit versions', () => {
  it('sends the version read when Edit opened, even when a newer one arrives mid-edit', async () => {
    let current = doc();
    const bodies: Record<string, unknown>[] = [];
    server({
      'GET /api/v1/orgs/:org/documents/:document': () => ({ json: current }),
      'PATCH /api/v1/orgs/:org/documents/:document': (r) => {
        bodies.push(r.body as Record<string, unknown>);
        return { status: 409, json: { error: 'changed', code: 'version_conflict' } };
      },
    });
    const user = userEvent.setup();
    const { client } = renderApp('/orbit/documents/d1');
    await user.click(await screen.findByRole('button', { name: 'Edit document' }));
    current = doc({ version: 5, content: 'Theirs' });
    await client.invalidateQueries({ queryKey: keys.documentsAll('orbit') });
    expect(await screen.findByText(/Someone saved a newer version/)).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() => expect(bodies).toHaveLength(1));
    expect(bodies[0]!.version).toBe(1);
  });

  it('after a conflict "Save over the latest" resends with the latest version and the draft', async () => {
    let current = doc();
    const bodies: Record<string, unknown>[] = [];
    server({
      'GET /api/v1/orgs/:org/documents/:document': () => ({ json: current }),
      'PATCH /api/v1/orgs/:org/documents/:document': (r) => {
        bodies.push(r.body as Record<string, unknown>);
        if (bodies.length === 1) {
          current = doc({ version: 3, content: 'Theirs' });
          return { status: 409, json: { error: 'changed', code: 'version_conflict' } };
        }
        return { json: doc({ version: 4, content: 'Mine' }) };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents/d1');
    await user.click(await screen.findByRole('button', { name: 'Edit document' }));
    const c = screen.getByLabelText(/Content/);
    await user.clear(c);
    await user.type(c, 'Mine');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const over = await screen.findByRole('button', { name: 'Save over the latest' });
    await waitFor(() => expect(screen.getByLabelText(/Content/)).toHaveValue('Mine'));
    // Wait for the refetch to bring version 3 before the explicit overwrite.
    await new Promise((r) => setTimeout(r, 50));
    await user.click(over);
    await waitFor(() => expect(bodies).toHaveLength(2));
    expect(bodies[1]).toMatchObject({ version: 3, content: 'Mine' });
  });
});

describe('project tab keys', () => {
  it('Home selects Issues and End selects Documents', async () => {
    const { projectOf } = await import('../../test/mockApi');
    const project = projectOf({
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
    });
    server({
      'GET /api/v1/orgs/:org/projects/:project': () => ({ json: project }),
      'GET /api/v1/orgs/:org/milestones': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/projects/:project/updates': () => ({ json: page([]) }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/projects/' + P1);
    const issues = await screen.findByRole('tab', { name: 'Issues' });
    issues.focus();
    await user.keyboard('{End}');
    await waitFor(() =>
      expect(screen.getByRole('tab', { name: 'Documents' })).toHaveAttribute('aria-selected', 'true'),
    );
    await user.keyboard('{End}');
    expect(screen.getByRole('tab', { name: 'Documents' })).toHaveAttribute('aria-selected', 'true');
    await user.keyboard('{Home}');
    await waitFor(() =>
      expect(screen.getByRole('tab', { name: 'Issues' })).toHaveAttribute('aria-selected', 'true'),
    );
  });
});

describe('search debounce', () => {
  it('asks once, 250 ms after the last key', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    const api = server();
    renderApp('/orbit/documents');
    await screen.findByRole('link', { name: 'Charter' });
    const box = screen.getByLabelText('Search documents');
    fireEvent.change(box, { target: { value: 'c' } });
    fireEvent.change(box, { target: { value: 'ch' } });
    const asked = () => callsTo(api, 'GET', '/documents').filter((c) => c.url.searchParams.has('query'));
    await vi.advanceTimersByTimeAsync(200);
    expect(asked()).toHaveLength(0);
    await vi.advanceTimersByTimeAsync(100);
    await waitFor(() => expect(asked()).toHaveLength(1));
    expect(asked()[0]!.url.searchParams.get('query')).toBe('ch');
  });
});

describe('issue page', () => {
  it('a failed documents read is one quiet line, not a second alert', async () => {
    const issue = makeIssue(1, { id: 'issue-1' });
    server({
      'GET /api/v1/orgs/:org/issues/:issue': () => ({ json: issue }),
      'GET /api/v1/orgs/:org/documents': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
    });
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByText(/Could not load documents/)).toBeInTheDocument();
    expect(screen.queryAllByRole('alert')).toHaveLength(0);
  });
});

describe('team loss', () => {
  it('empties the document lists and details of the cache', async () => {
    const qc = testClient();
    const t = (key: string) => ({ ...team, id: key, key });
    applyTeamList(qc, 'orbit', [t('ORB'), t('XYZ')]);
    qc.setQueryData(keys.documentList('orbit', {}), 1);
    qc.setQueryData(keys.document('orbit', 'd1'), 1);
    qc.setQueryData(keys.documentComments('orbit', 'd1'), 1);
    applyTeamList(qc, 'orbit', [t('ORB')]);
    await waitFor(() => {
      expect(qc.getQueryData(keys.documentList('orbit', {}))).toBeUndefined();
      expect(qc.getQueryData(keys.document('orbit', 'd1'))).toBeUndefined();
      expect(qc.getQueryData(keys.documentComments('orbit', 'd1'))).toBeUndefined();
    });
  });
});

describe('markdown in a document', () => {
  it('drops a javascript: link and shows a third-party image as a link, not an image', async () => {
    server({
      'GET /api/v1/orgs/:org/documents/:document': () => ({
        json: doc({
          content:
            '[bad](javascript:alert(1)) ![pic](https://evil.example.com/x.png)\n\n<script>alert(1)</script>',
        }),
      }),
    });
    const { container } = renderApp('/orbit/documents/d1');
    await screen.findByRole('heading', { level: 1, name: 'Charter' });
    await screen.findByText('bad');
    expect(container.querySelector('a[href^="javascript"]')).toBeNull();
    expect(container.querySelector('img[src*="evil.example.com"]')).toBeNull();
    expect(container.querySelector('script')).toBeNull();
  });
});

describe('create idempotency', () => {
  it('reuses the key for the same draft and takes a new one for a changed draft', async () => {
    const keysSeen: string[] = [];
    server({
      'POST /api/v1/orgs/:org/documents': (r) => {
        keysSeen.push(r.headers.get('Idempotency-Key') ?? '');
        return { status: 500, json: { error: 'boom', code: 'internal' } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents');
    await user.click(await screen.findByRole('button', { name: 'New document' }));
    const dlg = await screen.findByRole('dialog');
    await user.type(within(dlg).getByLabelText('Title'), 'A');
    const send = () => user.click(within(dlg).getByRole('button', { name: 'Create document' }));
    await send();
    await waitFor(() => expect(keysSeen).toHaveLength(1));
    await within(dlg).findByRole('alert');
    await send();
    await waitFor(() => expect(keysSeen).toHaveLength(2));
    await user.type(within(dlg).getByLabelText('Title'), 'B');
    await within(dlg).findByRole('alert');
    await send();
    await waitFor(() => expect(keysSeen).toHaveLength(3));
    expect(keysSeen[1]).toBe(keysSeen[0]);
    expect(keysSeen[2]).not.toBe(keysSeen[0]);
  });
});
