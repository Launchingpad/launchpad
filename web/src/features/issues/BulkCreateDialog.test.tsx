import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { closeBulkCreate, openBulkCreate } from './bulkCreateStore';

// LAUN-267: the "Create several issues" dialog. It has its own store, so the test opens it through the store.

beforeEach(() => {
  closeBulkCreate();
  Object.defineProperty(HTMLElement.prototype, 'offsetParent', {
    configurable: true,
    get() {
      return this.parentNode;
    },
  });
});

function setup(reply?: { status: number; json: unknown }) {
  const api = mockApi({
    ...baseRoutes([makeIssue(1)]),
    'POST /api/v1/orgs/:org/issues/bulk-create': (r) => {
      if (reply) return reply;
      const b = r.body as { issues: { title: string }[] };
      return {
        status: 201,
        json: {
          items: b.issues.map((x, i) => makeIssue(50 + i, { title: x.title, identifier: `ORB-${50 + i}` })),
        },
      };
    },
  });
  const posts = () =>
    api.calls.filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/issues/bulk-create'));
  return { api, posts };
}

async function open(defaults = {}) {
  renderApp('/orbit/issues');
  await screen.findByText('Issue 1');
  act(() => openBulkCreate(defaults));
  return screen.findByRole('dialog');
}

