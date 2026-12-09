import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { ChangeRequest } from '../../api/types';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-333: the diff of a linked change request, read when its row is opened.

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const cr: ChangeRequest = {
  id: 'cr1',
  integrationId: 'int-1',
  provider: 'github',
  repoPath: 'octo/app',
  number: 7,
  url: 'https://github.example.com/octo/app/pull/7',
  title: 'Fix it',
  author: 'octo',
  authorUser: null,
  state: 'open',
  changesRequested: false,
  checks: null,
  createdAt: '2026-10-02T00:00:00Z',
  updatedAt: '2026-10-02T00:00:00Z',
};
const DIFF = '/api/v1/orgs/:org/issues/:issue/change-requests/:link/diff';

function setup(diff: () => { status?: number; json: unknown }) {
  const issue = makeIssue(1);
  return mockApi({
    ...baseRoutes([issue]),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...issue, relations: emptyRel, stateHistory: [], attachments: [], changeRequests: [cr] },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/activity': () => ({ json: { items: [], nextCursor: null } }),
    [`GET ${DIFF}`]: diff,
  });
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('the diff of a change request', () => {
  it('reads nothing until the row is opened, then lists the files and shows a patch as text', async () => {
    const api = setup(() => ({
      json: {
        url: cr.url,
        headSha: 'abc',
        truncated: true,
        files: [
          {
            path: 'a.go',
            oldPath: null,
            status: 'modified',
            additions: 1,
            deletions: 1,
            patch: '@@ -1 +1 @@\n-<b>old</b>\n+new',
          },
          { path: 'logo.png', oldPath: null, status: 'added', additions: 0, deletions: 0, patch: null },
        ],
      },
    }));
    renderApp('/orbit/issue/ORB-1');
    const block = await screen.findByRole('region', { name: 'Changes' });
    expect(api.calls.some((c) => c.url.pathname.endsWith('/diff'))).toBe(false);
    await userEvent.click(within(block).getByRole('button', { name: 'Show changes' }));
    const file = await within(block).findByRole('button', { name: /a\.go/ });
    const call = api.calls.find((c) => c.url.pathname.endsWith('/diff'));
    expect(call?.url.pathname).toBe('/api/v1/orgs/orbit/issues/ORB-1/change-requests/cr1/diff');
    await userEvent.click(file);
    // HTML in source code is text, not markup.
    expect(within(block).getByText('-<b>old</b>')).toBeInTheDocument();
    await userEvent.click(within(block).getByRole('button', { name: /logo\.png/ }));
    expect(within(block).getByText(/No text diff for this file/)).toBeInTheDocument();
    expect(within(block).getByText(/Some files or text are left out/)).toBeInTheDocument();
    expect(within(block).getByRole('link', { name: /See all on the host/ })).toHaveAttribute('href', cr.url);
  });

  it('shows a failure in words and offers another try', async () => {
    setup(() => ({
      status: 502,
      json: { error: 'the git host refused the token', code: 'provider_unauthorized' },
    }));
    renderApp('/orbit/issue/ORB-1');
    const block = await screen.findByRole('region', { name: 'Changes' });
    await userEvent.click(within(block).getByRole('button', { name: 'Show changes' }));
    expect(await within(block).findByRole('alert')).toHaveTextContent('the git host refused the token');
    expect(within(block).getByRole('button', { name: 'Try again' })).toBeInTheDocument();
  });
});
