import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi, team } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';
import type { MoveIssueResult } from '../../api/types';
import { droppedText } from './MoveIssueDialog';

// LAUN-256 (decisions-T93): move an issue to another team, from the issue page and from the bulk bar.

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const web = { ...team, id: 'team2', key: 'WEB', name: 'Web' };
const dropped = (over: Partial<MoveIssueResult['dropped']> = {}) => ({
  labels: [],
  cycle: null,
  subscribers: 0,
  ...over,
});

function result(issue: ReturnType<typeof makeIssue>, from: string, over: Partial<MoveIssueResult> = {}) {
  return {
    issue: { ...issue, identifier: `WEB-${issue.number}`, team: { id: 'team2', key: 'WEB', name: 'Web' } },
    moved: true,
    fromIdentifier: from,
    dropped: dropped(),
    previous: { teamId: 'team1', stateId: 's1', labelIds: ['l1'], cycleId: null },
    ...over,
  } satisfies MoveIssueResult;
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('move an issue (issue page)', () => {
  function setup(over: { teams?: (typeof team)[]; fail?: number; archived?: boolean } = {}) {
    const posts: { path: string; body: unknown }[] = [];
    const issue = makeIssue(1, over.archived ? { archivedAt: '2026-11-01T00:00:00Z' } : {});
    let moved = false; // after the move the server answers every address with the issue under its new identifier
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: over.teams ?? [team, web], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: {
          ...(moved ? result(issue, 'ORB-1').issue : issue),
          relations: emptyRel,
          stateHistory: [],
          attachments: [],
        },
      }),
      'POST /api/v1/orgs/:org/issues/:issue/move': (r) => {
        posts.push({ path: String(r.params.issue), body: r.body });
        if (over.fail) return { status: over.fail, json: { error: 'x', code: 'validation_failed' } };
        moved = !moved;
        return {
          json: result(issue, 'ORB-1', { dropped: dropped({ labels: [{ id: 'l1', name: 'bug' }] }) }),
        };
      },
    });
    return posts;
  }

  it('moves the issue, shows the new identifier and what was dropped, and goes to the new address', async () => {
    const posts = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Move to team' }));
    const dialog = await screen.findByRole('dialog');
    // The issue's own team is not offered.
    expect(within(dialog).queryByRole('option', { name: 'Orbit (ORB)' })).not.toBeInTheDocument();
    const move = within(dialog).getByRole('button', { name: 'Move' });
    expect(move).toBeDisabled();
    await user.selectOptions(within(dialog).getByLabelText('Team'), 'WEB');
    await user.click(move);
    expect(await screen.findByText(/Moved to WEB-1\./)).toBeInTheDocument();
    expect(screen.getByText(/Not carried over: 1 label\./)).toBeInTheDocument();
    expect(posts).toEqual([{ path: 'ORB-1', body: { team: 'WEB' } }]);
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/WEB-1'));
  });

  it('Undo moves it back with the state, labels and cycle it had', async () => {
    const posts = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Move to team' }));
    await user.selectOptions(await screen.findByLabelText('Team'), 'WEB');
    await user.click(screen.getByRole('button', { name: 'Move' }));
    await user.click(await screen.findByRole('button', { name: 'Undo' }));
    await waitFor(() => expect(posts).toHaveLength(2));
    expect(posts[1]).toEqual({
      path: 'WEB-1',
      body: { team: 'team1', state: 's1', labels: ['l1'] },
    });
    expect(await screen.findByText('Moved back.')).toBeInTheDocument();
  });

  it('says why a move failed and keeps the dialog', async () => {
    setup({ fail: 400 });
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Move to team' }));
    await user.selectOptions(await screen.findByLabelText('Team'), 'WEB');
    await user.click(screen.getByRole('button', { name: 'Move' }));
    expect(await screen.findByText('That team is not available. Pick another team.')).toBeInTheDocument();
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });

  it('is not offered with one team, or on an archived issue', async () => {
    setup({ teams: [team] });
    renderApp('/orbit/issue/ORB-1');
    await screen.findByRole('button', { name: 'Copy ID' });
    expect(screen.queryByRole('button', { name: 'Move to team' })).not.toBeInTheDocument();
  });

  it('is not offered on an archived issue', async () => {
    setup({ archived: true });
    renderApp('/orbit/issue/ORB-1');
    await screen.findByRole('button', { name: 'Copy ID' });
    expect(screen.queryByRole('button', { name: 'Move to team' })).not.toBeInTheDocument();
  });
});

