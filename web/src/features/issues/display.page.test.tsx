import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { baseRoutes, makeIssue, mockApi, states } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { DISPLAY_PREFIX, displayKey } from './displayOptions';

// LAUN-289: the Display panel on the issue pages (decisions-T85-display-options.md).

const issues = [
  makeIssue(1, { title: 'Zeta', dueDate: '2026-12-01', estimate: 3, updatedAt: '2026-10-03T00:00:00Z' }),
  makeIssue(2, {
    title: 'Alpha',
    parent: { id: 'p', identifier: 'ORB-9', title: 'Parent' },
    updatedAt: '2026-10-02T00:00:00Z',
  }),
];
const stored = () => {
  const k = Object.keys(localStorage).find((x) => x.startsWith(DISPLAY_PREFIX));
  return k ? (JSON.parse(localStorage.getItem(k)!) as Record<string, Record<string, unknown>>) : {};
};
const titles = () => screen.getAllByRole('link', { name: /^(Zeta|Alpha)$/ }).map((a) => a.textContent);
const openPanel = async (user: ReturnType<typeof userEvent.setup>) => {
  await user.click(await screen.findByRole('button', { name: /^Display/ }));
  return screen.getByRole('group', { name: 'Display options' });
};

beforeEach(() => {
  localStorage.clear();
  document.cookie = 'odt_csrf=csrf-test; path=/';
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: issues, nextCursor: null } }),
  });
});
afterEach(() => vi.restoreAllMocks());

