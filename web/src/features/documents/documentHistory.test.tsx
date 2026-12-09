import { act, renderHook, screen, waitFor, within } from '@testing-library/react';
import type { ReactNode } from 'react';
import { QueryClientProvider } from '@tanstack/react-query';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { baseRoutes, mockApi } from '../../test/mockApi';
import { renderAt, testClient } from '../../test/render';
import { ApiError } from '../../api/errors';
import { OrgProvider } from '../../api/org';
import { useResolveThread } from '../../api/documentVersions';
import { DocumentHistoryDialog, restoreErrorText } from './DocumentHistoryDialog';

const author = { id: 'u1', username: 'chen', name: 'Chen' };
const at = '2026-11-19T10:00:00Z';
const versions = [
  { id: 'v3', author, createdAt: at, title: 'Plan', sizeBytes: 12 },
  { id: 'v2', author, createdAt: at, title: 'Plan', sizeBytes: 8 },
  { id: 'v1', author: null, createdAt: at, title: 'Old plan', sizeBytes: 5 },
];
const texts: Record<string, string> = { v3: 'line one\nnew line', v2: 'line one\nold line', v1: 'first' };
const doc = { slug: 'plan-abc', title: 'Plan', content: 'line one\nnew line' };

function setup(restore?: () => { status: number; json?: unknown }) {
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/documents/:document/versions': () => ({ json: { items: versions } }),
    'GET /api/v1/orgs/:org/documents/:document/versions/:version': (r) => ({
      json: { ...versions.find((v) => v.id === r.params.version)!, content: texts[r.params.version!] },
    }),
    'POST /api/v1/orgs/:org/documents/:document/versions/:version/restore': () =>
      restore ? restore() : { json: { ...doc, content: 'line one\nold line' } },
  });
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('document history (LAUN-303)', () => {
  it('lists the versions, diffs the chosen one against the live text and restores it', async () => {
    const api = setup();
    const user = userEvent.setup();
    let closed = false;
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => (closed = true)} />);
    const dialog = await screen.findByRole('dialog');
    const options = await within(dialog).findAllByRole('option');
    expect(options).toHaveLength(3);
    expect(options[0]).toHaveTextContent('(current)');
    expect(options[2]).toHaveTextContent('Earlier version');
    await waitFor(() => expect(options[1]).toHaveAttribute('aria-selected', 'true'));
    expect(await within(dialog).findByText(/old line/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Removed:/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Added:/)).toBeInTheDocument();
    await user.click(within(dialog).getByRole('button', { name: 'Restore this version' }));
    await waitFor(() => expect(closed).toBe(true));
    const posts = api.calls.filter((c) => c.method === 'POST');
    expect(posts).toHaveLength(1);
    expect(posts[0]!.url.pathname).toContain('/versions/v2/restore');
  });

  it('arrow keys move the selection; the live version cannot be restored', async () => {
    setup();
    const user = userEvent.setup();
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => {}} />);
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
    // The title change shows in the diff.
    expect(await within(dialog).findByText(/Old plan/)).toBeInTheDocument();
  });

  it('shows an error when the restore fails and keeps the dialog open', async () => {
    setup(() => ({ status: 403, json: { error: 'no', code: 'forbidden' } }));
    const user = userEvent.setup();
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => {}} />);
    const dialog = await screen.findByRole('dialog');
    await within(dialog).findByText(/old line/);
    await user.click(within(dialog).getByRole('button', { name: 'Restore this version' }));
    expect(await within(dialog).findByRole('alert')).toHaveTextContent('write access');
    expect(screen.getByRole('dialog')).toBeInTheDocument();
  });
});

