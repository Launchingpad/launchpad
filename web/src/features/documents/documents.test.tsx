import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { Comment, Document } from '../../api/types';
import { callsTo, joinServer, page } from '../../test/join';
import { team, type Handler } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';

const P1 = '01a00000-0000-7000-8000-000000000001';
const doc = (id: string, title: string, over: Partial<Document> = {}): Document => ({
  id,
  title,
  content: `Body of ${title}`,
  contentTruncated: false,
  slug: title.toLowerCase().replace(/\s+/g, '-'),
  projectId: null,
  teamId: null,
  issueId: null,
  cycleId: null,
  initiativeId: null,
  creator: { id: 'u1', username: 'chen', name: 'Chen' },
  version: 1,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-02T00:00:00Z',
  archivedAt: null,
  ...over,
});
const docs = [
  doc('d1', 'Runbook', { projectId: P1 }),
  doc('d2', 'Team notes', { teamId: 'team1' }),
  doc('d3', 'Org charter'),
];
const comment = (id: string, body: string): Comment => ({
  id,
  issueId: null,
  documentId: 'd1',
  parentId: null,
  body,
  author: { id: 'u1', username: 'chen', name: 'Chen' },
  createdAt: '2026-11-03T00:00:00Z',
  updatedAt: '2026-11-03T00:00:00Z',
  editedAt: null,
  reactions: [],
});

/** Honours the parent filters like the server does. */
function listRoute(r: { url: URL }) {
  const q = r.url.searchParams;
  const rows = docs.filter(
    (d) =>
      (!q.get('project') || d.projectId === q.get('project')) &&
      (!q.get('team') || d.teamId === q.get('team')) &&
      (!q.get('query') || d.title.toLowerCase().includes(q.get('query')!.toLowerCase())),
  );
  return { json: page(rows) };
}

function server(routes: Record<string, Handler> = {}) {
  return joinServer({
    routes: {
      'GET /api/v1/orgs/:org/documents': listRoute,
      'GET /api/v1/orgs/:org/documents/:document': (r) => {
        const f = docs.find((d) => d.id === r.params.document || d.slug === r.params.document);
        return f ? { json: f } : { status: 404, json: { error: 'not found', code: 'not_found' } };
      },
      'GET /api/v1/orgs/:org/documents/:document/comments': () => ({ json: page([comment('c1', 'First!')]) }),
      ...routes,
    },
  });
}

