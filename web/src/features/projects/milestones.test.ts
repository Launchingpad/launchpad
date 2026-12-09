import { describe, expect, it } from 'vitest';
import type { Milestone } from './queries';
import {
  currentMilestoneId,
  milestonePercent,
  milestoneStatus,
  reorderPlan,
  sortMilestones,
} from './milestones';

const ms = (
  id: string,
  sortOrder: number,
  c: Partial<Milestone['issueCounts']> = {},
  at = '',
): Milestone => ({
  id,
  projectId: 'p',
  name: id,
  description: '',
  targetDate: null,
  sortOrder,
  createdAt: at,
  updatedAt: '',
  archivedAt: null,
  issueCounts: { total: 0, scope: 0, done: 0, started: 0, canceled: 0, ...c },
});

describe('milestone rules (LAUN-279)', () => {
  it('sorts by sort order, then creation time, then id', () => {
    const list = [ms('c', 0, {}, '2'), ms('b', 0, {}, '1'), ms('a', 0, {}, '1'), ms('z', -1)];
    expect(sortMilestones(list).map((m) => m.id)).toEqual(['z', 'a', 'b', 'c']);
  });

  it('computes the percent from done over scope', () => {
    expect(milestonePercent(ms('a', 0, { scope: 4, done: 1 }))).toBe(25);
    expect(milestonePercent(ms('a', 0))).toBe(0);
  });

  it('derives the status', () => {
    expect(milestoneStatus(ms('a', 0))).toBe('unstarted');
    expect(milestoneStatus(ms('a', 0, { total: 2, scope: 2 }))).toBe('unstarted');
    expect(milestoneStatus(ms('a', 0, { total: 2, scope: 2, started: 1 }))).toBe('started');
    expect(milestoneStatus(ms('a', 0, { total: 2, scope: 2, done: 1 }))).toBe('started');
    expect(milestoneStatus(ms('a', 0, { total: 3, scope: 2, done: 2, canceled: 1 }))).toBe('completed');
    // No issue in scope is not complete.
    expect(milestoneStatus(ms('a', 0, { total: 1, scope: 0, canceled: 1 }))).toBe('unstarted');
  });

  it('marks the first milestone that is not complete as current', () => {
    const done = { total: 1, scope: 1, done: 1 };
    expect(currentMilestoneId([ms('a', 1, done), ms('b', 2), ms('c', 3)])).toBe('b');
    expect(currentMilestoneId([ms('a', 1, done), ms('b', 2, done)])).toBeUndefined();
    expect(currentMilestoneId([])).toBeUndefined();
  });

  it('numbers the list after a move and returns only the changes', () => {
    const list = [ms('a', 1000), ms('b', 2000), ms('c', 3000)];
    expect(reorderPlan(list, 'c', 0)).toEqual([
      { id: 'c', sortOrder: 1000 },
      { id: 'a', sortOrder: 2000 },
      { id: 'b', sortOrder: 3000 },
    ]);
    expect(reorderPlan(list, 'a', 0)).toEqual([]);
    expect(reorderPlan(list, 'nope', 0)).toEqual([]);
  });

  it('separates milestones that all have sort order 0', () => {
    const list = [ms('a', 0, {}, '1'), ms('b', 0, {}, '2'), ms('c', 0, {}, '3')];
    expect(reorderPlan(list, 'c', 1)).toEqual([
      { id: 'a', sortOrder: 1000 },
      { id: 'c', sortOrder: 2000 },
      { id: 'b', sortOrder: 3000 },
    ]);
  });
});
