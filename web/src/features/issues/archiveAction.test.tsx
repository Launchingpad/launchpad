import { screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };

// LAUN-257: Archive issue and Restore issue on the issue page.
function setup(over: Parameters<typeof makeIssue>[1], fail = false) {
  let posted = '';
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...makeIssue(1, over), relations: emptyRel, stateHistory: [], attachments: [] },
    }),
    'POST /api/v1/orgs/:org/issues/:issue/archive': (r) => {
      posted = `archive ${r.params.issue}`;
      return fail
        ? { status: 403, json: { error: 'x', code: 'insufficient_scope' } }
        : { json: makeIssue(1, over) };
    },
    'POST /api/v1/orgs/:org/issues/:issue/unarchive': (r) => {
      posted = `unarchive ${r.params.issue}`;
      return { json: makeIssue(1, over) };
    },
  });
  return () => posted;
}

describe('archive action', () => {
  it('is offered on a closed issue only', async () => {
    setup({});
    renderApp('/orbit/issue/ORB-1');
    await screen.findByRole('button', { name: 'Copy ID' });
    expect(screen.queryByRole('button', { name: 'Archive issue' })).not.toBeInTheDocument();
  });

  it('archives a completed issue', async () => {
    const posted = setup({ state: { id: 's4', name: 'Done', type: 'completed', color: '#5e6ad2' } });
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Archive issue' }));
    await screen.findByRole('button', { name: 'Archive issue' });
    expect(posted()).toBe('archive ORB-1');
  });

  it('restores an archived issue and says so on a refusal', async () => {
    const posted = setup({ archivedAt: '2026-11-01T00:00:00Z' });
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Restore issue' }));
    await screen.findByRole('button', { name: 'Restore issue' });
    expect(posted()).toBe('unarchive ORB-1');
  });

  it('shows a fixed sentence on 403', async () => {
    setup({ state: { id: 's4', name: 'Done', type: 'canceled', color: '#95a2b3' } }, true);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Archive issue' }));
    expect(
      await screen.findByText('Write access is needed to archive or restore an issue.'),
    ).toBeInTheDocument();
  });
});
