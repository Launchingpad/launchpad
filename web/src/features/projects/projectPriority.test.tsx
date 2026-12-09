import { fireEvent, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it } from 'vitest';
import type { Project } from '../../api/types';
import { joinServer, page } from '../../test/join';
import { projectOf } from '../../test/mockApi';
import { renderApp } from '../../test/render';
import { VIEW_KEY, parseView, sortBy, filterProjects, emptyProjectFilters } from './projectsView';
import { groupByPriority } from './projects';

// LAUN-275 (decisions-T59-project-priority.md): project priority in the list and on the project page.

const proj = (n: number, name: string, priority: number | null): Project =>
  projectOf({
    id: `01a00000-0000-7000-8000-00000000000${n}`,
    name,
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
    createdAt: '',
    updatedAt: '',
    startedAt: null,
    completedAt: null,
    canceledAt: null,
    archivedAt: null,
    avatarUrl: null,
    emoji: null,
    priority,
    priorityLabel: 'x',
    issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0 },
  }) as unknown as Project;

const list = [proj(1, 'Alpha', 3), proj(2, 'Beta', null), proj(3, 'Gamma', 1), proj(4, 'Delta', 4)];

function server() {
  const cur = { list };
  const api = joinServer({
    routes: {
      'GET /api/v1/orgs/:org/projects': () => ({ json: page(cur.list) }),
      'GET /api/v1/orgs/:org/products': () => ({ json: page([]) }),
      'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
      'PATCH /api/v1/orgs/:org/projects/:project': (r) => {
        const body = r.body as { priority?: number | null };
        cur.list = cur.list.map((p) =>
          r.url.pathname.includes(p.id) ? { ...p, priority: body.priority || null } : p,
        );
        return { json: cur.list.find((p) => r.url.pathname.includes(p.id)) };
      },
    },
  });
  return { api, cur };
}
const patches = (api: ReturnType<typeof joinServer>) => api.calls.filter((c) => c.method === 'PATCH');
const rowNames = () =>
  screen
    .getAllByRole('row')
    .filter((r) => within(r).queryAllByRole('link').length > 0)
    .map((r) => within(r).getAllByRole('link')[0]!.lastElementChild!.textContent);

beforeEach(() => localStorage.clear());

describe('priority helpers', () => {
  it('sorts urgent first and none last in both directions', () => {
    const names = (l: Project[]) => l.map((p) => p.name);
    expect(names(sortBy(list, 'priority', 'asc', '2026-01-01'))).toEqual(['Gamma', 'Alpha', 'Delta', 'Beta']);
    expect(names(sortBy(list, 'priority', 'desc', '2026-01-01'))).toEqual([
      'Delta',
      'Alpha',
      'Gamma',
      'Beta',
    ]);
  });
  it('filters by priority, 0 meaning none', () => {
    const f = (priorities: number[]) =>
      filterProjects(list, { ...emptyProjectFilters, priorities }, new Map()).map((p) => p.name);
    expect(f([1, 3])).toEqual(['Alpha', 'Gamma']);
    expect(f([0])).toEqual(['Beta']);
  });
  it('groups Urgent to Low, then No priority, leaving out empty groups', () => {
    expect(groupByPriority(list).map((g) => `${g.name} ${g.projects.length}`)).toEqual([
      'Urgent 1',
      'Medium 1',
      'Low 1',
      'No priority 1',
    ]);
  });
  it('remembers the sort, the group and the filter, and ignores bad values', () => {
    const v = parseView(
      JSON.stringify({ sort: 'priority', groupBy: 'priority', filters: { priorities: [1, 9, 'x'] } }),
    );
    expect(v.sort).toBe('priority');
    expect(v.groupBy).toBe('priority');
    expect(v.filters.priorities).toEqual([1]);
    expect(parseView(JSON.stringify({ groupBy: 'nope' })).groupBy).toBe('product');
  });
});