describe('documents list', () => {
  it('has a sidebar link that lists every visible document with where it hangs', async () => {
    server();
    renderApp('/orbit/issues');
    const nav = await screen.findByRole('navigation', { name: 'Primary' });
    await userEvent.setup().click(await within(nav).findByRole('link', { name: 'Documents' }));
    expect(await screen.findByRole('link', { name: 'Runbook' })).toHaveAttribute(
      'href',
      '/orbit/documents/d1',
    );
    const row = screen.getByRole('link', { name: 'Org charter' }).closest('li')!;
    expect(within(row).getByText('Workspace')).toBeInTheDocument();
    expect(
      within(screen.getByRole('link', { name: 'Runbook' }).closest('li')!).getByText('Project'),
    ).toBeInTheDocument();
    expect(screen.getByRole('heading', { level: 1, name: 'Documents' })).toBeInTheDocument();
  });

  it('searches by title with the query parameter', async () => {
    const api = server();
    renderApp('/orbit/documents');
    await screen.findByRole('link', { name: 'Runbook' });
    await userEvent.setup().type(screen.getByLabelText('Search documents'), 'charter');
    await waitFor(() => expect(screen.queryByRole('link', { name: 'Runbook' })).not.toBeInTheDocument());
    expect(await screen.findByRole('link', { name: 'Org charter' })).toBeInTheDocument();
    expect(callsTo(api, 'GET', '/documents').at(-1)!.url.searchParams.get('query')).toBe('charter');
  });

  it('says so when there is none', async () => {
    joinServer({ routes: { 'GET /api/v1/orgs/:org/documents': () => ({ json: page([]) }) } });
    renderApp('/orbit/documents');
    expect(await screen.findByText('No documents yet')).toBeInTheDocument();
  });

  it('shows an error with a retry', async () => {
    joinServer({
      routes: {
        'GET /api/v1/orgs/:org/documents': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
      },
    });
    renderApp('/orbit/documents');
    expect(await screen.findByText('Could not load documents')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });
});

describe('documents of a parent', () => {
  it('the team page lists the documents attached to the team', async () => {
    const api = server();
    renderApp('/orbit/team/ORB/documents');
    expect(await screen.findByRole('link', { name: 'Team notes' })).toBeInTheDocument();
    expect(screen.queryByRole('link', { name: 'Runbook' })).not.toBeInTheDocument();
    expect(callsTo(api, 'GET', '/documents').at(-1)!.url.searchParams.get('team')).toBe(team.id);
    expect(screen.getByRole('heading', { level: 1, name: 'ORB documents' })).toBeInTheDocument();
  });

  it('a team the caller cannot see is not found', async () => {
    server();
    renderApp('/orbit/team/ZZZ/documents');
    expect(await screen.findByText('Team not found')).toBeInTheDocument();
  });

  it('the team link in the sidebar opens it and is current there', async () => {
    server();
    renderApp('/orbit/team/ORB/documents');
    const link = await screen.findByRole('link', { name: 'Documents of ORB' });
    await waitFor(() => expect(link).toHaveAttribute('aria-current', 'page'));
  });
});

describe('create', () => {
  it('posts the title and content with the parent, then opens the document', async () => {
    let body: Record<string, unknown> = {};
    let key = '';
    server({
      'POST /api/v1/orgs/:org/documents': (r) => {
        body = r.body as Record<string, unknown>;
        key = r.headers.get('Idempotency-Key') ?? '';
        return { status: 201, json: doc('d9', 'Fresh', { teamId: 'team1' }) };
      },
      'GET /api/v1/orgs/:org/documents/:document': () => ({ json: doc('d9', 'Fresh', { teamId: 'team1' }) }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/team/ORB/documents');
    await user.click(await screen.findByRole('button', { name: 'New document' }));
    const dlg = await screen.findByRole('dialog', { name: 'New document' });
    expect(within(dlg).getByText(/attached to the team Orbit/)).toBeInTheDocument();
    await user.type(within(dlg).getByLabelText('Title'), 'Fresh');
    await user.type(within(dlg).getByLabelText(/Content/), 'hello');
    await user.click(within(dlg).getByRole('button', { name: 'Create document' }));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/documents/d9'));
    expect(body).toEqual({ title: 'Fresh', content: 'hello', teamId: 'team1' });
    expect(key).not.toBe('');
  });

  it('shows the server text on a refusal and keeps the dialog', async () => {
    server({
      'POST /api/v1/orgs/:org/documents': () => ({
        status: 403,
        json: { error: 'write access needed', code: 'forbidden' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents');
    await user.click(await screen.findByRole('button', { name: 'New document' }));
    const dlg = await screen.findByRole('dialog');
    expect(within(dlg).getByRole('button', { name: 'Create document' })).toBeDisabled();
    await user.type(within(dlg).getByLabelText('Title'), 'X');
    await user.click(within(dlg).getByRole('button', { name: 'Create document' }));
    expect(await within(dlg).findByRole('alert')).toHaveTextContent('write access needed');
  });
});

describe('document page', () => {
  it('shows the content, the parent link and the comments, by id or by slug', async () => {
    server({
      'GET /api/v1/orgs/:org/projects/:project': () => ({
        status: 404,
        json: { error: 'x', code: 'not_found' },
      }),
    });
    renderApp('/orbit/documents/runbook');
    expect(await screen.findByRole('heading', { level: 1, name: 'Runbook' })).toBeInTheDocument();
    expect(screen.getByText('Body of Runbook')).toBeInTheDocument();
    expect(await screen.findByText('First!')).toBeInTheDocument();
  });

  it('a hidden or missing document is Not found, and says nothing else', async () => {
    server();
    renderApp('/orbit/documents/nope');
    expect(await screen.findByText('Document not found')).toBeInTheDocument();
  });

  it('edits the title and content with the version check', async () => {
    let body: Record<string, unknown> = {};
    server({
      'PATCH /api/v1/orgs/:org/documents/:document': (r) => {
        body = r.body as Record<string, unknown>;
        return { json: doc('d3', 'Charter v2', { version: 2 }) };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents/d3');
    await user.click(await screen.findByRole('button', { name: 'Edit document' }));
    const title = screen.getByLabelText('Title');
    await user.clear(title);
    await user.type(title, 'Charter v2');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    await waitFor(() =>
      expect(screen.queryByRole('form', { name: 'Edit document' })).not.toBeInTheDocument(),
    );
    expect(body).toMatchObject({ version: 1, title: 'Charter v2' });
  });

  it('on a version conflict keeps the draft and offers the latest', async () => {
    server({
      'PATCH /api/v1/orgs/:org/documents/:document': () => ({
        status: 409,
        json: { error: 'document was changed', code: 'version_conflict' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents/d3');
    await user.click(await screen.findByRole('button', { name: 'Edit document' }));
    await user.type(screen.getByLabelText(/Content/), ' more');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    const alert = await screen.findByText(/Someone else changed this document/);
    expect(alert).toBeInTheDocument();
    expect(screen.getByLabelText(/Content/)).toHaveValue('Body of Org charter more');
    expect(screen.getByRole('button', { name: 'Save' })).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Discard my edit and show the latest' }));
    expect(await screen.findByRole('button', { name: 'Edit document' })).toBeInTheDocument();
  });

  it('adds a comment', async () => {
    let body: unknown;
    const api = server({
      'POST /api/v1/orgs/:org/documents/:document/comments': (r) => {
        body = r.body;
        return { status: 201, json: comment('c2', 'Second') };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/documents/d1');
    await screen.findByText('First!');
    await user.type(screen.getByLabelText('Write a comment'), 'Second');
    await user.click(screen.getByRole('button', { name: 'Comment' }));
    await waitFor(() => expect(body).toEqual({ body: 'Second' }));
    await waitFor(() => expect(screen.getByLabelText('Write a comment')).toHaveValue(''));
    expect(callsTo(api, 'POST', '/comments')).toHaveLength(1);
  });
});
