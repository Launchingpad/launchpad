import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

const emptyRel = { blocks: [], blockedBy: [], related: [], duplicateOf: [], duplicates: [] };

const file = (id: string, creator: string, name: string) => ({
  id,
  issueId: 'i1',
  kind: 'file',
  title: name,
  subtitle: '',
  url: null,
  filename: name,
  contentType: 'application/pdf',
  sizeBytes: 10,
  downloadUrl: `/api/v1/orgs/orbit/attachments/${id}/download`,
  creator: { id: creator, username: creator, name: creator },
  createdAt: '2026-10-02T00:00:00Z',
});

function setup(role: 'admin' | 'member', status = 204) {
  let items = [file('f1', 'u1', 'mine.pdf'), file('f2', 'u2', 'theirs.pdf')];
  const base = baseRoutes();
  const api = mockApi({
    ...base,
    'GET /api/v1/auth/session': (r) => {
      const res = base['GET /api/v1/auth/session']!(r) as { json: { orgs: { role: string }[] } };
      return { json: { ...res.json, orgs: res.json.orgs.map((o) => ({ ...o, role })) } };
    },
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [], nextCursor: null } }),
    'GET /api/v1/orgs/:org/issues/:issue': () => ({
      json: { ...makeIssue(1), relations: emptyRel, stateHistory: [], attachments: items },
    }),
    'GET /api/v1/orgs/:org/issues/:issue/comments': () => ({ json: { items: [], nextCursor: null } }),
    'DELETE /api/v1/orgs/:org/attachments/:attachment': (r) => {
      if (status === 204) items = items.filter((a) => !r.url.pathname.endsWith(a.id));
      return status === 204 ? { status } : { status, json: { error: 'x', code: 'forbidden' } };
    },
  });
  return api;
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('delete an attachment (LAUN-331)', () => {
  it('a member sees the control on their own file only', async () => {
    setup('member');
    renderApp('/orbit/issue/ORB-1');
    expect(await screen.findByRole('button', { name: 'Delete mine.pdf' })).toBeInTheDocument();
    const area = screen.getByRole('region', { name: 'Attachments' });
    expect(within(area).getByRole('link', { name: 'theirs.pdf' })).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Delete theirs.pdf' })).not.toBeInTheDocument();
  });

  it('an admin sees it on every file; it asks first, Cancel sends nothing, Delete sends and the file leaves the list', async () => {
    const api = setup('admin');
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Delete theirs.pdf' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/theirs\.pdf for good/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Cancel' }));
    expect(api.calls.filter((c) => c.method === 'DELETE')).toHaveLength(0);
    await user.click(screen.getByRole('button', { name: 'Delete theirs.pdf' }));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete file' }));
    await waitFor(() =>
      expect(
        within(screen.getByRole('region', { name: 'Attachments' })).queryByRole('link', {
          name: 'theirs.pdf',
        }),
      ).not.toBeInTheDocument(),
    );
    const dels = api.calls.filter((c) => c.method === 'DELETE');
    expect(dels).toHaveLength(1);
    expect(dels[0]!.url.pathname).toBe('/api/v1/orgs/orbit/attachments/f2');
  });

  it('a 403 shows a message and keeps the dialog open', async () => {
    setup('admin', 403);
    const user = userEvent.setup();
    renderApp('/orbit/issue/ORB-1');
    await user.click(await screen.findByRole('button', { name: 'Delete mine.pdf' }));
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete file' }));
    expect(await screen.findByRole('alert')).toHaveTextContent(/Only the person who added/);
  });
});