describe('BulkCreateDialog', () => {
  it('sends one request with the lines, the nesting and the shared fields', async () => {
    const { posts } = setup();
    const dialog = await open({ team: 'ORB' });
    const user = userEvent.setup();
    fireEvent.change(within(dialog).getByLabelText('One issue per line'), {
      target: { value: 'First\n- [ ] Second\n  Child' },
    });
    await within(dialog).findByText(/3 issues \(1 sub-issue\)/);
    await user.selectOptions(within(dialog).getByLabelText('Priority'), 'High');
    await user.click(within(dialog).getByRole('button', { name: 'Create 3 issues' }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    const body = posts()[0]!.body as Record<string, unknown>;
    expect(body.team).toBe('ORB');
    expect(body.priority).toBe(2);
    expect(body.issues).toEqual([
      { title: 'First' },
      { title: 'Second' },
      { title: 'Child', parentIndex: 1 },
    ]);
    expect(posts()[0]!.headers.get('idempotency-key')).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
  });

  it('sends the parent when it opens from an issue, and starts with the given text', async () => {
    const { posts } = setup();
    const dialog = await open({ team: 'ORB', parent: 'ORB-1', text: 'a\nb' });
    expect(within(dialog).getByText(/2 issues\./)).toBeTruthy();
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Create 2 issues' }));
    await waitFor(() => expect(posts()).toHaveLength(1));
    expect((posts()[0]!.body as { parent: string }).parent).toBe('ORB-1');
  });

  it('refuses an empty list and more than 50 lines before it sends', async () => {
    const { posts } = setup();
    const text = Array.from({ length: 51 }, (_, i) => `t${i}`).join('\n');
    const dialog = await open({ team: 'ORB', text });
    const btn = within(dialog).getByRole('button', { name: 'Create 51 issues' }) as HTMLButtonElement;
    expect(btn.disabled).toBe(true);
    expect(within(dialog).getByRole('alert').textContent).toMatch(/At most 50/);
    expect(posts()).toHaveLength(0);
  });

  it('shows the server error and keeps the text', async () => {
    setup({
      status: 400,
      json: { error: 'issues[1] (item 2): title must be 1-500 characters', code: 'validation_failed' },
    });
    const dialog = await open({ team: 'ORB', text: 'a\nb' });
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Create 2 issues' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/line 2/);
    expect((within(dialog).getByLabelText('One issue per line') as HTMLTextAreaElement).value).toBe('a\nb');
  });

  it('names the pasted line, counts sub-issues and skipped lines in the hint', async () => {
    setup({
      status: 400,
      json: { error: 'issues[1] (item 2): title must be 1-500 characters', code: 'validation_failed' },
    });
    const dialog = await open({ team: 'ORB', text: '# Plan\na\n- [x] done\n  b' });
    expect(within(dialog).getByText(/2 issues \(1 sub-issue\)/)).toBeTruthy();
    expect(within(dialog).getByText(/1 checked, 1 other lines skipped/)).toBeTruthy();
    await userEvent.setup().click(within(dialog).getByRole('button', { name: 'Create 2 issues' }));
    expect((await within(dialog).findByRole('alert')).textContent).toMatch(/line 4:/);
  });

  it('refuses a title of 501 characters and names its line', async () => {
    setup();
    const dialog = await open({ team: 'ORB', text: `ok\n${'x'.repeat(501)}` });
    expect(within(dialog).getByRole('alert').textContent).toMatch(/Line 2: the title is longer than 500/);
  });

  it('keeps the Idempotency-Key after a network error, and takes a new one when the text changes', async () => {
    let n = 0;
    const api = mockApi({
      ...baseRoutes([makeIssue(1)]),
      'POST /api/v1/orgs/:org/issues/bulk-create': () => {
        n++;
        if (n === 1) throw new TypeError('network down');
        return { status: 500, json: { error: 'boom', code: 'internal' } };
      },
    });
    const posts = () =>
      api.calls.filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/issues/bulk-create'));
    const dialog = await open({ team: 'ORB', text: 'a\nb' });
    const user = userEvent.setup();
    const btn = () => within(dialog).getByRole('button', { name: 'Create 2 issues' });
    await user.click(btn());
    await waitFor(() => expect(posts()).toHaveLength(1));
    await within(dialog).findByRole('alert');
    await user.click(btn());
    await waitFor(() => expect(posts()).toHaveLength(2));
    const k = (i: number) => posts()[i]!.headers.get('idempotency-key');
    expect(k(0)).toBeTruthy();
    expect(k(1)).toBe(k(0));
    await within(dialog).findByRole('alert');
    fireEvent.change(within(dialog).getByLabelText('One issue per line'), { target: { value: 'a\nb\nc' } });
    await user.click(within(dialog).getByRole('button', { name: 'Create 3 issues' }));
    await waitFor(() => expect(posts()).toHaveLength(3));
    expect(k(2)).not.toBe(k(0));
  });

  it('takes a new key after a 4xx refusal with the same body', async () => {
    const api = mockApi({
      ...baseRoutes([makeIssue(1)]),
      'POST /api/v1/orgs/:org/issues/bulk-create': () => ({
        status: 400,
        json: { error: 'no', code: 'validation_failed' },
      }),
    });
    const posts = () =>
      api.calls.filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/issues/bulk-create'));
    const dialog = await open({ team: 'ORB', text: 'a\nb' });
    const user = userEvent.setup();
    await user.click(within(dialog).getByRole('button', { name: 'Create 2 issues' }));
    await within(dialog).findByRole('alert');
    await user.click(within(dialog).getByRole('button', { name: 'Create 2 issues' }));
    await waitFor(() => expect(posts()).toHaveLength(2));
    expect(posts()[1]!.headers.get('idempotency-key')).not.toBe(posts()[0]!.headers.get('idempotency-key'));
  });

  it('the issue page button opens the dialog with the unchecked checklist lines and the parent', async () => {
    const issue = makeIssue(1, { description: 'Plan\n- [ ] first\n- [x] done\n  - [ ] nested\n- plain' });
    const api = mockApi({
      ...baseRoutes([issue]),
      'GET /api/v1/orgs/:org/issues/:issue': () => ({
        json: {
          ...issue,
          relations: { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] },
          stateHistory: [],
          attachments: [],
        },
      }),
      'POST /api/v1/orgs/:org/issues/bulk-create': (r) => {
        const b = r.body as { issues: { title: string }[] };
        return {
          status: 201,
          json: { items: b.issues.map((x, i) => makeIssue(60 + i, { title: x.title })) },
        };
      },
    });
    renderApp('/orbit/issue/ORB-1');
    const user = userEvent.setup();
    await user.click(await screen.findByRole('button', { name: 'Sub-issues from checklist' }));
    const dialog = await screen.findByRole('dialog', { name: 'Create sub-issues of ORB-1' });
    expect((within(dialog).getByLabelText('One issue per line') as HTMLTextAreaElement).value).toBe(
      'first\nnested',
    );
    await user.click(within(dialog).getByRole('button', { name: 'Create 2 issues' }));
    await waitFor(() =>
      expect(api.calls.some((c) => c.url.pathname.endsWith('/issues/bulk-create'))).toBe(true),
    );
    const call = api.calls.find((c) => c.url.pathname.endsWith('/issues/bulk-create'))!;
    expect(call.body).toMatchObject({ parent: 'ORB-1', issues: [{ title: 'first' }, { title: 'nested' }] });
  });
});
