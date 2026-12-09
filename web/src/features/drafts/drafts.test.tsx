import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, afterEach, describe, expect, it } from 'vitest';
import type { IssueDraft } from '../../api/types';
import { issueDraftKey, readDraft, writeDraft, type SyncedDraft } from '../../lib/drafts';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-266 step two: saved drafts. The page, the sidebar entry, the dialog's sync, and the rules that keep the
// server copy the owner (decisions-T62 #7 to #9).

const ID1 = '00000000-0000-4000-8000-000000000001';
const draft = (n: number, over: Partial<IssueDraft> = {}): IssueDraft => ({
  id: `00000000-0000-4000-8000-00000000000${n}`,
  team: 'ORB',
  title: `Draft ${n}`,
  description: 'First line\nsecond',
  status: null,
  priority: 2,
  assignee: null,
  labels: [],
  dueDate: null,
  estimate: null,
  createdAt: '2026-11-01T00:00:00Z',
  updatedAt: '2026-11-02T00:00:00Z',
  ...over,
});
const LOCAL = issueDraftKey('u1', 'orbit');
const local = (o: Partial<SyncedDraft> & { id: string }) =>
  writeDraft(LOCAL, { title: 'Local text', description: '', team: 'ORB', ...o });

beforeEach(() => {
  Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
    configurable: true,
    get() {
      return (this as HTMLElement).parentNode;
    },
  });
});
afterEach(() => {
  delete (HTMLElement.prototype as { offsetParent?: unknown }).offsetParent;
});

function setup(items: IssueDraft[] = [], extra: Parameters<typeof mockApi>[0] = {}) {
  return mockApi({
    ...baseRoutes([makeIssue(1)], items),
    'POST /api/v1/orgs/:org/issues': (r) => ({
      status: 201,
      json: makeIssue(91, { title: (r.body as { title: string }).title, identifier: 'ORB-91' }),
    }),
    ...extra,
  });
}
type Api = ReturnType<typeof setup>;
const calls = (api: Api, method: string) =>
  api.calls.filter((c) => c.method === method && c.url.pathname.includes('/me/drafts/'));

async function openNew(user: ReturnType<typeof userEvent.setup>) {
  await screen.findByText('Issue 1');
  await user.keyboard('c');
  return screen.findByRole('dialog', { name: 'New issue' });
}

describe('Drafts page', () => {
  it('lists saved drafts, shows the count in the sidebar and discards one', async () => {
    const api = setup([draft(1), draft(2, { team: null, title: '' })]);
    const user = userEvent.setup();
    renderApp('/orbit/drafts');
    expect(await screen.findByRole('heading', { name: 'Drafts' })).toBeInTheDocument();
    expect(await screen.findByText('Draft 1')).toBeInTheDocument();
    expect(screen.getByText('Untitled draft')).toBeInTheDocument();
    expect(screen.getAllByText('First line')).toHaveLength(2);
    expect(await screen.findByTestId('drafts-badge')).toHaveTextContent('2');
    await user.click(screen.getByRole('button', { name: 'Discard draft: Draft 1' }));
    await waitFor(() => expect(screen.queryByText('Draft 1')).not.toBeInTheDocument());
    expect(calls(api, 'DELETE')).toHaveLength(1);
    // Focus moved to the next row.
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Open draft: Untitled draft' })).toHaveFocus(),
    );
  });

  it('shows an empty state', async () => {
    setup();
    renderApp('/orbit/drafts');
    expect(await screen.findByText('No drafts')).toBeInTheDocument();
    expect(screen.queryByTestId('drafts-badge')).not.toBeInTheDocument();
  });

  it('Open fills the dialog without rewriting the draft; Create makes the issue and deletes it', async () => {
    const api = setup([draft(1, { title: 'Saved title', description: 'Saved body' })]);
    const user = userEvent.setup();
    renderApp('/orbit/drafts');
    await user.click(await screen.findByRole('button', { name: 'Open draft: Saved title' }));
    const dialog = await screen.findByRole('dialog', { name: 'New issue' });
    expect(within(dialog).getByRole('textbox', { name: 'Title' })).toHaveValue('Saved title');
    expect(within(dialog).getByRole('textbox', { name: 'Description' })).toHaveValue('Saved body');
    expect(within(dialog).getByText(/Draft restored/)).toBeInTheDocument();
    await within(dialog).findByRole('button', { name: 'Status: Backlog' });
    // Wait out the 1.5 s timer: nothing may be sent for an unchanged draft.
    await new Promise((r) => setTimeout(r, 1800));
    expect(calls(api, 'PUT')).toHaveLength(0);
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(1));
    expect(api.calls.some((c) => c.method === 'POST' && c.url.pathname === '/api/v1/orgs/orbit/issues')).toBe(
      true,
    );
  });

  it('Discard also clears the same draft kept in this browser (no resurrection)', async () => {
    setup([draft(1)]);
    const user = userEvent.setup();
    local({ id: ID1, serverAt: '2026-11-02T00:00:00Z' });
    renderApp('/orbit/drafts');
    await user.click(await screen.findByRole('button', { name: 'Discard draft: Draft 1' }));
    await waitFor(() => expect(readDraft(LOCAL)).toBeUndefined());
  });
});

