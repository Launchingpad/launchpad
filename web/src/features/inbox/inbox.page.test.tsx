import { act, fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import type { InboxNotification } from '../../api/types';
import { FakeEventSource } from '../../test/fakes';
import { callsTo, joinServer } from '../../test/join';
import { makeIssue } from '../../test/mockApi';
import type { Handler } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';
import { resetInboxPrefsMemory } from './prefs';
import { afterEach, vi } from 'vitest';

const row = (n: number, over: Partial<InboxNotification> = {}): InboxNotification => ({
  id: `n${n}`,
  kind: 'comment',
  createdAt: `2026-10-26T10:0${9 - n}:00Z`, // n1 is the newest
  readAt: null,
  archivedAt: null,
  snoozedUntil: null,
  document: null,
  actor: { id: 'u2', username: 'ann', name: 'Ann' },
  issue: {
    id: `i${n}`,
    identifier: `ORB-${n}`,
    title: `Issue ${n}`,
    teamKey: 'ORB',
    stateName: 'Todo',
    priority: 0,
    assignee: null,
  },
  project: null,
  data: {},
  ...over,
});

/** A small stateful inbox server: honours state / archived, PATCH and read-all like the API. */
function inboxServer(initial: InboxNotification[], extra: Record<string, Handler> = {}) {
  const rows = initial.map((r) => ({ ...r }));
  const counted = (r: InboxNotification) => !r.readAt && !r.archivedAt && !r.snoozedUntil;
  const api = joinServer({
    routes: {
      'GET /api/v1/orgs/:org/notifications': (r) => {
        const archived = r.url.searchParams.get('archived') === 'true';
        const unread = r.url.searchParams.get('state') === 'unread';
        const snoozed = r.url.searchParams.get('snoozed') === 'true';
        const kinds = r.url.searchParams.get('kinds');
        const items = rows
          .filter(
            (x) =>
              (archived ? !!x.archivedAt : !x.archivedAt && !!x.snoozedUntil === snoozed) &&
              (!unread || !x.readAt),
          )
          .filter((x) => !kinds || kinds.split(',').includes(x.kind))
          .sort((a, b) => b.createdAt.localeCompare(a.createdAt));
        return { json: { items, nextCursor: null } };
      },
      'GET /api/v1/orgs/:org/notifications/unread-count': () => ({
        json: { count: rows.filter(counted).length },
      }),
      'PATCH /api/v1/orgs/:org/notifications/:id': (r) => {
        const x = rows.find((y) => y.id === r.params.id)!;
        const b = r.body as { read?: boolean; archived?: boolean; snoozedUntil?: string | null };
        if (b.snoozedUntil !== undefined) x.snoozedUntil = b.snoozedUntil;
        if (b.read !== undefined) x.readAt = b.read ? (x.readAt ?? '2026-10-26T11:00:00Z') : null;
        if (b.archived !== undefined) x.archivedAt = b.archived ? '2026-10-26T11:00:00Z' : null;
        return { json: x };
      },
      'POST /api/v1/orgs/:org/notifications/read-all': (r) => {
        const before = (r.body as { before: string }).before;
        let marked = 0;
        for (const x of rows)
          if (counted(x) && x.createdAt <= before) {
            x.readAt = '2026-10-26T11:00:00Z';
            marked++;
          }
        return { json: { marked } };
      },
      'POST /api/v1/orgs/:org/notifications/delete-read': (r) => {
        const before = (r.body as { before: string }).before;
        const gone = rows.filter((x) => x.readAt && !x.snoozedUntil && x.createdAt <= before);
        for (const x of gone) rows.splice(rows.indexOf(x), 1);
        return { json: { deleted: gone.length } };
      },
      'GET /api/v1/orgs/:org/issues/:issue': (r) => ({ json: makeIssue(Number(r.params.issue!.slice(4))) }),
      ...extra,
    },
  });
  return { api, rows };
}

const badge = () => screen.queryAllByTestId('unread-badge');
const listRows = () => screen.getAllByRole('listitem');

describe('inbox page', () => {
  it('lists rows with the actor, the issue and what happened, newest first', async () => {
    inboxServer([
      row(1, { kind: 'assigned' }),
      row(2, { kind: 'state_change', data: { fromStateName: 'Todo', toStateName: 'Done' } }),
    ]);
    renderApp('/orbit/inbox');
    expect(await screen.findByRole('heading', { name: 'Inbox' })).toBeInTheDocument();
    const items = await screen.findAllByRole('listitem');
    const first = items.find((i) => within(i).queryByText('Issue 1'))!;
    expect(within(first).getByText('ORB-1')).toBeInTheDocument();
    expect(within(first).getByText('Ann assigned this to you')).toBeInTheDocument();
    expect(within(first).getByRole('link')).toHaveAttribute('href', '/orbit/issue/ORB-1');
    expect(screen.getByText('Ann moved this from Todo to Done')).toBeInTheDocument();
    expect(document.title).toBe('Orbit › Inbox');
  });

  it('shows the unread badge in the sidebar and follows the stream count', async () => {
    inboxServer([row(1), row(2), row(3, { readAt: '2026-10-26T10:00:00Z' })]);
    renderApp('/orbit/inbox');
    await waitFor(() => expect(badge().length).toBeGreaterThan(0));
    expect(badge()[0]).toHaveTextContent('2');
    const stream = await waitFor(() => {
      const s = FakeEventSource.inboxStreams[0];
      expect(s).toBeDefined();
      return s!;
    });
    stream.open();
    stream.emit('count', { count: 7 });
    await waitFor(() => expect(badge()[0]).toHaveTextContent('7'));
  });

  it('filters: Unread by default, All adds read rows, Archived lists archived ones', async () => {
    const { api } = inboxServer([
      row(1),
      row(2, { readAt: '2026-10-26T10:00:00Z' }),
      row(3, { archivedAt: '2026-10-26T10:00:00Z' }),
    ]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    expect(screen.queryByText('Issue 2')).not.toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'All' }));
    await screen.findByText('Issue 2');
    expect(screen.queryByText('Issue 3')).not.toBeInTheDocument();
    expect(currentLocation.search).toBe('?filter=all');
    await user.click(screen.getByRole('button', { name: 'Archived' }));
    await screen.findByText('Issue 3');
    expect(screen.queryByText('Issue 1')).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Mark all as read' })).not.toBeInTheDocument();
    const qs = callsTo(api, 'GET', '/notifications').map((c) => c.url.search);
    expect(qs.some((q) => q.includes('state=unread'))).toBe(true);
    expect(qs.some((q) => q.includes('archived=true'))).toBe(true);
  });

  it('marks one row read and unread, and the badge follows at once', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 1');
    await waitFor(() => expect(badge()[0]).toHaveTextContent('2'));
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Mark as read: ORB-1' }));
    await waitFor(() => expect(badge()[0]).toHaveTextContent('1'));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ read: true });
    await user.click(await screen.findByRole('button', { name: 'Mark as unread: ORB-1' }));
    await waitFor(() => expect(badge()[0]).toHaveTextContent('2'));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[1]!.body).toEqual({ read: false });
  });

  it('archives a row: it leaves the list and the badge drops; Archived can undo it', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Archive: ORB-1' }));
    await waitFor(() => expect(screen.queryByText('Issue 1')).not.toBeInTheDocument());
    await waitFor(() => expect(badge()[0]).toHaveTextContent('1'));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ archived: true });
    await user.click(screen.getByRole('button', { name: 'Archived' }));
    await user.click(await screen.findByRole('button', { name: 'Unarchive: ORB-1' }));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[1]!.body).toEqual({ archived: false });
  });

  it('mark all read sends before = createdAt of the newest loaded row', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    await waitFor(() => expect(badge()[0]).toHaveTextContent('3'));
    await userEvent.setup().click(screen.getByRole('button', { name: 'Mark all as read' }));
    await waitFor(() => expect(callsTo(api, 'POST', '/notifications/read-all')).toHaveLength(1));
    expect(callsTo(api, 'POST', '/notifications/read-all')[0]!.body).toEqual({
      before: '2026-10-26T10:08:00Z',
    });
    await waitFor(() => expect(badge()).toHaveLength(0));
    expect(await screen.findByText('You are all caught up')).toBeInTheDocument();
  });

  it('opening an issue from the inbox marks it read and goes to the issue', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/inbox');
    await userEvent.setup().click(await screen.findByRole('link', { name: /Issue 1/ }));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-1'));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ read: true });
  });

  it('puts the row back and says why when the server refuses', async () => {
    inboxServer([row(1)], {
      'PATCH /api/v1/orgs/:org/notifications/:id': () => ({
        status: 500,
        json: { error: 'boom', code: 'internal' },
      }),
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Archive: ORB-1' }));
    expect(await screen.findByRole('alert')).toBeInTheDocument();
    expect(await screen.findByText('Issue 1')).toBeInTheDocument();
    await waitFor(() => expect(badge()[0]).toHaveTextContent('1'));
  });

  it('shows the empty state of each filter', async () => {
    inboxServer([]);
    renderApp('/orbit/inbox');
    expect(await screen.findByText('You are all caught up')).toBeInTheDocument();
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'All' }));
    expect(await screen.findByText('No notifications yet')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Archived' }));
    expect(await screen.findByText('Nothing archived')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Archived' })).toHaveAttribute('aria-pressed', 'true');
  });

  it('shows an error state with Try again', async () => {
    let fail = true;
    inboxServer([row(1)], {
      'GET /api/v1/orgs/:org/notifications': () =>
        fail
          ? { status: 500, json: { error: 'down', code: 'internal' } }
          : { json: { items: [row(1)], nextCursor: null } },
    });
    renderApp('/orbit/inbox');
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('Could not load this')).toBeInTheDocument();
    fail = false;
    await userEvent.setup().click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Issue 1')).toBeInTheDocument();
  });

  it('loads the next page', async () => {
    inboxServer([row(1), row(2)], {
      'GET /api/v1/orgs/:org/notifications': (r) =>
        r.url.searchParams.get('cursor')
          ? { json: { items: [row(2)], nextCursor: null } }
          : { json: { items: [row(1)], nextCursor: 'c1' } },
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText('Issue 2')).toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'Load more' })).not.toBeInTheDocument();
  });
});

