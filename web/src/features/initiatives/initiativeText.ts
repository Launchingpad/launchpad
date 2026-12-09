import { ApiError } from '../../api/errors';
import type { Initiative } from '../../api/initiatives';

/** A fixed sentence for a failed initiative write. No server text reaches the screen (LAUN-271). */
export function initiativeError(err: unknown, what = 'save the initiative'): string {
  if (!(err instanceof ApiError)) return `Could not ${what}. Try again.`;
  switch (err.status) {
    case 0:
      return 'Could not reach the server. Check your connection and try again.';
    case 400:
      return 'The server did not accept this. Check the fields and try again.';
    case 401:
      return 'You are signed out. Sign in again.';
    case 403:
      return 'You need admin access to change initiatives.';
    case 404:
      return 'The server cannot find this initiative. Reload the page.';
    case 409:
      return err.code === 'version_conflict'
        ? 'Someone changed this initiative at the same time. Reload the page and try again.'
        : 'The server refused this change. Reload the page and try again.';
    case 429:
      return 'Too many requests. Wait a moment and try again.';
    default:
      return `Could not ${what}. Try again.`;
  }
}

/** Done over scope, in whole percent. An initiative with no scope has no progress. */
export function initiativeProgress(i: Pick<Initiative, 'rollup'>): {
  done: number;
  scope: number;
  pct: number;
} {
  const { done, scope } = i.rollup.issueCounts;
  return { done, scope, pct: scope <= 0 ? 0 : Math.min(100, Math.round((done / scope) * 100)) };
}

export type GroupBy = 'status' | 'owner' | 'targetDate';

export interface InitiativeGroup {
  key: string;
  title: string;
  items: Initiative[];
}

const STATUS_ORDER = ['active', 'planned', 'proposed', 'completed', 'canceled'] as const;
const STATUS_TITLE: Record<string, string> = {
  active: 'Active',
  planned: 'Planned',
  proposed: 'Proposed',
  completed: 'Completed',
  canceled: 'Canceled',
};

/** The quarter of a day (`2026-11-20` -> `2026 Q4`). */
export function quarterOf(day: string): string {
  const m = /^(\d{4})-(\d{2})-/.exec(day);
  if (!m) return 'No target date';
  return `${m[1]} Q${Math.floor((Number(m[2]) - 1) / 3) + 1}`;
}

/** Group the loaded initiatives. Inside a group the order is the server's (most recently updated first). */
export function groupInitiatives(items: readonly Initiative[], by: GroupBy): InitiativeGroup[] {
  const map = new Map<string, InitiativeGroup>();
  const add = (key: string, title: string, i: Initiative) => {
    const g = map.get(key) ?? { key, title, items: [] };
    g.items.push(i);
    map.set(key, g);
  };
  for (const i of items) {
    if (by === 'status') add(i.status, STATUS_TITLE[i.status] ?? i.status, i);
    else if (by === 'owner') add(i.owner ? `u:${i.owner.id}` : 'none', i.owner?.name ?? 'No owner', i);
    else
      add(
        i.targetDate ? quarterOf(i.targetDate) : 'none',
        i.targetDate ? quarterOf(i.targetDate) : 'No target date',
        i,
      );
  }
  const groups = [...map.values()];
  if (by === 'status') {
    groups.sort((a, b) => STATUS_ORDER.indexOf(a.key as never) - STATUS_ORDER.indexOf(b.key as never));
  } else {
    // Named groups A to Z (a quarter sorts as text), the "none" group last.
    groups.sort((a, b) => (a.key === 'none' ? 1 : b.key === 'none' ? -1 : a.title.localeCompare(b.title)));
  }
  return groups;
}

/** A target date in the past, on an initiative that is still open. */
export function overdue(i: Pick<Initiative, 'targetDate' | 'status'>, today: string): boolean {
  return !!i.targetDate && i.status !== 'completed' && i.status !== 'canceled' && i.targetDate < today;
}

/** The most levels a tree of initiatives may have (decisions-T145 #2); the server checks it again. */
export const MAX_INITIATIVE_DEPTH = 5;

