import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { TriageSuggestions } from '../../api/types';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const triage = { id: 's0', name: 'Triage', type: 'triage', color: '#bec2c8' } as const;
const HINTS: TriageSuggestions = {
  duplicates: [
    {
      issue: {
        id: 'i9',
        identifier: 'ORB-9',
        title: 'Login fails on Safari',
        stateName: 'Done',
        stateType: 'completed',
      },
      score: 0.75,
    },
  ],
  labels: [{ id: 'l1', name: 'crash-bug', color: '#ff0000', reasons: ['similar'], support: 1 }],
  assignees: [{ user: { id: 'u1', username: 'dana', name: 'Dana' }, reasons: ['reporter'], support: 3 }],
};

function setup(
  state: typeof triage | undefined,
  hints: TriageSuggestions = HINTS,
  opts: { failGet?: boolean; failFirstPost?: boolean } = {},
) {
  const posts: string[] = [];
  const keys: string[] = [];
  let failed = false;
  let current = hints;
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: {
        ...makeIssue(1, state ? { state } : {}),
        relations: emptyRel,
        stateHistory: [],
        attachments: [],
      },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/suggestions': () =>
      opts.failGet ? { status: 500, json: { error: 'x', code: 'internal' } } : { json: current },
    'POST /api/v1/orgs/:org/issues/:issue/suggestions/:action': (r) => {
      if (opts.failFirstPost && !failed) {
        failed = true;
        return { status: 500, json: { error: 'x', code: 'internal' } };
      }
      keys.push(r.headers.get('Idempotency-Key') ?? '');
      const body = r.body as { kind: string; value: string };
      posts.push(`${r.params.action} ${body.kind} ${body.value}`);
      current = { ...current, labels: body.kind === 'label' ? [] : current.labels };
      return { json: current };
    },
  });
  return Object.assign(posts, { keys });
}

// LAUN-314: the suggestions block of a triage issue.
describe('triage suggestions', () => {
  it('shows the hints on a triage issue, with the reason in plain words', async () => {
    setup(triage);
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByText('Possible duplicates')).toBeInTheDocument();
    expect(screen.getByText(/ORB-9 Login fails on Safari/)).toBeInTheDocument();
    expect(screen.getByText('75% alike')).toBeInTheDocument();
    expect(screen.getByText('on a similar issue')).toBeInTheDocument();
    expect(screen.getByText("in the reporter's recent issues")).toBeInTheDocument();
  });

  it('accepts and dismisses one hint, and the list follows the answer', async () => {
    const posts = setup(triage);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Accept label crash-bug' }));
    await screen.findByText('Possible duplicates');
    expect(screen.queryByRole('button', { name: 'Accept label crash-bug' })).not.toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Dismiss duplicate of ORB-9' }));
    await user.click(screen.getByRole('button', { name: 'Accept assignee Dana' }));
    expect([...posts]).toEqual(['accept label l1', 'dismiss duplicate ORB-9', 'accept assignee u1']);
  });

  it('draws nothing for an issue that is not in triage', async () => {
    setup(undefined);
    renderApp('/orbit/issue/ORB-1');
    await screen.findByRole('button', { name: 'Copy ID' });
    expect(screen.queryByText('Suggestions')).not.toBeInTheDocument();
  });

  it('draws nothing when there are no hints', async () => {
    setup(triage, { duplicates: [], labels: [], assignees: [] });
    renderApp('/orbit/issue/ORB-1');
    await screen.findByRole('button', { name: 'Copy ID' });
    expect(screen.queryByText('Suggestions')).not.toBeInTheDocument();
  });

  it('says so quietly when the hints cannot be read', async () => {
    setup(triage, HINTS, { failGet: true });
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByText('Suggestions are not available right now.')).toBeInTheDocument();
  });

  it('shows a failed accept, and the next accept of ANOTHER hint uses its own key', async () => {
    const posts = setup(triage, HINTS, { failFirstPost: true });
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Accept label crash-bug' }));
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Accept assignee Dana' }));
    await screen.findByText('Possible duplicates');
    expect([...posts]).toEqual(['accept assignee u1']);
    expect(posts.keys).toHaveLength(1);
    expect(posts.keys[0]).not.toBe('');
  });

  it('keeps the block and moves focus to its heading when the last hint goes', async () => {
    setup(triage, { duplicates: [], labels: HINTS.labels, assignees: [] });
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Accept label crash-bug' }));
    expect(await screen.findByText('No more suggestions.')).toBeInTheDocument();
    expect(screen.getByRole('heading', { name: 'Suggestions' })).toHaveFocus();
  });
});