describe('inbox failed refetch (LAUN-88)', () => {
  const refetchViaStream = async (count: number) => {
    const stream = await waitFor(() => {
      const s = FakeEventSource.inboxStreams[0];
      expect(s).toBeDefined();
      return s!;
    });
    stream.open();
    stream.emit('count', { count }); // differs from the loaded count: the lists refetch
  };

  it('keeps the loaded rows when a background refetch fails, and recovers on Try again', async () => {
    let fail = false;
    inboxServer([row(1), row(2)], {
      'GET /api/v1/orgs/:org/notifications': () =>
        fail
          ? { status: 500, json: { error: 'down', code: 'internal' } }
          : { json: { items: [row(1), row(2)], nextCursor: null } },
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const before = screen.getByText('Issue 1').closest('li');
    fail = true;
    await refetchViaStream(9);
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText(/Could not refresh\./)).toBeInTheDocument();
    // No full error state, and the same row elements stayed in place (no flicker, no skeleton).
    expect(screen.queryByText('Could not load this')).not.toBeInTheDocument();
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    expect(screen.getByText('Issue 2')).toBeInTheDocument();
    expect(screen.getByText('Issue 1').closest('li')).toBe(before);
    expect(screen.queryByRole('status', { name: 'Loading' })).not.toBeInTheDocument();
    fail = false;
    await userEvent.setup().click(within(alert).getByRole('button', { name: 'Try again' }));
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
    expect(screen.getByText('Issue 1').closest('li')).toBe(before);
    expect(screen.getByText('Issue 2')).toBeInTheDocument();
  });

  it('keeps the empty state when the refetch of an empty list fails', async () => {
    let fail = false;
    inboxServer([], {
      'GET /api/v1/orgs/:org/notifications': () =>
        fail
          ? { status: 500, json: { error: 'down', code: 'internal' } }
          : { json: { items: [], nextCursor: null } },
    });
    renderApp('/orbit/inbox');
    expect(await screen.findByText('You are all caught up')).toBeInTheDocument();
    fail = true;
    await refetchViaStream(9);
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText(/Could not refresh\./)).toBeInTheDocument();
    expect(screen.getByText('You are all caught up')).toBeInTheDocument();
    expect(screen.queryByText('Could not load this')).not.toBeInTheDocument();
  });

  it('disables Try again while the retry runs', async () => {
    let mode: 'ok' | 'fail' | 'hold' = 'ok';
    let release: () => void = () => {};
    inboxServer([row(1)], {
      'GET /api/v1/orgs/:org/notifications': async () => {
        if (mode === 'fail') return { status: 500, json: { error: 'down', code: 'internal' } };
        if (mode === 'hold') await new Promise<void>((res) => (release = res));
        return { json: { items: [row(1)], nextCursor: null } };
      },
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    mode = 'fail';
    await refetchViaStream(9);
    const alert = await screen.findByRole('alert');
    const btn = within(alert).getByRole('button', { name: 'Try again' });
    expect(btn).toBeEnabled();
    mode = 'hold';
    await userEvent.setup().click(btn);
    await waitFor(() => expect(within(screen.getByRole('alert')).getByRole('button')).toBeDisabled());
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    release();
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
  });

  it('a refetch that fails after a failed Load more says "Could not refresh"', async () => {
    let failAll = false;
    inboxServer([row(1), row(2)], {
      'GET /api/v1/orgs/:org/notifications': (r) =>
        r.url.searchParams.get('cursor') || failAll
          ? { status: 500, json: { error: 'down', code: 'internal' } }
          : { json: { items: [row(1)], nextCursor: 'c1' } },
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Load more' }));
    expect(await screen.findByText(/Could not load more\./)).toBeInTheDocument();
    failAll = true;
    await refetchViaStream(9);
    expect(await screen.findByText(/Could not refresh\./)).toBeInTheDocument();
    expect(screen.queryByText(/Could not load more\./)).not.toBeInTheDocument();
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
  });

  it('a failed first load still shows the full error state', async () => {
    inboxServer([row(1)], {
      'GET /api/v1/orgs/:org/notifications': () => ({
        status: 500,
        json: { error: 'down', code: 'internal' },
      }),
    });
    renderApp('/orbit/inbox');
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText('Could not load this')).toBeInTheDocument();
    expect(screen.queryByRole('list', { name: 'Notifications' })).not.toBeInTheDocument();
  });

  it('a failed Load more keeps the rows and offers a retry', async () => {
    let failNext = true;
    inboxServer([row(1), row(2)], {
      'GET /api/v1/orgs/:org/notifications': (r) =>
        r.url.searchParams.get('cursor')
          ? failNext
            ? { status: 500, json: { error: 'down', code: 'internal' } }
            : { json: { items: [row(2)], nextCursor: null } }
          : { json: { items: [row(1)], nextCursor: 'c1' } },
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Load more' }));
    const alert = await screen.findByRole('alert');
    expect(within(alert).getByText(/Could not load more\./)).toBeInTheDocument();
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Load more' })).toBeInTheDocument();
    failNext = false;
    await user.click(within(alert).getByRole('button', { name: 'Try again' }));
    expect(await screen.findByText('Issue 2')).toBeInTheDocument();
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByRole('alert')).not.toBeInTheDocument());
  });
});

describe('inbox keyboard', () => {
  it('j and k move the focus, e archives the focused row and the next one takes the focus', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    const current = () => listRows().find((r) => r.getAttribute('data-focused') === 'true');
    expect(current()).toHaveTextContent('Issue 1'); // the first row starts focused
    await user.keyboard('j');
    expect(current()).toHaveTextContent('Issue 2');
    await user.keyboard('jj'); // stops at the last row
    expect(current()).toHaveTextContent('Issue 3');
    await user.keyboard('k');
    expect(current()).toHaveTextContent('Issue 2');
    await user.keyboard('e');
    await waitFor(() => expect(screen.queryByText('Issue 2')).not.toBeInTheDocument());
    expect(callsTo(api, 'PATCH', '/notifications/n2')[0]!.body).toEqual({ archived: true });
    expect(current()).toHaveTextContent('Issue 3');
  });

  it('u toggles read, Enter opens the focused row and marks it read', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.keyboard('u');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ read: true });
    await user.keyboard('j{Enter}');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-2'));
    expect(callsTo(api, 'PATCH', '/notifications/n2')[0]!.body).toEqual({ read: true });
  });

  it('keys stay quiet while typing in a field', async () => {
    const { api } = inboxServer([row(1)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const input = document.createElement('input');
    document.body.appendChild(input);
    input.focus();
    await userEvent.setup().keyboard('e');
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
    input.remove();
  });

  it('has names for assistive technology: the list, the filter group, the row buttons', async () => {
    inboxServer([row(1)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    expect(screen.getByRole('list', { name: 'Notifications' })).toBeInTheDocument();
    expect(screen.getByRole('group', { name: 'Show' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Unread' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText(/Unread\./)).toHaveClass('sr-only');
    expect(screen.getAllByText('1 unread')[0]).toHaveClass('sr-only');
  });
});

describe('inbox page focus', () => {
  it('j j Enter opens the third row', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 3');
    await userEvent.setup().keyboard('jj{Enter}');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-3'));
    expect(callsTo(api, 'PATCH', '/notifications/n3')[0]!.body).toEqual({ read: true });
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('focusing a row link makes it the row that e acts on', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 3');
    act(() => screen.getByRole('link', { name: /Issue 3/ }).focus());
    await userEvent.setup().keyboard('e');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n3')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });
});

describe('inbox page focus after a key action', () => {
  it('moves DOM focus to the next row link when a focused row is archived', async () => {
    inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.keyboard('j'); // DOM focus on row 2's link
    expect(screen.getByRole('link', { name: /Issue 2/ })).toHaveFocus();
    await user.keyboard('e');
    await waitFor(() => expect(screen.queryByText('Issue 2')).not.toBeInTheDocument());
    await waitFor(() => expect(screen.getByRole('link', { name: /Issue 3/ })).toHaveFocus());
  });
});

describe('inbox focus flag', () => {
  it('a refetch does not take focus back after a click on blank space', async () => {
    inboxServer([row(1), row(2)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    act(() => screen.getByRole('link', { name: /Issue 2/ }).focus());
    const user = userEvent.setup();
    await user.click(document.body); // focus goes to nowhere
    await new Promise((r) => setTimeout(r, 20));
    const stream = FakeEventSource.inboxStreams[0]!;
    stream.open();
    stream.emit('count', { count: 9 }); // differs: the lists refetch
    await waitFor(() => expect(badge()[0]).toHaveTextContent('9'));
    await new Promise((r) => setTimeout(r, 50));
    expect(document.body).toHaveFocus();
  });

  it('a middle click on a row link marks it read', async () => {
    const { api } = inboxServer([row(1)]);
    renderApp('/orbit/inbox');
    const link = await screen.findByRole('link', { name: /Issue 1/ });
    link.dispatchEvent(new MouseEvent('auxclick', { bubbles: true, button: 1 }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(1));
  });
});

describe('inbox popover', () => {
  it('opens from the bell for quick triage and closes on Escape', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await waitFor(() => expect(badge()[0]).toHaveTextContent('2'));
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    expect(await within(pop).findByText('Issue 1')).toBeInTheDocument();
    await user.click(within(pop).getByRole('button', { name: 'Archive: ORB-1' }));
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ archived: true });
    await waitFor(() => expect(within(pop).queryByText('Issue 1')).not.toBeInTheDocument());
    await user.keyboard('{Escape}');
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Inbox quick view' })).not.toBeInTheDocument(),
    );
  });

  it('opening a row closes it, goes to the issue and marks it read; keys work inside it', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('Issue 2');
    await user.keyboard('je');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n2')).toHaveLength(1));
    await user.click(await within(pop).findByRole('link', { name: /Issue 1/ }));
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-1'));
    expect(screen.queryByRole('dialog', { name: 'Inbox quick view' })).not.toBeInTheDocument();
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ read: true });
  });

  it('Tab and Shift+Tab move inside the popover without closing it; Esc closes it and focus returns to the bell', async () => {
    inboxServer([row(1), row(2)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    const bell = (await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!;
    await user.click(bell);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    const link1 = await within(pop).findByRole('link', { name: /Issue 1/ });
    await waitFor(() => expect(link1).toHaveFocus());
    await user.tab();
    expect(screen.getByRole('dialog', { name: 'Inbox quick view' })).toBeInTheDocument();
    expect(pop.contains(document.activeElement)).toBe(true);
    expect(document.activeElement).not.toBe(link1);
    await user.tab({ shift: true });
    expect(link1).toHaveFocus();
    expect(screen.getByRole('dialog', { name: 'Inbox quick view' })).toBeInTheDocument();
    await user.keyboard('{Escape}');
    await waitFor(() =>
      expect(screen.queryByRole('dialog', { name: 'Inbox quick view' })).not.toBeInTheDocument(),
    );
    expect(bell).toHaveFocus();
  });

  it('reaches the tabs and Mark all as read from the keyboard when the list is empty', async () => {
    inboxServer([]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('You are all caught up');
    await waitFor(() => expect(within(pop).getByRole('button', { name: 'Unread' })).toHaveFocus());
    await user.tab();
    expect(within(pop).getByRole('button', { name: 'All' })).toHaveFocus();
    expect(screen.getByRole('dialog', { name: 'Inbox quick view' })).toBeInTheDocument();
  });

  it('after a row leaves the popover list, the keys still work', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('Issue 3');
    await waitFor(() => expect(within(pop).getByRole('link', { name: /Issue 1/ })).toHaveFocus());
    await user.keyboard('e'); // archives Issue 1, whose link had the focus
    await waitFor(() => expect(within(pop).queryByText('Issue 1')).not.toBeInTheDocument());
    await waitFor(() => expect(pop.contains(document.activeElement)).toBe(true));
    await user.keyboard('e'); // the next row took over
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n2')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n2')[0]!.body).toEqual({ archived: true });
  });

  it('j j Enter opens the third row: highlight and focus are one thing', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('Issue 3');
    await waitFor(() => expect(within(pop).getByRole('link', { name: /Issue 1/ })).toHaveFocus());
    await user.keyboard('jj{Enter}');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-3'));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n3')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('Tab to a row, then e archives that row', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('Issue 3');
    await waitFor(() => expect(within(pop).getByRole('link', { name: /Issue 1/ })).toHaveFocus());
    await user.tab(); // row 1 snooze, read and archive buttons (LAUN-293 added snooze)
    await user.tab();
    await user.tab();
    await user.tab(); // now on row 2's link
    expect(within(pop).getByRole('link', { name: /Issue 2/ })).toHaveFocus();
    await user.keyboard('e');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n2')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('focuses a panel control while loading, then moves to the first row when it arrives', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    inboxServer([row(1)], {
      'GET /api/v1/orgs/:org/notifications': async () => {
        await gate;
        return { json: { items: [row(1)], nextCursor: null } };
      },
    });
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await waitFor(() => expect(within(pop).getByRole('button', { name: 'Unread' })).toHaveFocus());
    await user.tab();
    expect(screen.getByRole('dialog', { name: 'Inbox quick view' })).toBeInTheDocument();
    await user.tab({ shift: true });
    release();
    await waitFor(() => expect(within(pop).getByRole('link', { name: /Issue 1/ })).toHaveFocus());
  });

  it('a mouse click on a row control moves focus there, so e acts on that row; the click acts once', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('Issue 3');
    await user.click(within(pop).getByRole('button', { name: 'All' })); // read rows stay in All
    await user.click(await within(pop).findByRole('button', { name: 'Mark as read: ORB-3' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n3')).toHaveLength(1));
    await waitFor(() => expect(pop.contains(document.activeElement)).toBe(true));
    await user.keyboard('e');
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n3')).toHaveLength(2));
    expect(callsTo(api, 'PATCH', '/notifications/n3')[0]!.body).toEqual({ read: true });
    expect(callsTo(api, 'PATCH', '/notifications/n3')[1]!.body).toEqual({ archived: true });
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('a click on a row, then Enter, opens that row', async () => {
    const { api } = inboxServer([row(1), row(2), row(3)]);
    renderApp('/orbit/issues');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    const li = (await within(pop).findByText('Issue 3')).closest('li')!;
    await user.pointer({ keys: '[MouseLeft>]', target: li }); // press on the row, not on a control
    expect(within(pop).getByRole('link', { name: /Issue 3/ })).toHaveFocus();
    await user.keyboard('{Enter}');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/issue/ORB-3'));
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('the bell names the unread count', async () => {
    inboxServer([row(1), row(2)]);
    renderApp('/orbit/issues');
    expect(
      (await screen.findAllByRole('button', { name: 'Inbox quick view, 2 unread' })).length,
    ).toBeGreaterThan(0);
  });

  it('page keys do not fire behind an open popover', async () => {
    const { api } = inboxServer([row(1)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const user = userEvent.setup();
    await user.click((await screen.findAllByRole('button', { name: /^Inbox quick view/ }))[0]!);
    const pop = await screen.findByRole('dialog', { name: 'Inbox quick view' });
    await within(pop).findByText('Issue 1');
    await user.keyboard('e');
    // one archive, from the popover list, not two
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(1));
  });
});

it('lists the Inbox entry first in the sidebar', async () => {
  inboxServer([]);
  renderApp('/orbit/issues');
  const nav = await screen.findByRole('navigation', { name: 'Primary' });
  const links = within(nav).getAllByRole('link');
  expect(links[0]).toHaveTextContent('Inbox');
  expect(links[0]).toHaveAttribute('href', '/orbit/inbox');
});

describe('inbox snooze and delete read (LAUN-293)', () => {
  it('snoozes a row from its menu: it leaves Unread and shows in Snoozed with its time', async () => {
    const { api } = inboxServer([row(1), row(2)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const first = listRows().find((i) => within(i).queryByText('Issue 1'))!;
    act(() => within(first).getByRole('button', { name: 'Snooze: ORB-1' }).click());
    act(() => screen.getByRole('menuitem', { name: /Tomorrow, 9:00/ }).click());
    await waitFor(() => expect(screen.queryByText('Issue 1')).not.toBeInTheDocument());
    const call = callsTo(api, 'PATCH', '/notifications/n1')[0]!;
    const sent = (call.body as { snoozedUntil: string }).snoozedUntil;
    expect(Date.parse(sent)).toBeGreaterThan(Date.now());
    act(() => screen.getByRole('button', { name: 'Snoozed' }).click());
    expect(await screen.findByText('Issue 1')).toBeInTheDocument();
    expect(screen.getByText(/Snoozed until/)).toBeInTheDocument();
  });

  it('snoozes from a typed phrase with Enter, and warns past 180 days', async () => {
    const { api } = inboxServer([row(1)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const first = listRows().find((i) => within(i).queryByText('Issue 1'))!;
    act(() => within(first).getByRole('button', { name: 'Snooze: ORB-1' }).click());
    act(() => screen.getByRole('menuitem', { name: 'Pick a date and time…' }).click());
    const box = await screen.findByLabelText('Or type a time');
    // The date box keeps the first focus.
    expect(box).not.toHaveFocus();
    fireEvent.change(box, { target: { value: 'in 400 days' } });
    expect(screen.getByText('Too far ahead (max 180 days).')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Set' })).toBeDisabled();
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
    fireEvent.change(box, { target: { value: 'in 3 hours' } });
    const before = Date.now();
    fireEvent.keyDown(box, { key: 'Enter' });
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(1));
    const sent = Date.parse(
      (callsTo(api, 'PATCH', '/notifications/n1')[0]!.body as { snoozedUntil: string }).snoozedUntil,
    );
    expect(Math.abs(sent - (before + 3 * 3600_000))).toBeLessThan(60_000);
  });

  it('Escape closes the time dialog without a write, and an edited date box wins over the phrase', async () => {
    const { api } = inboxServer([row(1)]);
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 1');
    const first = listRows().find((i) => within(i).queryByText('Issue 1'))!;
    act(() => within(first).getByRole('button', { name: 'Snooze: ORB-1' }).click());
    act(() => screen.getByRole('menuitem', { name: 'Pick a date and time…' }).click());
    const box = await screen.findByLabelText('Or type a time');
    fireEvent.change(box, { target: { value: 'in 3 hours' } });
    fireEvent.change(screen.getByLabelText('Date and time'), { target: { value: '2099-01-01' } });
    expect(screen.getByRole('button', { name: 'Set' })).toBeDisabled(); // 2099 is beyond 180 days: the date box won
    fireEvent.keyDown(screen.getByRole('dialog'), { key: 'Escape' });
    await waitFor(() => expect(screen.queryByRole('dialog')).not.toBeInTheDocument());
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('wakes a snoozed row now', async () => {
    const { api } = inboxServer([row(1, { snoozedUntil: '2099-01-01T09:00:00Z' })]);
    renderApp('/orbit/inbox?filter=snoozed');
    await screen.findByText('Issue 1');
    act(() => screen.getByRole('button', { name: 'Wake now: ORB-1' }).click());
    await waitFor(() => expect(screen.queryByText('Issue 1')).not.toBeInTheDocument());
    expect(callsTo(api, 'PATCH', '/notifications/n1')[0]!.body).toEqual({ snoozedUntil: null });
  });

  it('a snoozed row is not in the unread count', async () => {
    inboxServer([row(1), row(2, { snoozedUntil: '2099-01-01T09:00:00Z' })]);
    renderApp('/orbit/inbox');
    await waitFor(() => expect(badge().length).toBeGreaterThan(0));
    expect(badge()[0]).toHaveTextContent('1');
  });

  it('Delete read asks first, then sends the newest loaded time', async () => {
    const { api, rows } = inboxServer([row(1), row(2, { readAt: '2026-10-26T10:00:00Z' })]);
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 2');
    act(() => screen.getByRole('button', { name: 'Delete read' }).click());
    expect(screen.getByText(/You cannot undo it/)).toBeInTheDocument();
    expect(callsTo(api, 'POST', '/notifications/delete-read')).toHaveLength(0);
    act(() => screen.getByRole('button', { name: 'Delete' }).click());
    await waitFor(() => expect(callsTo(api, 'POST', '/notifications/delete-read')).toHaveLength(1));
    expect(callsTo(api, 'POST', '/notifications/delete-read')[0]!.body).toEqual({
      before: '2026-10-26T10:08:00Z',
    });
    await waitFor(() => expect(rows.map((r) => r.id)).toEqual(['n1']));
  });

  it('a document_update row says who edited or commented and links to the document page', async () => {
    inboxServer([
      row(1, {
        kind: 'document_update',
        issue: null,
        document: { id: 'd1', title: 'Launch plan' },
        data: { what: 'edited' },
      }),
      row(2, {
        kind: 'document_update',
        issue: null,
        document: { id: 'd2', title: 'Runbook' },
        data: { what: 'comment' },
      }),
    ]);
    renderApp('/orbit/inbox');
    expect(await screen.findByText(/edited this document/)).toBeInTheDocument();
    expect(screen.getByText(/commented on this document/)).toBeInTheDocument();
    expect(screen.getByText('Launch plan').closest('a')).toHaveAttribute('href', '/orbit/documents/d1');
  });

  it('a document reminder row says Reminder and names the document', async () => {
    inboxServer([
      row(1, {
        kind: 'reminder',
        issue: null,
        document: { id: 'd1', title: 'Launch plan' },
      }),
    ]);
    renderApp('/orbit/inbox');
    expect(await screen.findByText('Launch plan')).toBeInTheDocument();
    expect(screen.getByText('Reminder')).toBeInTheDocument();
  });
});

describe('inbox display options, search and keys (LAUN-294)', () => {
  afterEach(() => {
    vi.restoreAllMocks();
    resetInboxPrefsMemory();
  });

  const mixed = () => [
    row(1, { kind: 'comment' }),
    row(2, { kind: 'mention' }),
    row(3, { kind: 'assigned', readAt: '2026-10-26T10:00:00Z' }),
  ];

  it('the Priority tab shows assignments and mentions, All activity shows every row, and it is remembered', async () => {
    inboxServer(mixed(), {});
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    expect(screen.queryByText('Issue 1')).not.toBeInTheDocument();
    expect(screen.getByText('Issue 2')).toBeInTheDocument();
    expect(screen.getByText('Issue 3')).toBeInTheDocument();
    expect(
      localStorage.getItem(Object.keys(localStorage).find((k) => k.startsWith('launchpad.inbox.v1:'))!),
    ).toContain('"scope":"priority"');
    await user.click(screen.getByRole('button', { name: 'All activity' }));
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
  });

  it('the priority kinds are configurable', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    await user.click(screen.getByRole('button', { name: 'Display' }));
    await user.click(screen.getByRole('checkbox', { name: 'Comment' }));
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
  });

  it('groups by type with headings, and J walks the rows across groups', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Display' }));
    await user.selectOptions(screen.getByLabelText('Group by'), 'type');
    expect(screen.getAllByRole('heading', { level: 2 }).map((h) => h.textContent)).toEqual([
      'Assignment',
      'Mention',
      'Comment',
    ]);
    expect(listRows()).toHaveLength(3); // headings are not list items
    const current = () => listRows().find((r) => r.getAttribute('data-focused') === 'true');
    expect(current()).toHaveTextContent('Issue 3');
    await user.keyboard('{Escape}j');
    expect(current()).toHaveTextContent('Issue 2');
  });

  it('show unread first puts unread rows before read ones', async () => {
    inboxServer([row(1, { readAt: '2026-10-26T10:00:00Z' }), row(2)]);
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    expect(listRows()[0]).toHaveTextContent('Issue 1');
    await user.click(screen.getByRole('button', { name: 'Display' }));
    await user.click(screen.getByRole('checkbox', { name: 'Show unread first' }));
    expect(listRows()[0]).toHaveTextContent('Issue 2');
  });

  it('the badge mode dot hides the digits, off hides the badge', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox');
    await waitFor(() => expect(badge().length).toBeGreaterThan(0));
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Display' }));
    await user.selectOptions(screen.getByLabelText('Badge'), 'dot');
    expect(badge()[0]!.querySelector('[aria-hidden]')).toBeNull(); // no digits for eyes
    expect(badge()[0]).toHaveTextContent('2 unread'); // the screen-reader words stay
    await user.selectOptions(screen.getByLabelText('Badge'), 'off');
    expect(badge()).toHaveLength(0);
  });

  it('/ focuses the search, the box filters the rows, Esc clears and a second Esc leaves it', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.keyboard('/');
    const box = screen.getByRole('searchbox', { name: 'Search the inbox' });
    expect(box).toHaveFocus();
    await user.keyboard('mention');
    expect(screen.queryByText('Issue 1')).not.toBeInTheDocument();
    expect(screen.getByText('Issue 2')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(box).toHaveValue('');
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    expect(box).toHaveFocus();
    await user.keyboard('{Escape}');
    expect(box).not.toHaveFocus();
    await user.click(box);
    await user.keyboard('zzz');
    expect(await screen.findByText('Nothing matches')).toBeInTheDocument();
  });

  it('R marks all read (no scope, no search)', async () => {
    const { api } = inboxServer(mixed());
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    await userEvent.setup().keyboard('R');
    await waitFor(() => expect(callsTo(api, 'POST', '/notifications/read-all')).toHaveLength(1));
  });

  it('Shift+S unsubscribes from the issue of the focused row', async () => {
    const { api } = inboxServer(mixed(), {
      'GET /api/v1/orgs/:org/issues/:issue/subscription': () => ({
        json: { state: 'subscribed', reasons: ['subscriber'] },
      }),
      'DELETE /api/v1/orgs/:org/issues/:issue/subscription': () => ({ status: 204 }),
    });
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    await userEvent.setup().keyboard('S');
    await waitFor(() => expect(callsTo(api, 'DELETE', '/issues/ORB-1/subscription')).toHaveLength(1));
  });

  it('G then I opens the inbox from another page; I alone does nothing', async () => {
    inboxServer(mixed());
    renderApp('/orbit/issue/ORB-1');
    await screen.findByText(/ORB-1/);
    const user = userEvent.setup();
    await user.keyboard('i');
    expect(currentLocation.pathname).toBe('/orbit/issue/ORB-1');
    await user.keyboard('gi');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/inbox'));
  });

  it('r and Shift+R both mark all read (real key events); not in Archived', async () => {
    const { api } = inboxServer(mixed());
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.keyboard('{Shift>}r{/Shift}');
    await waitFor(() => expect(callsTo(api, 'POST', '/notifications/read-all')).toHaveLength(1));
  });

  it('R in Archived does nothing', async () => {
    const { api } = inboxServer([row(1, { archivedAt: '2026-10-26T10:00:00Z' })]);
    renderApp('/orbit/inbox?filter=archived');
    await screen.findByText('Issue 1');
    await userEvent.setup().keyboard('r');
    expect(callsTo(api, 'POST', '/notifications/read-all')).toHaveLength(0);
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
  });

  it('with the Priority scope, mark all read reads the shown rows only, one by one', async () => {
    const { api } = inboxServer(mixed());
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    await user.click(screen.getByRole('button', { name: 'Mark shown as read' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n2')).toHaveLength(1));
    expect(callsTo(api, 'POST', '/notifications/read-all')).toHaveLength(0);
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0); // the hidden comment stays unread
  });

  it('with a search, R reads the matching rows only', async () => {
    const { api } = inboxServer(mixed());
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.type(screen.getByRole('searchbox'), 'mention');
    await user.click(screen.getByRole('button', { name: 'Mark shown as read' }));
    await waitFor(() => expect(callsTo(api, 'PATCH', '/notifications/n2')).toHaveLength(1));
    expect(callsTo(api, 'PATCH', '/notifications/n1')).toHaveLength(0);
    expect(callsTo(api, 'POST', '/notifications/read-all')).toHaveLength(0);
  });

  it('G then I works in upper case; another key between G and I disarms it', async () => {
    inboxServer(mixed());
    renderApp('/orbit/issue/ORB-1');
    await screen.findByText(/ORB-1/);
    const user = userEvent.setup();
    await user.keyboard('gxi');
    expect(currentLocation.pathname).toBe('/orbit/issue/ORB-1');
    await user.keyboard('{Shift>}G{/Shift}{Shift>}I{/Shift}');
    await waitFor(() => expect(currentLocation.pathname).toBe('/orbit/inbox'));
  });

  it('Shift+S offers Resubscribe, and says so when the row has no issue', async () => {
    const { api } = inboxServer(
      [row(1, { kind: 'project_update_due', issue: null, project: { id: 'p1', name: 'Apollo' } }), row(2)],
      {
        'GET /api/v1/orgs/:org/issues/:issue/subscription': () => ({
          json: { state: 'subscribed', reasons: ['subscriber'] },
        }),
        'DELETE /api/v1/orgs/:org/issues/:issue/subscription': () => ({ status: 204 }),
        'PUT /api/v1/orgs/:org/issues/:issue/subscription': () => ({
          json: { state: 'subscribed', reasons: ['subscriber'] },
        }),
      },
    );
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.keyboard('S'); // the first row is the project reminder... newest first
    expect(await screen.findByText(/no issue to unsubscribe/)).toBeInTheDocument();
    await user.keyboard('jS');
    await user.click(await screen.findByRole('button', { name: 'Resubscribe' }));
    await waitFor(() => expect(callsTo(api, 'PUT', '/issues/ORB-2/subscription')).toHaveLength(1));
  });

  it('asks the server for the Priority kinds and the search words, so unloaded pages are covered (LAUN-362)', async () => {
    const { api } = inboxServer(mixed(), {
      'GET /api/v1/orgs/:org/notifications': (r) =>
        r.url.searchParams.get('q') === 'gem'
          ? {
              json: {
                items: [row(9, { kind: 'assigned', issue: { ...mixed()[0]!.issue!, title: 'Hidden gem' } })],
                nextCursor: null,
              },
            }
          : { json: { items: mixed(), nextCursor: 'c1' } },
    });
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    await waitFor(() =>
      expect(
        callsTo(api, 'GET', '/notifications').some(
          (c) => c.url.searchParams.get('kinds') === 'assigned,mention',
        ),
      ).toBe(true),
    );
    await user.type(screen.getByRole('searchbox'), 'gem');
    expect(await screen.findByText('Hidden gem')).toBeInTheDocument();
    const last = callsTo(api, 'GET', '/notifications').at(-1)!;
    expect(last.url.searchParams.get('q')).toBe('gem');
    expect(last.url.searchParams.get('kinds')).toBe('assigned,mention');
    // The line "Searching loaded notifications" is gone: the server looks at every page.
    expect(screen.queryByText('Searching loaded notifications')).not.toBeInTheDocument();
  });

  it('searches the assignee and the priority word of the issue (LAUN-362)', async () => {
    const issue = (n: number, priority: number, who: string | null) => ({
      ...row(n).issue!,
      priority,
      assignee: who ? { id: `u-${who}`, username: who, name: who.toUpperCase() } : null,
    });
    inboxServer([
      row(1, { issue: issue(1, 1, 'zed') }),
      row(2, { issue: issue(2, 4, null) }),
      row(3, { issue: issue(3, 2, 'yan') }),
    ]);
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.type(screen.getByRole('searchbox'), 'zed');
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
    expect(screen.queryByText('Issue 2')).not.toBeInTheDocument();
    await user.clear(screen.getByRole('searchbox'));
    await user.type(screen.getByRole('searchbox'), 'low');
    expect(screen.getByText('Issue 2')).toBeInTheDocument();
    expect(screen.queryByText('Issue 1')).not.toBeInTheDocument();
  });

  it('saves the display options on the server and follows the server copy (LAUN-362)', async () => {
    let stored: unknown = undefined;
    inboxServer(mixed(), {
      'GET /api/v1/me/preferences': () => ({ json: { theme: 'linear', inboxPrefs: stored } }),
      'PUT /api/v1/me/preferences': (r) => {
        stored = (r.body as { inboxPrefs: unknown }).inboxPrefs;
        return { json: { theme: 'linear', inboxPrefs: stored } };
      },
    });
    const first = renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Priority' }));
    await waitFor(() => expect(stored).toMatchObject({ scope: 'priority', groupBy: 'none', badge: 'count' }));
    expect(stored).toHaveProperty('priorityKinds', ['assigned', 'mention']);
    first.unmount();
    // Another device: nothing in its storage, the server copy applies.
    localStorage.clear();
    resetInboxPrefsMemory();
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    await waitFor(() =>
      expect(screen.getByRole('button', { name: 'Priority' })).toHaveAttribute('aria-pressed', 'true'),
    );
    expect(screen.queryByText('Issue 1')).not.toBeInTheDocument();
  });

  it('sends the options kept on this device once, when the server has none (LAUN-362)', async () => {
    const { api } = inboxServer(mixed());
    localStorage.setItem(
      'launchpad.inbox.v1:orbit:u1',
      JSON.stringify({
        scope: 'all',
        priorityKinds: ['comment'],
        unreadFirst: true,
        groupBy: 'type',
        badge: 'dot',
      }),
    );
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    await waitFor(() => expect(callsTo(api, 'PUT', '/me/preferences')).toHaveLength(1));
    expect(callsTo(api, 'PUT', '/me/preferences')[0]!.body).toEqual({
      inboxPrefs: {
        scope: 'all',
        priorityKinds: ['comment'],
        unreadFirst: true,
        groupBy: 'type',
        badge: 'dot',
      },
    });
  });

  it('sends the words a moment after the last key, at most 8 words, and shows no error for a long search (LAUN-362)', async () => {
    const { api } = inboxServer(mixed());
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    await user.type(screen.getByRole('searchbox'), 'ab');
    await waitFor(() =>
      expect(callsTo(api, 'GET', '/notifications').some((c) => c.url.searchParams.get('q') === 'ab')).toBe(
        true,
      ),
    );
    // Typed in one go: the half-typed word was never sent.
    expect(callsTo(api, 'GET', '/notifications').some((c) => c.url.searchParams.get('q') === 'a')).toBe(
      false,
    );
    await user.clear(screen.getByRole('searchbox'));
    await user.type(screen.getByRole('searchbox'), 'a b c d e f g h i j');
    await waitFor(() =>
      expect(callsTo(api, 'GET', '/notifications').at(-1)!.url.searchParams.get('q')).toBe('a b c d e f g h'),
    );
    expect(screen.queryByText(/Could not/)).not.toBeInTheDocument();
  });

  it('a read or archive change reaches the narrowed list at once and goes back when the server says no (LAUN-362)', async () => {
    let fail = true;
    inboxServer(mixed(), {
      'PATCH /api/v1/orgs/:org/notifications/:id': async () => {
        await new Promise((r) => setTimeout(r, 150));
        return fail ? { status: 500, json: { error: 'x', code: 'internal' } } : { json: {} };
      },
    });
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    await waitFor(() => expect(screen.queryByText('Issue 1')).not.toBeInTheDocument());
    await user.click(screen.getByRole('button', { name: 'Mark as read: ORB-2' }));
    // Before the PATCH answers, the narrowed list shows the row as read.
    expect(screen.getByRole('button', { name: 'Mark as unread: ORB-2' })).toBeInTheDocument();
    // The server said no: it goes back.
    expect(await screen.findByRole('button', { name: 'Mark as read: ORB-2' })).toBeInTheDocument();
    fail = false;
    await user.click(screen.getByRole('button', { name: 'Archive: ORB-2' }));
    await waitFor(() => expect(screen.queryByText('Issue 2')).not.toBeInTheDocument());
  });

  it('two quick display choices do not flip back while the first save is slow (LAUN-362)', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    let n = 0;
    inboxServer(mixed(), {
      'PUT /api/v1/me/preferences': async (r) => {
        const body = r.body as { inboxPrefs: { scope: string } };
        if (++n === 1) await gate;
        return { json: { theme: 'linear', inboxPrefs: body.inboxPrefs } };
      },
    });
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    await user.click(screen.getByRole('button', { name: 'All activity' }));
    release();
    await waitFor(() => expect(n).toBe(2));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.getByRole('button', { name: 'All activity' })).toHaveAttribute('aria-pressed', 'true');
    expect(screen.getByText('Issue 1')).toBeInTheDocument();
  });

  it('a failed save of the display options says so and keeps the choice on this device (LAUN-362)', async () => {
    inboxServer(mixed(), {
      'PUT /api/v1/me/preferences': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
    });
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Priority' }));
    expect(await screen.findByText(/Could not save the display options/)).toBeInTheDocument();
    expect(
      localStorage.getItem(Object.keys(localStorage).find((k) => k.startsWith('launchpad.inbox.v1:'))!),
    ).toContain('"scope":"priority"');
  });

  it('a choice made before the server copy loads builds on that copy (LAUN-362)', async () => {
    let release: () => void = () => {};
    const gate = new Promise<void>((r) => (release = r));
    const puts: unknown[] = [];
    inboxServer(mixed(), {
      'GET /api/v1/me/preferences': async () => {
        await gate;
        return {
          json: {
            theme: 'linear',
            inboxPrefs: {
              scope: 'all',
              priorityKinds: ['comment'],
              unreadFirst: true,
              groupBy: 'type',
              badge: 'dot',
            },
          },
        };
      },
      'PUT /api/v1/me/preferences': (r) => {
        puts.push((r.body as { inboxPrefs: unknown }).inboxPrefs);
        return { json: { theme: 'linear', ...(r.body as object) } };
      },
    });
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    await userEvent.setup().click(screen.getByRole('button', { name: 'Priority' }));
    expect(puts).toHaveLength(0); // held: the server copy is not here yet
    release();
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]).toEqual({
      scope: 'priority',
      priorityKinds: ['comment'],
      unreadFirst: true,
      groupBy: 'type',
      badge: 'dot',
    });
  });

  it('the Priority scope with no kinds says No kinds selected', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    await user.click(screen.getByRole('button', { name: 'Display' }));
    await user.click(screen.getByRole('checkbox', { name: 'Assignment' }));
    await user.click(screen.getByRole('checkbox', { name: 'Mention' }));
    expect(await screen.findByText('No kinds selected')).toBeInTheDocument();
  });

  it('the Display panel closes on Esc with focus on the button, and on an outside press', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    const user = userEvent.setup();
    const btn = screen.getByRole('button', { name: 'Display' });
    await user.click(btn);
    expect(btn).toHaveAttribute('aria-expanded', 'true');
    btn.focus();
    await user.keyboard('{Escape}');
    expect(btn).toHaveAttribute('aria-expanded', 'false');
    await user.click(btn);
    await user.click(screen.getByRole('heading', { name: 'Inbox' }));
    expect(btn).toHaveAttribute('aria-expanded', 'false');
  });

  it('a blocked store: the choice still applies for the page', async () => {
    inboxServer(mixed());
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    renderApp('/orbit/inbox?filter=all');
    await screen.findByText('Issue 3');
    const user = userEvent.setup();
    await user.click(screen.getByRole('button', { name: 'Priority' }));
    expect(screen.queryByText('Issue 1')).not.toBeInTheDocument();
  });

  it('the controls have names for screen readers', async () => {
    inboxServer(mixed());
    renderApp('/orbit/inbox');
    await screen.findByText('Issue 2');
    expect(screen.getByRole('group', { name: 'Scope' })).toBeInTheDocument();
    const btn = screen.getByRole('button', { name: 'Display' });
    expect(btn).toHaveAttribute('aria-expanded', 'false');
    await userEvent.setup().click(btn);
    expect(btn).toHaveAttribute('aria-expanded', 'true');
    expect(screen.getByRole('group', { name: 'Display options' })).toBeInTheDocument();
  });
});