/** One row of the nested list: the initiative, its depth inside the list (0 at the top) and how many children it has in the list. */
export interface InitiativeRow {
  initiative: Initiative;
  depth: number;
  children: number;
}

/**
 * Lay out the items of one list as a tree (LAUN-273). A child stands under its parent when the parent is in the
 * same list; otherwise it stands at the top (the parent may be in another group, archived and not loaded, or hidden
 * from this person). A parent in `collapsed` hides its descendants. The order inside each level is the list's order.
 */
export function nestInitiatives(
  items: readonly Initiative[],
  collapsed: ReadonlySet<string>,
): InitiativeRow[] {
  const ids = new Set(items.map((i) => i.id));
  const kids = new Map<string, Initiative[]>();
  const tops: Initiative[] = [];
  for (const i of items) {
    if (i.parentId && i.parentId !== i.id && ids.has(i.parentId)) {
      kids.set(i.parentId, [...(kids.get(i.parentId) ?? []), i]);
    } else {
      tops.push(i);
    }
  }
  const out: InitiativeRow[] = [];
  const seen = new Set<string>();
  const walk = (i: Initiative, depth: number) => {
    if (seen.has(i.id)) return;
    seen.add(i.id);
    const ch = kids.get(i.id) ?? [];
    out.push({ initiative: i, depth, children: ch.length });
    if (!collapsed.has(i.id)) for (const c of ch) walk(c, depth + 1);
  };
  for (const t of tops) walk(t, 0);
  return out;
}

/** The ids below `id` in the loaded list (children, their children, and so on). */
function descendantIds(all: readonly Initiative[], id: string): Set<string> {
  const kids = new Map<string, string[]>();
  for (const i of all) if (i.parentId) kids.set(i.parentId, [...(kids.get(i.parentId) ?? []), i.id]);
  const out = new Set<string>();
  const stack = [...(kids.get(id) ?? [])];
  while (stack.length) {
    const next = stack.pop() as string;
    if (out.has(next)) continue;
    out.add(next);
    stack.push(...(kids.get(next) ?? []));
  }
  return out;
}

/**
 * The initiatives an initiative may sit under: not itself, not one of its own sub-initiatives, and not so deep
 * that the tree (with everything under `selfId`) would pass the level limit. Built from the loaded list; the server
 * checks again, and a hidden sub-initiative can still make it refuse (decisions-T145 #3, #4).
 */
export function parentOptions(all: readonly Initiative[], selfId?: string): Initiative[] {
  const byId = new Map(all.map((i) => [i.id, i]));
  const depthOf = (id: string): number => {
    let depth = 1;
    const seen = new Set<string>();
    for (let cur = byId.get(id); cur?.parentId && byId.has(cur.parentId) && !seen.has(cur.id); depth++) {
      seen.add(cur.id);
      cur = byId.get(cur.parentId);
    }
    return depth;
  };
  const below = selfId ? descendantIds(all, selfId) : new Set<string>();
  const height = selfId ? Math.max(1, ...[...below].map((d) => depthOf(d) - depthOf(selfId) + 1), 1) : 1;
  return all.filter(
    (i) =>
      i.id !== selfId && !below.has(i.id) && !i.archivedAt && depthOf(i.id) + height <= MAX_INITIATIVE_DEPTH,
  );
}

const COLLAPSED_KEY = 'launchpad.initiatives.collapsed.v1';
const MAX_COLLAPSED = 500;

/** The ids of the initiatives folded in the list, per organisation; kept on this device only (LAUN-273). */
export function readCollapsed(org: string): Set<string> {
  try {
    const raw: unknown = JSON.parse(localStorage.getItem(`${COLLAPSED_KEY}:${org}`) ?? '[]');
    return new Set(Array.isArray(raw) ? raw.filter((x): x is string => typeof x === 'string') : []);
  } catch {
    return new Set();
  }
}

export function writeCollapsed(org: string, ids: ReadonlySet<string>): void {
  try {
    localStorage.setItem(`${COLLAPSED_KEY}:${org}`, JSON.stringify([...ids].slice(-MAX_COLLAPSED)));
  } catch {
    // A full or blocked store only costs the memory of the fold.
  }
}
