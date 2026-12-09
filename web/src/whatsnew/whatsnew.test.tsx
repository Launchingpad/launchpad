import { act, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import { keys } from '../api/keys';
import { withPrefs } from '../lib/prefs';
import { baseRoutes, mockApi } from '../test/mockApi';
import { callsTo } from '../test/join';
import { renderAt } from '../test/render';
import { entries, unseenEntries, type WhatsNewEntry } from './entries';
import { WhatsNewButton } from './WhatsNewButton';

const mk = (n: number): WhatsNewEntry => ({
  id: `e${n}`,
  date: `2026-11-${String(10 + n).padStart(2, '0')}`,
  title: `Change ${n}`,
  lines: [`Line of ${n}`],
});
// Newest first.
const six = [6, 5, 4, 3, 2, 1].map(mk);

function setup(prefs: Record<string, unknown> | 'refuse', list: WhatsNewEntry[] = six) {
  const api = mockApi({
    ...baseRoutes(),
    'GET /api/v1/me/preferences': () =>
      prefs === 'refuse'
        ? { status: 403, json: { error: 'no', code: 'forbidden' } }
        : { json: { theme: 'linear', ...prefs } },
    'PUT /api/v1/me/preferences': (r) => ({ json: { theme: 'linear', ...(r.body as object) } }),
  });
  const view = renderAt(<WhatsNewButton list={list} />);
  return { api, ...view };
}

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('unseenEntries', () => {
  it('returns the entries before the seen id, all for none or unknown', () => {
    expect(unseenEntries(six, 'e4').map((e) => e.id)).toEqual(['e6', 'e5']);
    expect(unseenEntries(six, 'e6')).toEqual([]);
    expect(unseenEntries(six, undefined)).toHaveLength(6);
    expect(unseenEntries(six, 'gone')).toHaveLength(6);
  });
  it('the built-in entries have unique ids of the server pattern, newest first', () => {
    const ids = entries.map((e) => e.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const e of entries) expect(e.id).toMatch(/^[a-z0-9][a-z0-9._-]{0,63}$/);
    const dates = entries.map((e) => e.date);
    expect([...dates].sort().reverse()).toEqual(dates);
  });
});

describe("What's new button (LAUN-213)", () => {
  it('shows a dot and a name with the count when entries are unseen', async () => {
    setup({ whatsNewSeen: 'e4' });
    expect(await screen.findByRole('button', { name: "What's new, 2 unseen" })).toBeInTheDocument();
    expect(screen.getByTestId('whatsnew-dot')).toBeInTheDocument();
  });

  it('shows no dot when the newest entry is seen', async () => {
    setup({ whatsNewSeen: 'e6' });
    const b = await screen.findByRole('button', { name: "What's new" });
    await waitFor(() => expect(b).toHaveAttribute('aria-label', "What's new"));
    expect(screen.queryByTestId('whatsnew-dot')).toBeNull();
  });

  it('hides the whole button when the server refuses (agent)', async () => {
    const { api } = setup('refuse');
    await waitFor(() => expect(callsTo(api, 'GET', '/me/preferences')).toHaveLength(1));
    await new Promise((r) => setTimeout(r, 50));
    expect(screen.queryByRole('button', { name: /What's new/ })).toBeNull();
  });

  it('shows no dot when the list is empty', async () => {
    setup({}, []);
    await screen.findByRole('button', { name: "What's new" });
    expect(screen.queryByTestId('whatsnew-dot')).toBeNull();
  });

  it('opens a list of 5, marks the newest seen, clears the dot, marks the new ones, and keeps it clear', async () => {
    const u = userEvent.setup();
    const { api } = setup({});
    const b = await screen.findByRole('button', { name: "What's new, 6 unseen" });
    await u.click(b);
    const dlg = await screen.findByRole('dialog', { name: "What's new" });
    expect(within(dlg).getAllByRole('listitem')).toHaveLength(5);
    expect(within(dlg).getAllByText('New')).toHaveLength(5);
    await waitFor(() => expect(callsTo(api, 'PUT', '/me/preferences')).toHaveLength(1));
    expect(callsTo(api, 'PUT', '/me/preferences')[0]!.body).toEqual({ whatsNewSeen: 'e6' });
    await waitFor(() => expect(screen.queryByTestId('whatsnew-dot')).toBeNull());
    expect(b).toHaveAttribute('aria-label', "What's new");
    // See older shows the sixth.
    await u.click(within(dlg).getByRole('button', { name: 'See older' }));
    expect(within(dlg).getAllByRole('listitem')).toHaveLength(6);
    // Opening again, with nothing unseen, sends no second write.
    await u.keyboard('{Escape}');
    await u.click(b);
    await screen.findByRole('dialog', { name: "What's new" });
    expect(callsTo(api, 'PUT', '/me/preferences')).toHaveLength(1);
  });

  it('works by keyboard: Enter opens, Escape closes and focus returns to the button', async () => {
    const u = userEvent.setup();
    setup({});
    const b = await screen.findByRole('button', { name: "What's new, 6 unseen" });
    b.focus();
    await u.keyboard('{Enter}');
    expect(b).toHaveAttribute('aria-expanded', 'true');
    await screen.findByRole('dialog', { name: "What's new" });
    await u.keyboard('{Escape}');
    await waitFor(() => expect(screen.queryByRole('dialog')).toBeNull());
    expect(b).toHaveFocus();
    expect(b).toHaveAttribute('aria-expanded', 'false');
  });

  it('a failed mark write rolls back only the mark and keeps a theme chosen meanwhile', async () => {
    const u = userEvent.setup();
    const api = mockApi({
      ...baseRoutes(),
      'GET /api/v1/me/preferences': () => ({ json: { theme: 'linear', whatsNewSeen: 'e5' } }),
      'PUT /api/v1/me/preferences': () => ({ status: 500, json: { error: 'x', code: 'internal' } }),
    });
    const { client } = renderAt(<WhatsNewButton list={six} />);
    await u.click(await screen.findByRole('button', { name: "What's new, 1 unseen" }));
    await waitFor(() => expect(callsTo(api, 'PUT', '/me/preferences')).toHaveLength(1));
    act(() => {
      client.setQueryData(keys.myPreferences, (old: object) => ({ ...old, theme: 'paper' }));
    });
    await waitFor(() =>
      expect(client.getQueryData(keys.myPreferences)).toEqual(
        withPrefs(undefined, { theme: 'paper', whatsNewSeen: 'e5' }),
      ),
    );
  });

  it('keeps the theme through the mark, and a theme answer after the mark keeps the mark', async () => {
    const u = userEvent.setup();
    let stored = { theme: 'terminal', whatsNewSeen: undefined as string | undefined };
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/me/preferences': () => ({ json: { ...stored } }),
      'PUT /api/v1/me/preferences': (r) => {
        stored = { ...stored, ...(r.body as object) };
        return { json: { ...stored } };
      },
    });
    const { client } = renderAt(<WhatsNewButton list={six} />);
    await u.click(await screen.findByRole('button', { name: "What's new, 6 unseen" }));
    await waitFor(() =>
      expect(client.getQueryData(keys.myPreferences)).toEqual(
        withPrefs(undefined, { theme: 'terminal', whatsNewSeen: 'e6' }),
      ),
    );
    expect(screen.queryByTestId('whatsnew-dot')).toBeNull();
  });
});
