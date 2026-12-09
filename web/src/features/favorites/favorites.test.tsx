import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { moveId } from '../../api/favorites';
import type { Favorite } from '../../api/types';
import { baseRoutes, mockApi, projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-252 (decisions-T53-favorites.md): the sidebar section, the star and Alt+F.

const P1 = '01a00000-0000-7000-8000-000000000001';
const fav = (id: string, over: Partial<Favorite>): Favorite => ({
  id,
  kind: 'project',
  targetId: P1,
  name: 'Alpha launch',
  key: null,
  emoji: null,
  createdAt: '2026-11-01T00:00:00Z',
  ...over,
});

/** A server whose favorites are `data.items`; every change is recorded in the returned calls. */
function serve(data: { items: Favorite[] }) {
  const project = projectOf({
    id: P1,
    name: 'Alpha launch',
    description: '',
    content: '',
    contentTruncated: false,
    state: 'started',
    lead: null,
    startDate: null,
    targetDate: null,
    teams: [{ id: 'team1', key: 'ORB', name: 'Orbit' }],
    labels: [],
    version: 1,
    createdAt: '2026-10-01T00:00:00Z',
    updatedAt: '2026-10-01T00:00:00Z',
    startedAt: null,
    completedAt: null,
    canceledAt: null,
    archivedAt: null,
    avatarUrl: null,
    emoji: null,
    issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
  });
  return mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/me/favorites': () => ({ json: { limit: 50, items: data.items } }),
    'POST /api/v1/orgs/:org/me/favorites': (r) => {
      const b = r.body as { kind: 'project' | 'team'; targetId: string };
      const f = fav('f-new', { kind: b.kind, targetId: b.targetId });
      data.items = [...data.items, f];
      return { status: 201, json: f };
    },
    'DELETE /api/v1/orgs/:org/me/favorites/:favorite': (r) => {
      data.items = data.items.filter((f) => f.id !== r.params.favorite);
      return { status: 204 };
    },
    'PUT /api/v1/orgs/:org/me/favorites/order': (r) => {
      const ids = (r.body as { ids: string[] }).ids;
      data.items = ids.map((i) => data.items.find((f) => f.id === i)!);
      return { json: { limit: 50, items: data.items } };
    },
    'GET /api/v1/orgs/:org/projects/:project': () => ({ json: project }),
    'GET /api/v1/orgs/:org/milestones': () => ({ json: { items: [], nextCursor: null } }),
  });
}

afterEach(() => localStorage.clear());

