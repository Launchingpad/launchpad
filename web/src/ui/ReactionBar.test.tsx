import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeComment, makeIssue, mockApi, team } from '../test/mockApi';
import { renderApp } from '../test/render';
import type { ReactionGroup } from '../api/types';
import { canon, shown } from './ReactionBar';

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const chen = { id: 'u1', username: 'chen', name: 'Chen' };
const ada = { id: 'u9', username: 'ada', name: 'Ada' };

// LAUN-260: the reaction bar on an issue and a comment.
function setup(issueGroups: ReactionGroup[], commentGroups: ReactionGroup[]) {
  const issue = makeIssue(1, {});
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...issue, reactions: issueGroups, relations: emptyRel, stateHistory: [], attachments: [] },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({
      json: { items: [makeComment('c1', { reactions: commentGroups })], nextCursor: null },
    }),
    'GET /api/v1/orgs/:org/projects': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue/subscription': () => ({
      json: { state: 'default', reasons: [] },
    }),
    'POST /api/v1/orgs/:org/issues/:issue/reactions': () => ({ json: [] }),
    'DELETE /api/v1/orgs/:org/issues/:issue/reactions': () => ({ json: [] }),
    'POST /api/v1/orgs/:org/comments/:comment/reactions': () => ({ json: [] }),
  });
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('Reaction bar (LAUN-260)', () => {
  it('shows counts and who reacted, marks yours, and removes your own reaction', async () => {
    const api = setup([{ emoji: '👍', count: 2, users: [chen, ada] }], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    const pill = within(bar).getByRole('button', { name: /👍 2: Chen, Ada\. Remove your reaction/ });
    expect(pill).toHaveAttribute('aria-pressed', 'true');
    expect(pill).toHaveAttribute('title', 'Chen, Ada');
    await userEvent.click(pill);
    await waitFor(() => expect(api.calls.some((c) => c.method === 'DELETE')).toBe(true));
    const del = api.calls.find((c) => c.method === 'DELETE')!;
    expect(del.url.pathname).toBe('/api/v1/orgs/orbit/issues/ORB-1/reactions');
    expect(del.url.searchParams.get('emoji')).toBe('👍');
  });

  it("adds a reaction to someone else's pill and from the picker, each with an Idempotency-Key", async () => {
    const api = setup([], [{ emoji: '🎉', count: 1, users: [ada] }]);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Comment reactions' });
    const pill = within(bar).getByRole('button', { name: /🎉 1: Ada\. Add your reaction/ });
    expect(pill).toHaveAttribute('aria-pressed', 'false');
    await userEvent.click(pill);
    await waitFor(() =>
      expect(api.calls.some((c) => c.url.pathname.endsWith('/comments/c1/reactions'))).toBe(true),
    );
    const post = api.calls.find((c) => c.url.pathname.endsWith('/comments/c1/reactions'))!;
    expect(post.method).toBe('POST');
    expect(post.body).toEqual({ emoji: '🎉' });
    expect(post.headers.get('Idempotency-Key')).toBeTruthy();

    const issueBar = await screen.findByRole('group', { name: 'Issue reactions' });
    await userEvent.click(within(issueBar).getByRole('button', { name: 'Add reaction' }));
    await userEvent.click(within(issueBar).getByRole('button', { name: 'Rocket' }));
    await waitFor(() =>
      expect(api.calls.some((c) => c.url.pathname.endsWith('/issues/ORB-1/reactions'))).toBe(true),
    );
    const rocket = api.calls.find(
      (c) => c.url.pathname.endsWith('/issues/ORB-1/reactions') && c.method === 'POST',
    )!;
    expect(rocket.body).toEqual({ emoji: '🚀' });
  });

  it('refuses text in the "Other" field before any call', async () => {
    const api = setup([], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    await userEvent.click(within(bar).getByRole('button', { name: 'Add reaction' }));
    await userEvent.type(within(bar).getByLabelText('Other emoji'), 'hi{Enter}');
    expect(await within(bar).findByRole('alert')).toHaveTextContent('Use one emoji.');
    expect(api.calls.some((c) => c.url.pathname.endsWith('/reactions'))).toBe(false);
  });

  it('closes the picker with Escape', async () => {
    setup([], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    await userEvent.click(within(bar).getByRole('button', { name: 'Add reaction' }));
    expect(within(bar).getByRole('group', { name: 'Pick an emoji' })).toBeInTheDocument();
    await userEvent.keyboard('{Escape}');
    expect(within(bar).queryByRole('group', { name: 'Pick an emoji' })).toBeNull();
  });

  it('moves focus into the picker, and back to "Add reaction" on Escape and after a pick', async () => {
    setup([], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    const add = within(bar).getByRole('button', { name: 'Add reaction' });
    await userEvent.click(add);
    expect(within(bar).getByRole('button', { name: 'Thumbs up' })).toHaveFocus();
    await userEvent.keyboard('{Escape}');
    expect(add).toHaveFocus();
    await userEvent.click(add);
    await userEvent.click(within(bar).getByRole('button', { name: 'Rocket' }));
    expect(within(bar).queryByRole('group', { name: 'Pick an emoji' })).toBeNull();
    expect(add).toHaveFocus();
  });

  it('closes the picker when focus leaves it', async () => {
    setup([], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    await userEvent.click(within(bar).getByRole('button', { name: 'Add reaction' }));
    expect(within(bar).getByRole('group', { name: 'Pick an emoji' })).toBeInTheDocument();
    // Tab out of the picker (eight emoji and the field), past the end of the bar.
    for (let i = 0; i < 10; i++) await userEvent.tab();
    expect(screen.queryByRole('group', { name: 'Pick an emoji' })).toBeNull();
  });

  it('"Other" toggles an emoji you already used off, as its pill does', async () => {
    const api = setup([{ emoji: '🎉', count: 1, users: [chen] }], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    await userEvent.click(within(bar).getByRole('button', { name: 'Add reaction' }));
    await userEvent.type(within(bar).getByLabelText('Other emoji'), '🎉{Enter}');
    await waitFor(() => expect(api.calls.some((c) => c.method === 'DELETE')).toBe(true));
    const del = api.calls.find((c) => c.method === 'DELETE')!;
    expect(del.url.searchParams.get('emoji')).toBe('🎉');
  });

  it('treats the text, default and emoji forms as one reaction', async () => {
    const api = setup([{ emoji: '\u2764', count: 1, users: [chen] }], []);
    renderApp('/orbit/issue/ORB-1');
    const bar = await screen.findByRole('group', { name: 'Issue reactions' });
    // The stored form has no selector; the pill shows the emoji form and is pressed; the heart of the picker is the same one.
    const pill = within(bar).getByRole('button', { name: /\u2764\uFE0F 1: Chen/ });
    expect(pill).toHaveAttribute('aria-pressed', 'true');
    await userEvent.click(within(bar).getByRole('button', { name: 'Add reaction' }));
    const heart = within(bar).getByRole('button', { name: 'Heart' });
    expect(heart).toHaveAttribute('aria-pressed', 'true');
    await userEvent.click(heart);
    await waitFor(() => expect(api.calls.some((c) => c.method === 'DELETE')).toBe(true));
    expect(api.calls.find((c) => c.method === 'DELETE')!.url.searchParams.get('emoji')).toBe('\u2764');
    expect(canon('\u2764\uFE0E')).toBe('\u2764');
    expect(shown('\u2764')).toBe('\u2764\uFE0F');
    expect(shown('👍')).toBe('👍');
    expect(shown('1\u20E3')).toBe('1\uFE0F\u20E3');
  });
});
