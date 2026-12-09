import { configure, fireEvent, screen, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { CommentDraft } from '../../api/types';
import { commentDraftKey, pendingCommentDeleteKey, readDraft, writeDraft } from '../../lib/drafts';
import { baseRoutes, makeIssue, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-351: saved comment drafts. The comment box syncs to the server and restores on another device; the
// Drafts page and its badge show both kinds (decisions-T113).

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const draft = (over: Partial<CommentDraft> = {}): CommentDraft => ({
  issueId: '00000000-0000-4000-8000-0000000000aa',
  issue: 'ORB-1',
  issueTitle: 'Issue 1',
  body: 'Written on my phone',
  createdAt: '2026-11-18T00:00:00Z',
  updatedAt: '2026-11-19T00:00:00Z',
  ...over,
});

function setup(
  saved: CommentDraft[] = [],
  over: Record<string, Handler> = {},
  issueDrafts: { id: string }[] = [],
) {
  return mockApi({
    ...baseRoutes([makeIssue(1)], issueDrafts, saved),
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...makeIssue(1), relations: emptyRel, stateHistory: [], attachments: [] },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/projects': () => ({ json: { items: [], nextCursor: null } }),
    'POST /api/v1/orgs/:org/issues/:issue/comments': (r) => ({
      status: 201,
      json: {
        id: 'c1',
        issueId: 'i1',
        parentId: null,
        body: (r.body as { body: string }).body,
        createdAt: '2026-11-20T00:00:00Z',
        updatedAt: '2026-11-20T00:00:00Z',
        author: null,
      },
    }),
    ...over,
  });
}
type Api = ReturnType<typeof setup>;
const calls = (api: Api, method: string) =>
  api.calls.filter((c) => c.method === method && c.url.pathname.includes('/me/comment-drafts/'));

beforeEach(() => localStorage.clear());

describe('comment box', () => {
  it('restores a draft saved on another device', async () => {
    setup([draft()]);
    renderApp('/orbit/issue/ORB-1');
    await waitFor(() => expect(screen.getByLabelText('Leave a comment')).toHaveValue('Written on my phone'));
  });

  it('saves what is typed to the server after a pause, once', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.type(await screen.findByLabelText('Leave a comment'), 'Half a thought');
    await waitFor(() => expect(calls(api, 'PUT')).toHaveLength(1), { timeout: 4000 });
    expect(calls(api, 'PUT')[0]!.url.pathname).toMatch(/\/me\/comment-drafts\/ORB-1$/);
    expect(calls(api, 'PUT')[0]!.body).toEqual({ body: 'Half a thought' });
  });

  it('sending the comment deletes the server copy', async () => {
    const api = setup([draft()]);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await waitFor(() => expect(screen.getByLabelText('Leave a comment')).toHaveValue('Written on my phone'));
    await user.click(screen.getByRole('button', { name: 'Comment' }));
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(1));
    expect(readDraft(commentDraftKey('u1', 'orbit', 'ORB-1'))).toBeUndefined();
  });

  it('a newer browser copy is kept over an older server copy', async () => {
    const api = setup([draft({ updatedAt: '2020-01-01T00:00:00Z' })]);
    writeDraft(commentDraftKey('u1', 'orbit', 'ORB-1'), 'Typed here, later');
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByLabelText('Leave a comment')).toHaveValue('Typed here, later');
    await new Promise((r) => setTimeout(r, 300));
    expect(calls(api, 'PUT')).toHaveLength(0);
  });
});

describe('Drafts page with both kinds', () => {
  it('lists a comment draft, counts it, and discards it', async () => {
    const api = setup([draft()]);
    const user = userEvent.setup();
    writeDraft(commentDraftKey('u1', 'orbit', 'ORB-1'), 'Written on my phone');
    renderApp('/orbit/drafts');
    expect(await screen.findByText('Comment on ORB-1')).toBeInTheDocument();
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    expect(screen.getByText('Written on my phone')).toBeInTheDocument();
    expect(await screen.findByTestId('drafts-badge')).toHaveTextContent('1');
    expect(screen.getByRole('link', { name: 'Open draft: Comment on ORB-1' })).toHaveAttribute(
      'href',
      '/orbit/issue/ORB-1',
    );
    await user.click(screen.getByRole('button', { name: 'Discard draft: Comment on ORB-1' }));
    await waitFor(() => expect(screen.queryByText('Comment on ORB-1')).not.toBeInTheDocument());
    expect(calls(api, 'DELETE')).toHaveLength(1);
    expect(readDraft(commentDraftKey('u1', 'orbit', 'ORB-1'))).toBeUndefined();
  });

  it('mixes both kinds, newest first, and counts both', async () => {
    setup([draft()], {}, [
      {
        id: '00000000-0000-4000-8000-000000000001',
        team: 'ORB',
        title: 'New issue draft',
        description: '',
        status: null,
        priority: 0,
        assignee: null,
        labels: [],
        dueDate: null,
        estimate: null,
        createdAt: '2026-11-19T12:00:00Z',
        updatedAt: '2026-11-19T12:00:00Z',
      } as never,
    ]);
    renderApp('/orbit/drafts');
    await screen.findByText('Comment on ORB-1');
    // The issue draft (19 Nov 12:00) is newer than the comment draft (19 Nov 00:00).
    const rows = screen.getAllByRole('listitem').map((li) => li.textContent ?? '');
    expect(rows).toHaveLength(2);
    expect(rows[0]).toContain('New issue draft');
    expect(rows[1]).toContain('Comment on ORB-1');
    expect(await screen.findByTestId('drafts-badge')).toHaveTextContent('2');
  });

  it('shows a quiet notice when one list fails, and still shows the other', async () => {
    setup([draft()], {
      'GET /api/v1/orgs/:org/me/drafts': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
    });
    renderApp('/orbit/drafts');
    expect(await screen.findByText('Comment on ORB-1')).toBeInTheDocument();
    expect(await screen.findByText(/Some drafts could not be loaded/)).toBeInTheDocument();
  });
});