describe('the old identifier redirects', () => {
  it('shows the current identifier in the address when the server answers with it', async () => {
    const moved = makeIssue(5, {
      identifier: 'WEB-2',
      team: { id: 'team2', key: 'WEB', name: 'Web' },
    });
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team, web], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: { ...moved, relations: emptyRel, stateHistory: [], attachments: [] },
      }),
    });
    renderApp('/orbit/issue/ORB-5');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/WEB-2'));
  });
});

describe('move the selected issues (bulk bar)', () => {
  it('moves two issues in one request and reports the result', async () => {
    const a = makeIssue(1, { title: 'First' });
    const b = makeIssue(2, { title: 'Second' });
    let body: unknown = null;
    mockApi({
      ...baseRoutes([a, b]),
      'GET /api/v1/orgs/:org/teams': () => ({ json: { items: [team, web], nextCursor: null } }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [a, b], nextCursor: null } }),
      'POST /api/v1/orgs/:org/issues/bulk-move': (r) => {
        body = r.body;
        return {
          json: {
            items: [
              { ref: 'ORB-1', status: 'moved', result: result(a, 'ORB-1') },
              { ref: 'ORB-2', status: 'failed', error: 'x', code: 'conflict' },
            ],
          },
        };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    await screen.findByText('First');
    await user.click(screen.getByRole('checkbox', { name: 'Select ORB-1' }));
    await user.click(screen.getByRole('checkbox', { name: 'Select ORB-2' }));
    await user.click(screen.getByRole('button', { name: 'Move to team' }));
    await user.selectOptions(await screen.findByLabelText('Team'), 'WEB');
    await user.click(screen.getByRole('button', { name: 'Move' }));
    expect(await screen.findByText(/Moved to WEB-1\./)).toBeInTheDocument();
    expect(screen.getByText(/1 could not be moved\./)).toBeInTheDocument();
    expect(body).toEqual({ issues: ['ORB-1', 'ORB-2'], team: 'WEB' });
    // The selection is spent.
    await waitFor(() => expect(screen.queryByText('2 selected')).not.toBeInTheDocument());
  });
});

describe('droppedText', () => {
  it('is empty when nothing was dropped and lists each kind otherwise', () => {
    const base = result(makeIssue(1), 'ORB-1');
    expect(droppedText(base)).toBe('');
    expect(
      droppedText({
        ...base,
        dropped: dropped({
          labels: [{ id: 'a', name: 'a' }],
          cycle: { id: 'c', number: 2, name: null },
          subscribers: 3,
        }),
      }),
    ).toBe('Not carried over: 1 label, the cycle, 3 subscribers.');
  });

  it('sums the counts of a bulk move', () => {
    const one = (labels: number, cycle: boolean, subscribers: number) => ({
      ...result(makeIssue(1), 'ORB-1'),
      dropped: dropped({
        labels: Array.from({ length: labels }, (_, i) => ({ id: `l${i}`, name: `l${i}` })),
        cycle: cycle ? { id: 'c', number: 2, name: null } : null,
        subscribers,
      }),
    });
    expect(droppedText([one(4, true, 1), one(3, true, 0), one(0, true, 1)])).toBe(
      'Not carried over: 7 labels, 3 cycles, 2 subscribers.',
    );
  });
});