describe('a local draft is checked against the server', () => {
  it('stale local: a newer server copy replaces it (two devices)', async () => {
    setup([draft(1, { title: 'Edited on device B', updatedAt: '2026-11-10T00:00:00Z' })]);
    const user = userEvent.setup();
    local({ id: ID1, title: 'Old text on device A', serverAt: '2026-11-02T00:00:00Z' });
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    expect(within(dialog).getByRole('textbox', { name: 'Title' })).toHaveValue('Edited on device B');
  });

  it('gone from the server: the local copy is dropped and nothing is sent', async () => {
    const api = setup([]);
    const user = userEvent.setup();
    local({ id: ID1, title: 'Discarded elsewhere', serverAt: '2026-11-02T00:00:00Z' });
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    expect(within(dialog).getByRole('textbox', { name: 'Title' })).toHaveValue('');
    await new Promise((r) => setTimeout(r, 1800));
    expect(calls(api, 'PUT')).toHaveLength(0);
    expect(readDraft(LOCAL)).toBeUndefined();
  });

  it('a save that never answers does not hold the dialog: the local copy shows after about 2 s', async () => {
    setup([draft(1)], {
      'GET /api/v1/orgs/:org/me/drafts': () => new Promise(() => undefined) as never,
    });
    const user = userEvent.setup();
    local({ id: ID1, title: 'Kept while the server hangs', serverAt: '2026-11-02T00:00:00Z' });
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    expect(within(dialog).getByRole('textbox', { name: 'Title' })).toHaveValue('Kept while the server hangs');
  }, 15000);

  it('same on both sides: the local copy is restored, and an unchanged one is not sent again', async () => {
    const api = setup([draft(1, { title: 'Same', description: '' })]);
    const user = userEvent.setup();
    local({
      id: ID1,
      title: 'Same',
      description: '',
      priority: 2,
      serverAt: '2026-11-02T00:00:00Z',
      sent: JSON.stringify({
        team: 'ORB',
        title: 'Same',
        description: '',
        status: null,
        priority: 2,
        assignee: null,
        labels: [],
        dueDate: null,
        estimate: null,
      }),
    });
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    expect(within(dialog).getByRole('textbox', { name: 'Title' })).toHaveValue('Same');
    await new Promise((r) => setTimeout(r, 1800));
    expect(calls(api, 'PUT')).toHaveLength(0);
  });

  it('a local draft that never reached the server is kept and sent', async () => {
    const api = setup([]);
    const user = userEvent.setup();
    local({ id: ID1, title: 'Offline text' });
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    expect(within(dialog).getByRole('textbox', { name: 'Title' })).toHaveValue('Offline text');
    await waitFor(() => expect(calls(api, 'PUT')).toHaveLength(1), { timeout: 5000 });
  });
});

describe('opening a draft from the page', () => {
  it('keeps a different unsent local draft by saving it to the server first', async () => {
    const api = setup([draft(1, { title: 'Saved one' })]);
    const user = userEvent.setup();
    const other = '00000000-0000-4000-8000-0000000000aa';
    local({ id: other, title: 'Unsent B' });
    renderApp('/orbit/drafts');
    await user.click(await screen.findByRole('button', { name: 'Open draft: Saved one' }));
    await screen.findByRole('dialog', { name: 'New issue' });
    await waitFor(() => expect(calls(api, 'PUT').some((c) => c.url.pathname.endsWith(other))).toBe(true));
  });
});

describe('the dialog saves a draft on the server', () => {
  it('sends the text after a moment, once per change, and deletes it when the form is emptied', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    const title = within(dialog).getByRole('textbox', { name: 'Title' });
    await user.type(title, 'Carry me');
    await waitFor(() => expect(calls(api, 'PUT')).toHaveLength(1), { timeout: 5000 });
    expect(calls(api, 'PUT')[0]!.body).toMatchObject({ title: 'Carry me', priority: 0 });
    await user.clear(title);
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(1));
  });

  it('a failed save shows a short hint', async () => {
    setup([], {
      'PUT /api/v1/orgs/:org/me/drafts/:draft': () => ({
        status: 400,
        json: { error: 'at most 50 drafts', code: 'validation_failed' },
      }),
    });
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'x');
    expect(
      await within(dialog).findByText(
        'Not saved to your other devices. It stays in this browser.',
        {},
        { timeout: 5000 },
      ),
    ).toBeInTheDocument();
  });

  it('Create right after typing: the save and the delete are in order, the delete is last', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Quick');
    await within(dialog).findByRole('button', { name: 'Status: Backlog' });
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(calls(api, 'DELETE')).toHaveLength(1));
    await new Promise((r) => setTimeout(r, 1800));
    const order = api.calls.filter((c) => c.url.pathname.includes('/me/drafts/')).map((c) => c.method);
    expect(order[order.length - 1]).toBe('DELETE');
    expect(order.filter((m) => m === 'DELETE')).toHaveLength(1);
  });

  it('a delete that fails is tried once more, then left for the next open', async () => {
    let n = 0;
    const api = setup([], {
      'DELETE /api/v1/orgs/:org/me/drafts/:draft': () => {
        n++;
        return { status: 500, json: { error: 'x', code: 'internal_error' } };
      },
    });
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Quick');
    await user.click(within(dialog).getByRole('button', { name: 'Create issue' }));
    await waitFor(() => expect(n).toBe(2), { timeout: 5000 });
    await waitFor(() => expect(localStorage.getItem('lp.draft.del.u1.orbit')).not.toBeNull());
    void api;
  });

  it('the tab hiding sends a waiting change at once', async () => {
    const api = setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const dialog = await openNew(user);
    await user.type(within(dialog).getByRole('textbox', { name: 'Title' }), 'Before reload');
    expect(calls(api, 'PUT')).toHaveLength(0);
    window.dispatchEvent(new Event('pagehide'));
    await waitFor(() => expect(calls(api, 'PUT')).toHaveLength(1));
  });
});
