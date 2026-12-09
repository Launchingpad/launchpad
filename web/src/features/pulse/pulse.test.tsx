import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { baseRoutes, mockApi, type Handler } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-296: the Pulse page, the sidebar entry and the settings (server rules: decisions-T87).

const item = (over: Record<string, unknown> = {}) => ({
  id: 'u1',
  kind: 'project',
  projectId: 'p1',
  project: { id: 'p1', name: 'Launch' },
  author: { id: 'a1', username: 'ann', name: 'Ann' },
  health: 'at_risk',
  body: '<b>Late</b>\nsecond line',
  createdAt: '2026-11-18T10:00:00Z',
  reactions: [],
  ...over,
});

const settings = (over: Record<string, unknown> = {}) => ({
  cadence: null,
  effectiveCadence: 'never',
  orgDefault: 'never',
  dueHour: 8,
  sidebar: 'always',
  unseen: 0,
  ...over,
});

function server(feed: (q: URLSearchParams) => unknown, routes: Record<string, Handler> = {}) {
  const calls: string[] = [];
  const seen: string[] = [];
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/pulse': (r) => {
      calls.push(r.url.search);
      return { json: feed(r.url.searchParams) };
    },
    'GET /api/v1/orgs/:org/me/pulse': () => ({ json: settings() }),
    'POST /api/v1/orgs/:org/me/pulse/seen': (r) => {
      seen.push(r.url.pathname);
      return { status: 204 };
    },
    ...routes,
  });
  return { api, calls, seen };
}

describe('Pulse page', () => {
  it('lists an update as plain text with its project and health, asks for for_me first and marks Pulse seen', async () => {
    const { calls, seen } = server(() => ({ items: [item()], nextCursor: null }));
    renderApp('/orbit/pulse');
    expect(await screen.findByText(/second line/)).toBeTruthy();
    // The body is a text node, never HTML.
    expect(screen.getByText(/<b>Late<\/b>/)).toBeTruthy();
    expect(screen.getByText('At risk')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Launch' }).getAttribute('href')).toBe('/orbit/projects/p1');
    expect(calls[0]).toContain('tab=for_me');
    await waitFor(() => expect(seen.length).toBeGreaterThanOrEqual(1));
  });

  it('shows an initiative update with a link to the initiative and no reaction bar', async () => {
    server(() => ({
      items: [
        {
          id: 'iu1',
          kind: 'initiative',
          initiativeId: 'i1',
          initiative: { id: 'i1', name: 'Grow' },
          author: null,
          health: 'on_track',
          body: 'initiative note',
          createdAt: '2026-11-18T10:00:00Z',
          reactions: [],
        },
      ],
      nextCursor: null,
    }));
    renderApp('/orbit/pulse');
    expect(await screen.findByText('initiative note')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Grow' }).getAttribute('href')).toBe('/orbit/initiatives/i1');
    expect(screen.queryByRole('group', { name: 'Update reactions' })).toBeNull();
  });

  it('switches tab, keeps it in the address and pages with the cursor', async () => {
    const { calls } = server((q) =>
      q.get('tab') === 'recent' && !q.get('cursor')
        ? { items: [item({ id: 'u2', body: 'first page' })], nextCursor: 'c1' }
        : q.get('cursor') === 'c1'
          ? { items: [item({ id: 'u3', body: 'second page' })], nextCursor: null }
          : { items: [], nextCursor: null },
    );
    renderApp('/orbit/pulse');
    expect(await screen.findByText('Nothing from your projects yet')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'See recent updates' }).getAttribute('href')).toBe(
      '/orbit/pulse?tab=recent',
    );
    await userEvent.click(screen.getByRole('button', { name: 'Recent' }));
    expect(await screen.findByText('first page')).toBeTruthy();
    expect(calls.some((c) => c.includes('tab=recent'))).toBe(true);
    await userEvent.click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('second page')).toBeTruthy();
    expect(calls.some((c) => c.includes('cursor=c1'))).toBe(true);
  });

  it('shows the empty text of the popular tab', async () => {
    server(() => ({ items: [], nextCursor: null }));
    renderApp('/orbit/pulse?tab=popular');
    expect(await screen.findByText('No popular updates')).toBeTruthy();
  });
});

describe('Pulse in the sidebar', () => {
  const entry = () =>
    within(screen.getByRole('navigation', { name: 'Primary' })).queryByRole('link', { name: /Pulse/ });

  it('always shows the entry for "always"', async () => {
    server(() => ({ items: [], nextCursor: null }));
    renderApp('/orbit/inbox');
    await waitFor(() => expect(entry()).toBeTruthy());
    expect(entry()!.getAttribute('href')).toBe('/orbit/pulse');
  });

  it('shows the entry with a count for "badge" and unseen updates, and hides it without them', async () => {
    server(() => ({ items: [], nextCursor: null }), {
      'GET /api/v1/orgs/:org/me/pulse': () => ({ json: settings({ sidebar: 'badge', unseen: 4 }) }),
    });
    renderApp('/orbit/inbox');
    await waitFor(() => expect(entry()).toBeTruthy());
    expect(screen.getByTestId('pulse-badge').textContent).toContain('4');
  });

  it('hides the entry for "badge" with nothing new, for "never", and when the server refuses', async () => {
    for (const reply of [
      { json: settings({ sidebar: 'badge', unseen: 0 }) },
      { json: settings({ sidebar: 'never', unseen: 9 }) },
      { status: 403, json: { error: 'no', code: 'forbidden' } },
    ]) {
      const { api } = server(() => ({ items: [], nextCursor: null }), {
        'GET /api/v1/orgs/:org/me/pulse': () => reply,
      });
      const { unmount } = renderApp('/orbit/inbox');
      await waitFor(() =>
        expect(
          within(screen.getByRole('navigation', { name: 'Primary' })).getByRole('link', { name: /Inbox/ }),
        ).toBeTruthy(),
      );
      await waitFor(() => expect(api.calls.some((c) => c.url.pathname.endsWith('/me/pulse'))).toBe(true));
      expect(entry()).toBeNull();
      unmount();
    }
  });
});