describe('moveId', () => {
  it('moves one id and ignores a move out of range', () => {
    expect(moveId(['a', 'b', 'c'], 0, 2)).toEqual(['b', 'c', 'a']);
    expect(moveId(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b']);
    const same = ['a', 'b'];
    expect(moveId(same, 0, 0)).toBe(same);
    expect(moveId(same, 0, 5)).toBe(same);
    expect(moveId(same, -1, 0)).toBe(same);
  });
});

describe('Favorites in the sidebar', () => {
  it('has no section while there is no favorite', async () => {
    serve({ items: [] });
    renderApp('/orbit/issues');
    await screen.findByRole('navigation', { name: 'Primary' });
    await screen.findByRole('link', { name: /^ORB\s+Orbit$/ });
    expect(screen.queryByRole('region', { name: 'Favorites' })).toBeNull();
  });

  it('lists the favorites in order above the teams, and opens them', async () => {
    serve({
      items: [fav('f1', { kind: 'team', targetId: 'team1', name: 'Orbit', key: 'ORB' }), fav('f2', {})],
    });
    renderApp('/orbit/issues');
    const region = await screen.findByRole('region', { name: 'Favorites' });
    const links = within(region).getAllByRole('link');
    expect(links.map((l) => l.getAttribute('href'))).toEqual(['/orbit/team/ORB', `/orbit/projects/${P1}`]);
    const nav = screen.getByRole('navigation', { name: 'Primary' });
    expect(
      region.compareDocumentPosition(within(nav).getByText('Teams')) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it('removes a favorite with the X', async () => {
    const data = { items: [fav('f2', {})] };
    const api = serve(data);
    renderApp('/orbit/issues');
    const region = await screen.findByRole('region', { name: 'Favorites' });
    await userEvent.click(within(region).getByRole('button', { name: 'Remove Alpha launch from favorites' }));
    await waitFor(() => expect(screen.queryByRole('region', { name: 'Favorites' })).toBeNull());
    expect(api.calls.some((c) => c.method === 'DELETE' && c.url.pathname.endsWith('/me/favorites/f2'))).toBe(
      true,
    );
  });

  it('reorders with the keyboard and sends the new order', async () => {
    const data = {
      items: [fav('f1', { name: 'One', targetId: 'p1' }), fav('f2', { name: 'Two', targetId: 'p2' })],
    };
    const api = serve(data);
    renderApp('/orbit/issues');
    const region = await screen.findByRole('region', { name: 'Favorites' });
    const two = within(region).getByRole('link', { name: 'Two' });
    fireEvent.keyDown(two, { key: 'ArrowUp', altKey: true, shiftKey: true });
    await waitFor(() => {
      const put = api.calls.find((c) => c.method === 'PUT' && c.url.pathname.endsWith('/me/favorites/order'));
      expect(put?.body).toEqual({ ids: ['f2', 'f1'] });
    });
    await waitFor(() =>
      expect(
        within(screen.getByRole('region', { name: 'Favorites' }))
          .getAllByRole('link')
          .map((l) => l.getAttribute('href')),
      ).toEqual(['/orbit/projects/p2', '/orbit/projects/p1']),
    );
    expect(within(screen.getByRole('region', { name: 'Favorites' })).getByRole('status')).toHaveTextContent(
      'Moved Two to position 1 of 2',
    );
  });
});

describe('The favorite star', () => {
  it('adds and removes the project from the page header', async () => {
    const data = { items: [] as Favorite[] };
    const api = serve(data);
    renderApp(`/orbit/projects/${P1}`);
    const star = await screen.findByRole('button', { name: 'Favorite Alpha launch' });
    expect(star).toHaveAttribute('aria-pressed', 'false');
    await userEvent.click(star);
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Favorite Alpha launch' })).toHaveAttribute(
        'aria-pressed',
        'true',
      ),
    );
    expect(
      api.calls.find((c) => c.method === 'POST' && c.url.pathname.endsWith('/me/favorites'))?.body,
    ).toEqual({
      kind: 'project',
      targetId: P1,
    });
    await userEvent.click(screen.getByRole('button', { name: 'Favorite Alpha launch' }));
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Favorite Alpha launch' })).toHaveAttribute(
        'aria-pressed',
        'false',
      ),
    );
  });

  it('toggles with Alt+F', async () => {
    serve({ items: [] });
    renderApp(`/orbit/projects/${P1}`);
    await screen.findByRole('button', { name: 'Favorite Alpha launch' });
    fireEvent.keyDown(document.body, { key: 'ƒ', code: 'KeyF', altKey: true });
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Favorite Alpha launch' })).toHaveAttribute(
        'aria-pressed',
        'true',
      ),
    );
  });

  it('ignores Alt+F in a text field, and does not stop the key', async () => {
    const api = serve({ items: [] });
    renderApp(`/orbit/projects/${P1}`);
    await screen.findByRole('button', { name: 'Favorite Alpha launch' });
    const input = document.createElement('input');
    document.body.appendChild(input);
    input.focus();
    const ev = new KeyboardEvent('keydown', {
      key: 'ƒ',
      code: 'KeyF',
      altKey: true,
      bubbles: true,
      cancelable: true,
    });
    input.dispatchEvent(ev);
    input.remove();
    expect(ev.defaultPrevented).toBe(false);
    expect(api.calls.some((c) => c.method === 'POST' && c.url.pathname.endsWith('/me/favorites'))).toBe(
      false,
    );
  });

  it('ignores a held Alt+F and Alt+Shift+F', async () => {
    const api = serve({ items: [] });
    renderApp(`/orbit/projects/${P1}`);
    await screen.findByRole('button', { name: 'Favorite Alpha launch' });
    fireEvent.keyDown(document.body, { code: 'KeyF', altKey: true, repeat: true });
    fireEvent.keyDown(document.body, { code: 'KeyF', altKey: true, shiftKey: true });
    expect(api.calls.some((c) => c.method === 'POST')).toBe(false);
  });

  it('sends one change while one is in flight', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const data = { items: [] as Favorite[] };
    const api = serve(data);
    renderApp(`/orbit/projects/${P1}`);
    await screen.findByRole('button', { name: 'Favorite Alpha launch' });
    // Hold the POST open.
    const inner = (globalThis.fetch as unknown as (...a: unknown[]) => Promise<Response>).bind(globalThis);
    vi.stubGlobal('fetch', async (input: Request | string, init?: RequestInit) => {
      const req = input instanceof Request ? input : new Request(input, init);
      if (req.method === 'POST' && req.url.endsWith('/me/favorites')) await gate;
      return inner(input, init);
    });
    fireEvent.keyDown(document.body, { code: 'KeyF', altKey: true });
    await waitFor(() => expect(screen.getByRole('button', { name: 'Favorite Alpha launch' })).toBeDisabled());
    fireEvent.keyDown(document.body, { code: 'KeyF', altKey: true });
    release();
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Favorite Alpha launch' })).toHaveAttribute(
        'aria-pressed',
        'true',
      ),
    );
    expect(
      api.calls.filter((c) => c.method === 'POST' && c.url.pathname.endsWith('/me/favorites')).length,
    ).toBe(1);
  });

  it('is on a team page, for the team', async () => {
    serve({ items: [] });
    renderApp('/orbit/team/ORB');
    expect(await screen.findByRole('button', { name: 'Favorite Orbit' })).toBeInTheDocument();
  });
});

describe('Open favorite in the palette', () => {
  it('lists the favorites', async () => {
    serve({ items: [fav('f2', {})] });
    renderApp('/orbit/issues');
    await screen.findByRole('region', { name: 'Favorites' });
    await userEvent.keyboard('{Meta>}k{/Meta}');
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('Open favorite')).toBeInTheDocument();
    expect(within(dialog).getByText('Alpha launch')).toBeInTheDocument();
  });
});