describe('comment box sync rules', () => {
  const box = () => screen.findByLabelText('Leave a comment');

  it('sends a waiting change at once when the page hides', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.type(await box(), 'Leaving now');
    expect(calls(api, 'PUT')).toHaveLength(0);
    fireEvent(window, new Event('pagehide'));
    await waitFor(() => expect(calls(api, 'PUT')).toHaveLength(1));
    expect(calls(api, 'PUT')[0]!.body).toEqual({ body: 'Leaving now' });
  });

  it('emptying the box deletes the server copy', async () => {
    const api = setup([draft()]);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await waitFor(() => expect(screen.getByLabelText('Leave a comment')).toHaveValue('Written on my phone'));
    await user.clear(await box());
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(1));
  });

  it('emptying the box before the list is read still deletes the server copy', async () => {
    let release: () => void = () => undefined;
    const gate = new Promise<void>((r) => (release = r));
    const api = setup([draft()], {
      'GET /api/v1/orgs/:org/me/comment-drafts': async () => {
        await gate;
        return { json: { items: [draft()] } };
      },
    });
    const user = userEvent.setup();
    writeDraft(commentDraftKey('u1', 'orbit', 'ORB-1'), 'abc');
    renderApp('/orbit/issue/ORB-1');
    await user.clear(await box());
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(1));
    release();
    await new Promise((r) => setTimeout(r, 200));
    // The late list does not refill the emptied box.
    expect(await box()).toHaveValue('');
  });

  it('a failed save keeps the text in the box and in this browser', async () => {
    const api = setup([], {
      'PUT /api/v1/orgs/:org/me/comment-drafts/:issue': () => ({
        status: 500,
        json: { error: 'x', code: 'internal' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.type(await box(), 'Offline words');
    fireEvent(window, new Event('pagehide'));
    await waitFor(() => expect(calls(api, 'PUT')).toHaveLength(1));
    expect(await box()).toHaveValue('Offline words');
    expect(readDraft(commentDraftKey('u1', 'orbit', 'ORB-1'))).toBe('Offline words');
  });

  it('a failed delete after a send is retried at the next open and the draft is not restored', async () => {
    let fail = true;
    const api = setup([draft()], {
      'DELETE /api/v1/orgs/:org/me/comment-drafts/:issue': () =>
        fail ? { status: 500, json: { error: 'x', code: 'internal' } } : { status: 204 },
      // The mock list keeps no state across an override: once the delete works, the server holds nothing.
      'GET /api/v1/orgs/:org/me/comment-drafts': () => ({ json: { items: fail ? [draft()] : [] } }),
    });
    const user = userEvent.setup();
    const first = renderApp('/orbit/issue/ORB-1');
    await waitFor(() => expect(screen.getByLabelText('Leave a comment')).toHaveValue('Written on my phone'));
    await user.click(screen.getByRole('button', { name: 'Comment' }));
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(2)); // one retry
    await waitFor(() => expect(readDraft(pendingCommentDeleteKey('u1', 'orbit'))).toEqual(['ORB-1']));
    first.unmount();
    fail = false;
    renderApp('/orbit/issue/ORB-1');
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(3));
    expect(await box()).toHaveValue('');
    expect(readDraft(pendingCommentDeleteKey('u1', 'orbit'))).toBeUndefined();
  });

  it('a server copy newer than the browser copy replaces it', async () => {
    setup([draft({ updatedAt: '2026-11-19T00:00:00Z' })]);
    writeDraft(commentDraftKey('u1', 'orbit', 'ORB-1'), 'Old text here', Date.parse('2026-11-01T00:00:00Z'));
    renderApp('/orbit/issue/ORB-1');
    await waitFor(() => expect(screen.getByLabelText('Leave a comment')).toHaveValue('Written on my phone'));
  });

  it('restores the server draft in StrictMode too (effects run twice)', async () => {
    configure({ reactStrictMode: true });
    try {
      setup([draft()]);
      renderApp('/orbit/issue/ORB-1');
      await waitFor(() =>
        expect(screen.getByLabelText('Leave a comment')).toHaveValue('Written on my phone'),
      );
    } finally {
      configure({ reactStrictMode: false });
    }
  });
});