describe('the Display panel', () => {
  it('opens on click, closes on Escape and gives the focus back to the button', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const btn = await screen.findByRole('button', { name: 'Display' });
    expect(btn).toHaveAttribute('aria-expanded', 'false');
    await user.click(btn);
    expect(btn).toHaveAttribute('aria-expanded', 'true');
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('group', { name: 'Display options' })).toBeNull();
    expect(btn).toHaveFocus();
  });

  it('orders by title, reversed, and remembers it for the place', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Order by' }), 'title');
    await waitFor(() => expect(titles()).toEqual(['Alpha', 'Zeta']));
    await user.click(within(panel).getByRole('checkbox', { name: /Reverse order/ }));
    await waitFor(() => expect(titles()).toEqual(['Zeta', 'Alpha']));
    expect(stored().all).toMatchObject({ order: 'title', reverse: true });
    expect(screen.getByRole('button', { name: /^Display \(changed\)/ })).toBeInTheDocument();
  });

  it('hides sub-issues', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await screen.findByText('Alpha');
    await user.click(within(panel).getByRole('checkbox', { name: 'Sub-issues' }));
    await waitFor(() => expect(screen.queryByText('Alpha')).toBeNull());
    expect(screen.getByText('Zeta')).toBeInTheDocument();
  });

  it('shows a property that was off and hides one that was on', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    expect(screen.queryByText(/^Due \d/)).toBeNull();
    await user.click(within(panel).getByRole('checkbox', { name: 'Due date' }));
    expect(await screen.findByText(/Due 1 Dec 2026/)).toBeInTheDocument();
    await user.click(within(panel).getByRole('checkbox', { name: 'ID' }));
    await waitFor(() => expect(screen.queryByText('ORB-1')).toBeNull());
  });

  it('groups the list by parent issue: the list is no longer a drop list', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Group by' }), 'parent');
    expect(await screen.findByRole('region', { name: 'ORB-9 Parent' })).toBeInTheDocument();
    expect(screen.getByRole('region', { name: 'No parent' })).toBeInTheDocument();
    expect(screen.getByTestId('list-hint')).toHaveTextContent('Dragging is off for this grouping');
  });

  it('a board shows the chosen card properties, and Reset display options restores the defaults', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    // The column header holds the estimate total (LAUN-365); the card shows nothing until the property is on.
    expect(screen.getAllByText('3 pts')).toHaveLength(1);
    await user.click(within(panel).getByRole('checkbox', { name: 'Estimate' }));
    await waitFor(() => expect(screen.getAllByText('3 pts')).toHaveLength(2));
    await user.click(within(panel).getByRole('checkbox', { name: 'Created' }));
    expect(screen.getAllByText(/Created 1 Oct 2026/).length).toBeGreaterThan(0);
    await user.click(within(panel).getByRole('button', { name: 'Reset display options' }));
    await waitFor(() => expect(screen.getAllByText('3 pts')).toHaveLength(1));
    expect(stored().all).toBeUndefined();
  });

  it('a default card shows no Created line; ticking Created shows it', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    expect(screen.queryByText(/^Created 1 Oct 2026/)).toBeNull();
    await user.click(within(panel).getByRole('checkbox', { name: 'Created' }));
    expect((await screen.findAllByText(/^Created 1 Oct 2026/)).length).toBe(2);
  });

  it('Group by: Default is offered by the hint, and the old Group select is disabled meanwhile', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    const oldSelect = () =>
      screen
        .getAllByRole('combobox')
        .find((c) => /^(Group the board|Display > Group by)/.test((c as HTMLSelectElement).title))!;
    const old = oldSelect();
    expect(old).toBeEnabled();
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Group by' }), 'team');
    await waitFor(() => expect(screen.getByTestId('drag-off-hint')).toHaveTextContent('Dragging is off'));
    expect(oldSelect()).toBeDisabled();
    await user.click(screen.getByRole('button', { name: 'Group by: Default' }));
    await waitFor(() => expect(screen.queryByTestId('drag-off-hint')).toBeNull());
    expect(old).toBeEnabled();
  });

  it('the panel says the options follow the person and a personal saved view holds them', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    expect(
      within(panel).getByText(
        /Kept for this page.*follow you to every device.*personal saved view holds them/,
      ),
    ).toBeInTheDocument();
  });

  it('with storage blocked the choice still applies until the page closes', async () => {
    const user = userEvent.setup();
    const spy = vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('blocked');
    });
    try {
      renderApp('/orbit/issues');
      const panel = await openPanel(user);
      await screen.findByText('Zeta');
      await user.selectOptions(within(panel).getByRole('combobox', { name: 'Order by' }), 'title');
      await waitFor(() => expect(titles()).toEqual(['Alpha', 'Zeta']));
      expect(stored().all).toBeUndefined();
    } finally {
      spy.mockRestore();
    }
  });

  it('Reset view clears the display options too', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Order by' }), 'title');
    await user.keyboard('{Escape}');
    await user.click(await screen.findByRole('button', { name: /reset view/i }));
    await waitFor(() => expect(stored().all).toBeUndefined());
  });

  it('Reverse is off while the sort is Manual and no new order is chosen', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    expect(within(panel).getByRole('checkbox', { name: /Reverse order/ })).toBeDisabled();
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Order by' }), 'title');
    expect(within(panel).getByRole('checkbox', { name: /Reverse order/ })).toBeEnabled();
  });
});

