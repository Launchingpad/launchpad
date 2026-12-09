import { screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { renderApp } from '../../test/render';

// LAUN-401: each swimlane saves its own scroll for Back; without lanes the keys are as before.

const names = vi.hoisted(() => new Set<string>());
vi.mock('../../lib/backNav', async (orig) => {
  const m = await orig<typeof import('../../lib/backNav')>();
  return {
    ...m,
    useScrollRestore: ((name: string, ...rest: unknown[]) => {
      names.add(name);
      return (m.useScrollRestore as (...a: unknown[]) => unknown)(name, ...rest);
    }) as typeof m.useScrollRestore,
  };
});

const issues = [
  makeIssue(1, { title: 'One', priority: 1, priorityLabel: 'Urgent' }),
  makeIssue(2, { title: 'Two', priority: 2, priorityLabel: 'High' }),
];

beforeEach(() => {
  localStorage.clear();
  names.clear();
  document.cookie = 'odt_csrf=csrf-test; path=/';
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: issues, nextCursor: null } }),
  });
});

describe('swimlane scroll keys', () => {
  it('a board with no lanes keeps the plain keys', async () => {
    renderApp('/orbit/issues?view=board');
    await screen.findByText('One');
    expect(names.has('board')).toBe(true);
    const mine = [...names].filter((n) => n.startsWith('board') || n.startsWith('col:'));
    expect(mine.every((n) => n === 'board' || /^col:[^|]+$/.test(n))).toBe(true);
    expect(screen.getByRole('group', { name: 'Board' })).toBeInTheDocument();
  });

  it('each lane gets its own keys and its own board name', async () => {
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    await user.click(await screen.findByRole('button', { name: /^Display/ }));
    const panel = screen.getByRole('group', { name: 'Display options' });
    await screen.findByText('One');
    names.clear();
    await user.selectOptions(within(panel).getByRole('combobox', { name: 'Swimlanes' }), 'priority');
    const lanes = await screen.findByTestId('swimlanes');
    const boards = [...names].filter((n) => n.startsWith('board|'));
    expect(boards).toHaveLength(2);
    expect(new Set(boards).size).toBe(2);
    expect([...names].some((n) => n === 'board')).toBe(false);
    expect([...names].filter((n) => n.startsWith('col:') && n.includes('|')).length).toBeGreaterThan(2);
    expect(within(lanes).getByRole('group', { name: 'Urgent board' })).toBeInTheDocument();
    expect(within(lanes).getByRole('group', { name: 'High board' })).toBeInTheDocument();
  });
});