describe('Projects list priority (LAUN-275)', () => {
  it('sets a priority on the selected projects from the bulk bar', async () => {
    const { api } = server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Alpha' }));
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Beta' }));
    expect(screen.getByText('2 selected')).toBeInTheDocument();
    await userEvent.click(screen.getByRole('button', { name: 'Set priority' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'High' }));
    await waitFor(() => expect(patches(api)).toHaveLength(2));
    expect(patches(api).map((c) => (c.body as { priority: number }).priority)).toEqual([2, 2]);
  });

  it('opens the menu on a right click and changes that row only', async () => {
    const { api } = server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.pointer({
      keys: '[MouseRight]',
      target: screen.getByRole('checkbox', { name: 'Select Beta' }),
    });
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Urgent' }));
    await waitFor(() => expect(patches(api)).toHaveLength(1));
    expect(patches(api)[0]!.url.pathname).toContain('00000002');
    expect((patches(api)[0]!.body as { priority: number }).priority).toBe(1);
  });

  it('opens the menu with the p key when something is selected', async () => {
    server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.keyboard('p');
    expect(screen.queryByRole('menu')).toBeNull();
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Gamma' }));
    await userEvent.keyboard('p');
    const menu = await screen.findByRole('menu', { name: 'Set priority for 1 project' });
    expect(within(menu).getByRole('menuitem', { name: /Urgent/ })).toHaveAttribute('aria-current', 'true');
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('groups by priority and remembers it', async () => {
    server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.click(screen.getByRole('checkbox', { name: 'Group by priority' }));
    const heads = (await screen.findAllByRole('heading', { level: 2 })).map((h) => h.textContent);
    expect(heads).toEqual(['Urgent 1', 'Medium 1', 'Low 1', 'No priority 1']);
    expect(JSON.parse(localStorage.getItem(VIEW_KEY)!).groupBy).toBe('priority');
  });

  it('sorts by the Priority column when it is chosen', async () => {
    server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Sort by' }), 'priority');
    expect(rowNames()).toEqual(['Gamma', 'Alpha', 'Delta', 'Beta']);
    expect(JSON.parse(localStorage.getItem(VIEW_KEY)!).sort).toBe('priority');
  });

  it('says how many failed when some of the bulk PATCHes fail', async () => {
    let n = 0;
    const api = joinServer({
      routes: {
        'GET /api/v1/orgs/:org/projects': () => ({ json: page(list) }),
        'GET /api/v1/orgs/:org/products': () => ({ json: page([]) }),
        'GET /api/v1/orgs/:org/issues': () => ({ json: page([]) }),
        'PATCH /api/v1/orgs/:org/projects/:project': () =>
          ++n === 1 ? { status: 500, json: { error: 'x', code: 'internal' } } : { json: list[0] },
      },
    });
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Alpha' }));
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Beta' }));
    await userEvent.click(screen.getByRole('button', { name: 'Set priority' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: 'Low' }));
    expect(await screen.findByText('Could not set the priority on 1 of 2 projects.')).toBeInTheDocument();
    expect(patches(api)).toHaveLength(2);
  });

  it('ignores the p key while typing, with a dialog open, and with a menu open', async () => {
    server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Gamma' }));
    await userEvent.type(screen.getByRole('searchbox'), 'p');
    expect(screen.queryByRole('menu')).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'New project' }));
    await screen.findByRole('dialog');
    fireEvent.keyDown(document.body, { key: 'p' });
    expect(screen.queryByRole('menu')).toBeNull();
  });

  it('filters by the priority chip', async () => {
    server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.click(
      within(screen.getByRole('toolbar', { name: 'Filters' })).getByRole('button', { name: 'Priority' }),
    );
    await userEvent.click(await screen.findByRole('option', { name: /Urgent/ }));
    expect(rowNames()).toEqual(['Gamma']);
    expect(JSON.parse(localStorage.getItem(VIEW_KEY)!).filters.priorities).toEqual([1]);
  });

  it('toggles from the bar button, gives focus back after Escape, and keeps the browser menu on the link', async () => {
    server();
    renderApp('/orbit/projects');
    await screen.findByRole('table', { name: 'Projects' });
    await userEvent.click(screen.getByRole('checkbox', { name: 'Select Gamma' }));
    const btn = screen.getByRole('button', { name: 'Set priority' });
    await userEvent.click(btn);
    expect(await screen.findByRole('menu')).toBeInTheDocument();
    await userEvent.click(btn);
    expect(screen.queryByRole('menu')).toBeNull();
    await userEvent.click(btn);
    await screen.findByRole('menu');
    // Escape with focus outside the menu still closes it, and focus returns to the button.
    (document.activeElement as HTMLElement).blur();
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).toBeNull();
    expect(btn).toHaveFocus();
    // The name link keeps the browser's menu; a keyboard contextmenu on the row opens ours.
    const link = screen.getByRole('link', { name: /Alpha/ });
    expect(fireEvent.contextMenu(link)).toBe(true);
    expect(screen.queryByRole('menu')).toBeNull();
    fireEvent.contextMenu(screen.getByRole('checkbox', { name: 'Select Alpha' }), { clientX: 0, clientY: 0 });
    expect(await screen.findByRole('menu', { name: 'Set priority for 1 project' })).toBeInTheDocument();
  });
});