describe('LAUN-365: cycle group, totals, server sync', () => {
  const cycleRoute = {
    'GET /api/v1/orgs/:org/cycles': () => ({
      json: {
        items: [
          {
            id: 'c1',
            team: { id: 'team1', key: 'ORB', name: 'Orbit' },
            number: 4,
            name: null,
            description: '',
            startsAt: '2026-10-01T00:00:00Z',
            endsAt: '2026-10-15T00:00:00Z',
          },
        ],
        nextCursor: null,
      },
    }),
  };
  const grouped = [
    makeIssue(1, { title: 'Zeta', estimate: 3, cycleId: 'c1', projectId: 'pr1' }),
    makeIssue(2, { title: 'Alpha', estimate: 2 }),
  ];
  beforeEach(() => {
    mockApi({
      ...baseRoutes(),
      ...cycleRoute,
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: grouped, nextCursor: null } }),
    } as never);
  });

  it('groups the list by cycle with the cycle name and the estimate total', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Group by' }), 'cycle');
    const region = await screen.findByRole('region', { name: 'Cycle 4' });
    expect(within(region).getByText('3 pts')).toBeInTheDocument();
    expect(within(region).getByText('Zeta')).toBeInTheDocument();
    const none = screen.getByRole('region', { name: 'No cycle' });
    expect(within(none).getByText('2 pts')).toBeInTheDocument();
    expect(stored().all).toMatchObject({ group: 'cycle' });
  });

  it('LAUN-401: swimlanes by cycle split the board into collapsible lanes; no lane drops a card across lanes', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    expect(screen.queryByTestId('swimlanes')).toBeNull();
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Swimlanes' }), 'cycle');
    const lanes = await screen.findByTestId('swimlanes');
    const lane = await within(lanes).findByRole('region', { name: 'Cycle 4, 1 issue' });
    expect(within(lane).getByText('Zeta')).toBeInTheDocument();
    expect(within(lanes).queryByText('Alpha', { selector: 'a span' })).toBeInTheDocument();
    const toggle = within(lane).getByRole('button', { name: /Cycle 4/ });
    expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await user.click(toggle);
    expect(toggle).toHaveAttribute('aria-expanded', 'false');
    expect(within(lane).queryByText('Zeta')).toBeNull();
    await user.click(toggle);
    expect(within(lane).getByText('Zeta')).toBeInTheDocument();
    expect(stored().all).toMatchObject({ lanes: 'cycle' });
    // A click outside closed the panel: open it again.
    const again = await openPanel(user);
    await user.click(within(again).getByRole('button', { name: 'Reset display options' }));
    await waitFor(() => expect(screen.queryByTestId('swimlanes')).toBeNull());
  });

  it('LAUN-401: j and k walk the lanes in screen order and skip a folded lane', async () => {
    const walk = [
      makeIssue(1, { title: 'One', cycleId: 'c1' }),
      makeIssue(2, { title: 'Two' }),
      makeIssue(3, { title: 'Three', cycleId: 'c1', state: { ...states[1]! } as never }),
    ];
    mockApi({
      ...baseRoutes(),
      ...cycleRoute,
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: walk, nextCursor: null } }),
    } as never);
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    await screen.findByText('One');
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Swimlanes' }), 'cycle');
    const lanes = await screen.findByTestId('swimlanes');
    const focused = () =>
      lanes.querySelector('[data-issue-id][class*="focused"]')?.getAttribute('data-issue-id');
    await user.keyboard('{Escape}');
    await user.keyboard('j');
    expect(focused()).toBe('i1');
    await user.keyboard('j');
    expect(focused()).toBe('i3'); // the second card of the first lane, not the next card of the column
    await user.keyboard('j');
    expect(focused()).toBe('i2');
    await user.keyboard('k');
    expect(focused()).toBe('i3');
    // Fold the first lane: the walk leaves it out.
    await user.click(within(lanes).getByRole('button', { name: /Cycle 4/ }));
    await user.keyboard('j');
    expect(focused()).toBe('i2');
  });

  it('LAUN-401: j skips a folded lane that does not hold the focused card; folding the focused lane clears the card focus', async () => {
    const three = [
      makeIssue(1, { title: 'One', priority: 1, priorityLabel: 'Urgent' }),
      makeIssue(2, { title: 'Two', priority: 2, priorityLabel: 'High' }),
      makeIssue(3, { title: 'Three', priority: 3, priorityLabel: 'Medium' }),
    ];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: three, nextCursor: null } }),
    } as never);
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    const panel = await openPanel(user);
    await screen.findByText('One');
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Swimlanes' }), 'priority');
    const lanes = await screen.findByTestId('swimlanes');
    const focused = () =>
      lanes.querySelector('[data-issue-id][class*="focused"]')?.getAttribute('data-issue-id');
    await user.keyboard('{Escape}');
    await user.keyboard('j');
    expect(focused()).toBe('i1');
    await user.click(within(lanes).getByRole('button', { name: /^High/ })); // fold the middle lane
    await user.keyboard('j');
    expect(focused()).toBe('i3'); // i2 is not on screen: the walk skips it
    // Fold the lane that holds the focused card: its header takes the keyboard focus, the card focus is cleared.
    const header = within(lanes).getByRole('button', { name: /^Medium/ });
    await user.click(header);
    expect(focused()).toBeUndefined();
    expect(header).toHaveFocus();
  });

  it('LAUN-401: IssueBrowser spends only the moved cards after a lane drop, and the lane drag says so', () => {
    // jsdom has no layout, so a drop cannot be driven: pin the wiring in the source instead.
    const browser = readFileSync(resolve(process.cwd(), 'src/features/issues/IssueBrowser.tsx'), 'utf8');
    const handler = browser.slice(
      browser.indexOf('onDropGroup={'),
      browser.indexOf('kind={kind}', browser.indexOf('onDropGroup={')),
    );
    expect(handler).toContain('spendSelection(s, issues, !!laneKind)');
    expect(handler).not.toContain('setSelected(new Set())');
    const board = readFileSync(resolve(process.cwd(), 'src/features/issues/BoardView.tsx'), 'utf8');
    expect(board).toContain("'Reordering inside a swimlane is not available'");
  });

  it('LAUN-401: the Cycle property shows the cycle name on a row and a card', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    await screen.findByText('Zeta');
    expect(screen.queryByText('Cycle 4')).toBeNull();
    await user.click(within(panel).getByRole('checkbox', { name: 'Cycle' }));
    expect(await screen.findByText('Cycle 4')).toBeInTheDocument();
  });

  it('a change is sent to the server with the place, and a server value shows on this device', async () => {
    const user = userEvent.setup();
    const puts: { url: string; body: unknown }[] = [];
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: grouped, nextCursor: null } }),
      'GET /api/v1/orgs/:org/me/views': () => ({
        json: {
          items: [
            {
              place: 'all',
              view: 'list',
              sort: 'updated',
              hideEmpty: false,
              hiddenColumns: [],
              groupBy: 'state',
              display: { order: 'title' },
              at: Date.now(),
            },
          ],
        },
      }),
      'PUT /api/v1/orgs/:org/me/views/:place': (req: { url: URL; body: unknown }) => {
        puts.push({ url: req.url.pathname, body: req.body });
        return { json: {} };
      },
    });
    renderApp('/orbit/issues');
    const panel = await openPanel(user);
    // Another device ordered this place by title: it shows here without a click.
    await waitFor(() =>
      expect(within(panel).getByRole('combobox', { name: 'Order by' })).toHaveValue('title'),
    );
    await user.click(within(panel).getByRole('checkbox', { name: 'Sub-issues' }));
    await waitFor(() => expect(puts.length).toBeGreaterThan(0));
    expect(puts.at(-1)!.url).toBe('/api/v1/orgs/orbit/me/views/all');
    expect(puts.at(-1)!.body).toMatchObject({ display: { order: 'title', hideSubIssues: true } });
  });

  it('upgrade: a server row that never held display options does not clear the local choice, and it is sent up', async () => {
    const user = userEvent.setup();
    const puts: { url: string; body: unknown }[] = [];
    localStorage.setItem(
      displayKey('orbit', 'u1'),
      JSON.stringify({ all: { order: 'title', reverse: true, at: 1000 } }),
    );
    mockApi({
      ...baseRoutes(),
      'GET /api/v1/orgs/:org/issues': () => ({ json: { items: grouped, nextCursor: null } }),
      'GET /api/v1/orgs/:org/me/views': () => ({
        json: {
          items: [
            {
              place: 'all',
              view: 'list',
              sort: 'updated',
              hideEmpty: false,
              hiddenColumns: [],
              groupBy: 'state',
              display: null,
              at: Date.now() + 60_000,
            },
          ],
        },
      }),
      'PUT /api/v1/orgs/:org/me/views/:place': (req: { url: URL; body: unknown }) => {
        puts.push({ url: req.url.pathname, body: req.body });
        return { json: {} };
      },
    } as never);
    renderApp('/orbit/issues');
    await waitFor(() => expect(puts.length).toBeGreaterThan(0));
    expect(puts[0]!.body).toMatchObject({ display: { order: 'title', reverse: true } });
    const panel = await openPanel(user);
    expect(within(panel).getByRole('combobox', { name: 'Order by' })).toHaveValue('title');
    expect(stored().all).toMatchObject({ order: 'title', reverse: true });
  });

  it('the estimate total has a spoken form apart from the count', async () => {
    renderApp('/orbit/issues');
    await screen.findByText('Zeta');
    expect(screen.getAllByText(/5 points estimated/).length).toBeGreaterThan(0);
  });
});
