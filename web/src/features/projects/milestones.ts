import type { StateType } from '../../api/types';
import type { Milestone } from './queries';
import { pct } from './projects';

/** LAUN-279 (decisions-T66): pure rules for the milestone list of a project page. */

export type MilestoneStatus = 'unstarted' | 'started' | 'completed';

/** The order of the list: the stored sort order, then the creation time, then the id (equal orders are common). */
export function sortMilestones(list: readonly Milestone[]): Milestone[] {
  return [...list].sort(
    (a, b) => a.sortOrder - b.sortOrder || a.createdAt.localeCompare(b.createdAt) || a.id.localeCompare(b.id),
  );
}

/** Done / scope in percent. Canceled issues are out of scope, as for a project. */
export function milestonePercent(m: Pick<Milestone, 'issueCounts'>): number {
  const c = m.issueCounts ?? { scope: 0, done: 0 };
  return pct(c.done, c.scope);
}

/** Complete when every in-scope issue is done; started when any issue is done or started; else not started. */
export function milestoneStatus(m: Pick<Milestone, 'issueCounts'>): MilestoneStatus {
  const c = m.issueCounts;
  if (!c) return 'unstarted';
  if (c.scope > 0 && c.done >= c.scope) return 'completed';
  if (c.done > 0 || c.started > 0) return 'started';
  return 'unstarted';
}

/** The state type the shared status glyph draws for a milestone status. */
export const MILESTONE_GLYPH: Record<MilestoneStatus, StateType> = {
  unstarted: 'unstarted',
  started: 'started',
  completed: 'completed',
};

/** The glyph colours (the default workflow's: Todo, In Progress, Done). The Paper and Terminal themes draw their own. */
export const MILESTONE_COLOR: Record<MilestoneStatus, string> = {
  unstarted: '#e2e2e2',
  started: '#f2c94c',
  completed: '#5e6ad2',
};

export const MILESTONE_STATUS_NAME: Record<MilestoneStatus, string> = {
  unstarted: 'Not started',
  started: 'In progress',
  completed: 'Complete',
};

/** The current milestone: the first one, in list order, that is not complete. None when all are complete. */
export function currentMilestoneId(list: readonly Milestone[]): string | undefined {
  return sortMilestones(list).find((m) => milestoneStatus(m) !== 'completed')?.id;
}

const STEP = 1000;

/**
 * The sort orders after a move: the list with `id` moved to index `to`, numbered 1000, 2000, ... Only the
 * milestones whose number changes are returned (a PATCH each). Whole numbers, so equal old orders cannot clash.
 */
export function reorderPlan(
  list: readonly Milestone[],
  id: string,
  to: number,
): { id: string; sortOrder: number }[] {
  const sorted = sortMilestones(list);
  const from = sorted.findIndex((m) => m.id === id);
  if (from < 0) return [];
  const next = [...sorted];
  const [m] = next.splice(from, 1);
  next.splice(Math.max(0, Math.min(to, next.length)), 0, m!);
  const out: { id: string; sortOrder: number }[] = [];
  next.forEach((x, i) => {
    const want = (i + 1) * STEP;
    if (x.sortOrder !== want) out.push({ id: x.id, sortOrder: want });
  });
  return out;
}
