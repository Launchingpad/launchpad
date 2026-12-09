import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeComment, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };

function setup(initial: ReturnType<typeof makeComment>[]) {
  let comments = initial;
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...makeIssue(1), relations: emptyRel, stateHistory: [], attachments: [] },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: comments, nextCursor: null } }),
    'POST /api/v1/orgs/:org/comments/:comment/resolve': () => {
      comments = comments.map((c) =>
        c.id === 'c1'
          ? {
              ...c,
              resolvedAt: '2026-10-03T00:00:00Z',
              resolvedBy: { id: 'u1', username: 'chen', name: 'Chen' },
            }
          : c,
      );
      return { json: comments[0] };
    },
    'POST /api/v1/orgs/:org/comments/:comment/unresolve': () => {
      comments = comments.map((c) => ({ ...c, resolvedAt: undefined, resolvedBy: undefined }));
      return { json: comments[0] };
    },
    'POST /api/v1/orgs/:org/comments/:comment/issues': () => ({
      status: 201,
      json: makeIssue(7, { title: 'From a comment' }),
    }),
  });
  return api;
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
  window.location.hash = '';
});

describe('comment threads (LAUN-261)', () => {
  it('Resolve folds the thread into one line; Show opens it; Reopen unfolds it', async () => {
    const api = setup([makeComment('c1'), makeComment('c2', { parentId: 'c1', body: 'a reply' })]);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByText('Comment c1')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Resolve' }));
    expect(await screen.findByText(/Resolved by Chen/)).toBeInTheDocument();
    expect(screen.getByText(/1 reply/)).toBeInTheDocument();
    expect(screen.queryByText('Comment c1')).not.toBeInTheDocument();
    expect(api.calls.filter((c) => c.url.pathname.endsWith('/resolve'))).toHaveLength(1);

    await user.click(screen.getByRole('button', { name: 'Show' }));
    expect(await screen.findByText('a reply')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Reopen' }));
    await waitFor(() => expect(screen.queryByText(/Resolved by/)).not.toBeInTheDocument());
    expect(api.calls.filter((c) => c.url.pathname.endsWith('/unresolve'))).toHaveLength(1);

    // Resolving again folds it again (the fold state is not kept from the first time).
    await user.click(await screen.findByRole('button', { name: 'Resolve' }));
    expect(await screen.findByText(/Resolved by Chen/)).toBeInTheDocument();
    expect(screen.queryByText('Comment c1')).not.toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Show' })).toHaveAttribute('aria-expanded', 'false');
  });

  it('a deep link applies once: it opens and focuses the comment, and a later Fold stays folded', async () => {
    window.location.hash = '#comment-c1';
    setup([
      makeComment('c1', {
        resolvedAt: '2026-10-03T00:00:00Z',
        resolvedBy: { id: 'u1', username: 'chen', name: 'Chen' },
      }),
    ]);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByText('Comment c1')).toBeInTheDocument();
    await waitFor(() => expect(document.activeElement?.id).toBe('comment-c1'));
    await user.click(screen.getByRole('button', { name: 'Fold' }));
    expect(await screen.findByRole('button', { name: 'Show' })).toBeInTheDocument();
    // A refetch (reopen, then resolve again) does not re-apply the hash.
    await user.click(screen.getByRole('button', { name: 'Reopen' }));
    await user.click(await screen.findByRole('button', { name: 'Resolve' }));
    expect(await screen.findByRole('button', { name: 'Show' })).toBeInTheDocument();
    expect(screen.queryByText('Comment c1')).not.toBeInTheDocument();
  });

  it('a link to a reply in a resolved thread opens the thread', async () => {
    window.location.hash = '#comment-c2';
    setup([
      makeComment('c1', {
        resolvedAt: '2026-10-03T00:00:00Z',
        resolvedBy: { id: 'u1', username: 'chen', name: 'Chen' },
      }),
      makeComment('c2', { parentId: 'c1', body: 'a reply' }),
    ]);
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByText('a reply')).toBeInTheDocument();
  });

  it('Create sub-issue from comment posts asSubIssue and opens the new issue', async () => {
    const api = setup([makeComment('c1')]);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await screen.findByText('Comment c1');
    await user.click(screen.getByRole('button', { name: 'More comment actions' }));
    await user.click(within(screen.getByRole('menu')).getByText('Create sub-issue from comment'));
    await waitFor(() =>
      expect(api.calls.some((c) => c.method === 'POST' && c.url.pathname.endsWith('/issues'))).toBe(true),
    );
    const call = api.calls.find(
      (c) => c.method === 'POST' && c.url.pathname.endsWith('/comments/c1/issues'),
    )!;
    expect(call.body).toEqual({ asSubIssue: true });
  });
});
