import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { keys } from '../../api/keys';
import { renderApp, testClient } from '../../test/render';

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };
const author = { id: 'u1', username: 'chen', name: 'Chen' };
const at = '2026-11-19T10:00:00Z';
const versions = [
  { id: 'v3', author, createdAt: at, sizeBytes: 12 },
  { id: 'v2', author, createdAt: at, sizeBytes: 8 },
  { id: 'v1', author: null, createdAt: at, sizeBytes: 5 },
];
const texts: Record<string, string> = { v3: 'line one\nnew line', v2: 'line one\nold line', v1: 'first' };

function setup(
  restore?: () => { status: number; json?: unknown },
  role: 'admin' | 'member' = 'admin',
  clear: () => { status: number; json?: unknown } = () => ({ status: 204 }),
) {
  const base = baseRoutes();
  return mockApi({
    ...base,
    'GET /api/v1/auth/session': (r) => {
      const res = base['GET /api/v1/auth/session']!(r) as { json: { orgs: { role: string }[] } };
      return { json: { ...res.json, orgs: res.json.orgs.map((o) => ({ ...o, role })) } };
    },
    'DELETE /api/v1/orgs/:org/issues/:issue/description-versions': clear,
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: {
        ...makeIssue(1, { description: 'line one\nnew line' }),
        relations: emptyRel,
        stateHistory: [],
        attachments: [],
      },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue/description-versions': () => ({ json: { items: versions } }),
    'GET /api/v1/orgs/:org/issues/:issue/description-versions/:version': (r) => ({
      json: { ...versions.find((v) => v.id === r.params.version)!, description: texts[r.params.version!] },
    }),
    'POST /api/v1/orgs/:org/issues/:issue/description-versions/:version/restore': () =>
      restore ? restore() : { json: makeIssue(1, { description: 'line one\nold line' }) },
  });
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('description history (LAUN-262)', () => {
  it('lists the versions, diffs the chosen one against the live text and restores it', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    const dialog = await screen.findByRole('dialog');
    const options = await within(dialog).findAllByRole('option');
    expect(options).toHaveLength(3);
    expect(options[0]).toHaveTextContent('(current)');
    expect(options[2]).toHaveTextContent('Earlier version');
    // The previous version is picked at first; the diff names what goes and what comes back.
    await waitFor(() => expect(options[1]).toHaveAttribute('aria-selected', 'true'));
    expect(await within(dialog).findByText(/old line/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Removed:/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Added:/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Restore this version' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const posts = api.calls.filter((c) => c.method === 'POST');
    expect(posts).toHaveLength(1);
    expect(posts[0]!.url.pathname).toContain('/description-versions/v2/restore');
  });

  it('arrow keys move the selection; the live version cannot be restored', async () => {
    setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    const dialog = await screen.findByRole('dialog');
    const options = await within(dialog).findAllByRole('option');
    await waitFor(() => expect(options[1]).toHaveAttribute('aria-selected', 'true'));
    options[1]!.focus();
    await user.keyboard('{ArrowUp}');
    expect(options[0]).toHaveAttribute('aria-selected', 'true');
    expect(options[0]).toHaveFocus();
    expect(within(dialog).getByRole('button', { name: 'Restore this version' })).toBeDisabled();
    await user.keyboard('{End}');
    expect(options[2]).toHaveAttribute('aria-selected', 'true');
  });

  it('shows an error when the restore fails and keeps the dialog open; Escape closes', async () => {
    setup(() => ({ status: 403, json: { error: 'no', code: 'forbidden' } }));
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText(/old line/);
    await user.click(within(dialog).getByRole('button', { name: 'Restore this version' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('write access');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument();
  });

  it('Clear history is for admins: it asks first, says the text is deleted for good, then deletes', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findAllByRole('option');
    await user.click(within(dialog).getByRole('button', { name: 'Clear history' }));
    const confirm = await screen.findByRole('dialog', { name: /Clear the history of ORB-1/ });
    expect(confirm).toHaveTextContent(/for good/);
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    // Cancel has focus and goes back to the history, with no request.
    await waitFor(() => expect(within(confirm).getByRole('button', { name: 'Cancel' })).toHaveFocus());
    await user.click(within(confirm).getByRole('button', { name: 'Cancel' }));
    expect(await screen.findByRole('dialog', { name: /Description history of ORB-1/ })).toBeInTheDocument();
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Clear history' }));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Clear history' }),
    );
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    const dels = api.calls.filter((c) => c.method === 'DELETE');
    expect(dels).toHaveLength(1);
    expect(dels[0]!.url.pathname).toMatch(/\/issues\/ORB-1\/description-versions$/);
  });

  it('shows an error when clear fails and keeps the confirm open', async () => {
    setup(undefined, 'admin', () => ({ status: 403, json: { error: 'no', code: 'insufficient_scope' } }));
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    await within(await screen.findByRole('dialog')).findAllByRole('option');
    await user.click(screen.getByRole('button', { name: 'Clear history' }));
    await user.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Clear history' }),
    );
    expect(await screen.findByRole('alert')).toHaveTextContent('admin access');
  });

  it('a member does not see Clear history', async () => {
    setup(undefined, 'member');
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findAllByRole('option');
    expect(within(dialog).queryByRole('button', { name: 'Clear history' })).not.toBeInTheDocument();
  });

  it('Escape in the confirm goes back to the history, focus returns to Clear history, the error is reset', async () => {
    setup(undefined, 'admin', () => ({ status: 403, json: { error: 'no', code: 'insufficient_scope' } }));
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    await within(await screen.findByRole('dialog')).findAllByRole('option');
    const opener = screen.getByRole('button', { name: 'Clear history' });
    await user.click(opener);
    await user.click(
      within(await screen.findByRole('dialog', { name: /Clear the history/ })).getByRole('button', {
        name: 'Clear history',
      }),
    );
    expect(await screen.findByRole('alert')).toHaveTextContent('admin access');
    await user.keyboard('{Escape}');
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: /Clear the history/ })).not.toBeInTheDocument(),
    );
    expect(screen.getByRole('dialog', { name: /Description history/ })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole('button', { name: 'Clear history' })).toHaveFocus());
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
    // Open it again: no stale error.
    await user.click(screen.getByRole('button', { name: 'Clear history' }));
    await screen.findByRole('dialog', { name: /Clear the history/ });
    expect(screen.queryByRole('alert')).not.toBeInTheDocument();
  });

  it('a double click on the confirm sends one DELETE and the cached version texts are dropped', async () => {
    const client = testClient();
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1', client);
    await user.click(await screen.findByRole('button', { name: 'Description history' }));
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText(/old line/);
    const listKey = keys.issueDescVersions('orbit', 'ORB-1');
    const texts = () =>
      client
        .getQueryCache()
        .findAll({ queryKey: listKey })
        .filter((q) => q.queryKey.length > listKey.length);
    expect(texts().length).toBeGreaterThan(0);
    await user.click(within(dialog).getByRole('button', { name: 'Clear history' }));
    const confirm = await screen.findByRole('dialog', { name: /Clear the history/ });
    await user.dblClick(within(confirm).getByRole('button', { name: 'Clear history' }));
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(1);
    expect(texts()).toHaveLength(0);
  });
});