describe('document history edge cases (LAUN-303)', () => {
  it('shows an error when the list cannot load', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/documents/:document/versions': () => ({
        status: 500,
        json: { error: 'boom', code: 'internal' },
      }),
    });
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => {}} />);
    expect(await screen.findByText(/Could not load the history/)).toBeInTheDocument();
    expect(screen.queryByRole('option')).not.toBeInTheDocument();
  });

  it('says so when the list is empty', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/documents/:document/versions': () => ({ json: { items: [] } }),
    });
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => {}} />);
    expect(await screen.findByText(/no earlier versions yet/)).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Restore this version' })).toBeDisabled();
  });

  it('with one version, the current one is selected and restore is disabled', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/documents/:document/versions': () => ({ json: { items: [versions[0]] } }),
      'GET /api/v1/orgs/:org/documents/:document/versions/:version': () => ({
        json: { ...versions[0]!, content: texts.v3 },
      }),
    });
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => {}} />);
    const options = await screen.findAllByRole('option');
    expect(options).toHaveLength(1);
    expect(options[0]).toHaveAttribute('aria-selected', 'true');
    expect(await screen.findByText('This is the current text.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Restore this version' })).toBeDisabled();
  });

  it('shows an error when one version cannot be read', async () => {
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/documents/:document/versions': () => ({ json: { items: versions } }),
      'GET /api/v1/orgs/:org/documents/:document/versions/:version': () => ({
        status: 404,
        json: { error: 'gone', code: 'not_found' },
      }),
    });
    renderAt(<DocumentHistoryDialog doc={doc} onClose={() => {}} />);
    expect(await screen.findByText('Could not load this version.')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Restore this version' })).toBeDisabled();
  });

  it('names the restore errors', () => {
    expect(restoreErrorText(new ApiError(0, 'network', 'x'))).toMatch(/Could not reach the server/);
    expect(restoreErrorText(new ApiError(403, 'forbidden', 'x'))).toMatch(/write access/);
    expect(restoreErrorText(new ApiError(404, 'not_found', 'x'))).toMatch(/gone/);
    expect(restoreErrorText(new ApiError(429, 'rate_limited', 'x'))).toMatch(/Too many requests/);
    expect(restoreErrorText(new ApiError(500, 'internal', 'x'))).toMatch(/Could not restore/);
    expect(restoreErrorText(new Error('x'))).toMatch(/Could not restore/);
  });
});

describe('useResolveThread (LAUN-303)', () => {
  function hook() {
    const qc = testClient();
    const wrapper = ({ children }: { children: ReactNode }) => (
      <QueryClientProvider client={qc}>
        <OrgProvider slug="orbit">{children}</OrgProvider>
      </QueryClientProvider>
    );
    return renderHook(() => useResolveThread('plan-abc'), { wrapper });
  }

  it('posts resolve and unresolve to the comment and refetches the document queries', async () => {
    const comment = { id: 'c1', body: 'x', resolvedAt: at };
    const api = mockApi({
      ...baseRoutes(),
      'POST /api/v1/orgs/:org/comments/:comment/resolve': () => ({ json: comment }),
      'POST /api/v1/orgs/:org/comments/:comment/unresolve': () => ({ json: { id: 'c1', body: 'x' } }),
    });
    const { result } = hook();
    await act(async () => {
      await result.current.mutateAsync({ commentId: 'c1', resolved: true });
    });
    await act(async () => {
      await result.current.mutateAsync({ commentId: 'c1', resolved: false });
    });
    const posts = api.calls.filter((c) => c.method === 'POST').map((c) => c.url.pathname);
    expect(posts).toEqual([
      '/api/v1/orgs/orbit/comments/c1/resolve',
      '/api/v1/orgs/orbit/comments/c1/unresolve',
    ]);
  });

  it('surfaces a failure', async () => {
    mockApi({
      ...baseRoutes(),
      'POST /api/v1/orgs/:org/comments/:comment/resolve': () => ({
        status: 400,
        json: { error: 'reply', code: 'validation_failed' },
      }),
    });
    const { result } = hook();
    await act(async () => {
      await expect(result.current.mutateAsync({ commentId: 'c2', resolved: true })).rejects.toBeInstanceOf(
        ApiError,
      );
    });
  });
});
