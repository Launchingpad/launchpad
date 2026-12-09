import { useCallback, useEffect, useMemo, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useOrgSlug } from '../../api/org';
import { keys } from '../../api/keys';
import type { Issue, Session } from '../../api/types';
import type { components } from '../../api/schema';
import type { Group } from '../../lib/group';
import { NONE_KEY } from '../../lib/group';
import type { SortKey } from './filters';

/**
 * LAUN-289 (decisions-T85-display-options.md): the display options of an issue page that the server table of
 * LAUN-141 cannot hold: more orders, more groupings, show or hide, and the properties of a row and a card.
 * They live in one browser blob per person and org, keyed by the same place as the remembered view.
 * Every read and write can throw: the page then shows the defaults.
 */

export const DISPLAY_PREFIX = 'launchpad.display.v1:';
/** LAUN-365: fired on `window` after the server copy changed the local blob (the storage event is for other tabs). */
export const DISPLAY_EVENT = 'launchpad-display';
export const MAX_PLACES = 100;

/** The order of the issues inside a group. `default` means the Sort control (updated, created, priority, manual). */
export const ORDERS = ['default', 'status', 'dueDate', 'title'] as const;
export type OrderKey = (typeof ORDERS)[number];
export const ORDER_NAMES: Record<OrderKey, string> = {
  default: 'Sort control',
  status: 'Status',
  dueDate: 'Due date',
  title: 'Title',
};

/** Groupings that are display only (no drag). `default` means the group-by of LAUN-171 (the board) or status (the list). */
export const EXTRA_GROUPS = ['default', 'none', 'team', 'parent', 'cycle'] as const;
export type ExtraGroup = (typeof EXTRA_GROUPS)[number];
export const EXTRA_GROUP_NAMES: Record<ExtraGroup, string> = {
  default: 'Default',
  none: 'None',
  team: 'Team',
  parent: 'Parent issue',
  cycle: 'Cycle',
};

/** LAUN-401: board swimlanes (decisions-T141). Display only: each lane is its own row of the board's columns. */
export const LANES = ['none', 'team', 'parent', 'cycle', 'assignee', 'priority'] as const;
export type LaneKind = (typeof LANES)[number];
export const LANE_NAMES: Record<LaneKind, string> = {
  none: 'None',
  team: 'Team',
  parent: 'Parent issue',
  cycle: 'Cycle',
  assignee: 'Assignee',
  priority: 'Priority',
};

export const PROPS = [
  'id',
  'status',
  'priority',
  'assignee',
  'delegate',
  'project',
  'labels',
  'dueDate',
  'estimate',
  'created',
  'updated',
  'cycle',
] as const;
export type DisplayProp = (typeof PROPS)[number];
export const PROP_NAMES: Record<DisplayProp, string> = {
  id: 'ID',
  status: 'Status',
  priority: 'Priority',
  assignee: 'Assignee',
  delegate: 'Delegate',
  project: 'Project',
  labels: 'Labels',
  dueDate: 'Due date',
  estimate: 'Estimate',
  created: 'Created',
  updated: 'Updated',
  cycle: 'Cycle',
};
/** What a row and a card show with no choice made (as before LAUN-289). */
export const DEFAULT_ROW_PROPS: DisplayProp[] = [
  'id',
  'status',
  'priority',
  'assignee',
  'project',
  'labels',
  'updated',
];
export const DEFAULT_CARD_PROPS: DisplayProp[] = ['id', 'priority', 'assignee', 'project', 'labels'];

export const COMPLETED_DAYS = [0, 7, 30, 90] as const;

export interface DisplayOptions {
  order: OrderKey;
  reverse: boolean;
  group: ExtraGroup;
  /** LAUN-401: swimlanes of the board. `none` is the default. */
  lanes: LaneKind;
  hideSubIssues: boolean;
  /** Hide completed or canceled issues finished more than this many days ago. 0: show all. */
  completedDays: number;
  rowProps: DisplayProp[];
  cardProps: DisplayProp[];
}

export const defaultDisplay: DisplayOptions = {
  order: 'default',
  reverse: false,
  group: 'default',
  lanes: 'none',
  hideSubIssues: false,
  completedDays: 0,
  rowProps: DEFAULT_ROW_PROPS,
  cardProps: DEFAULT_CARD_PROPS,
};

const sameList = (a: readonly string[], b: readonly string[]) =>
  a.length === b.length && a.every((x, i) => x === b[i]);

export const isDefaultDisplay = (d: DisplayOptions): boolean =>
  d.order === 'default' &&
  !d.reverse &&
  d.group === 'default' &&
  d.lanes === 'none' &&
  !d.hideSubIssues &&
  d.completedDays === 0 &&
  sameList(d.rowProps, DEFAULT_ROW_PROPS) &&
  sameList(d.cardProps, DEFAULT_CARD_PROPS);

const isRecord = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v);

/** Keep known, unique properties in the canonical order; a stale or hostile value is dropped. */
function cleanProps(v: unknown, fallback: DisplayProp[]): DisplayProp[] {
  if (!Array.isArray(v)) return fallback;
  const known = PROPS.filter((p) => v.includes(p));
  // A list of unknown values only (a stale or hostile blob) is not a choice to hide everything: use the defaults.
  // An empty list is a real choice (every property off).
  return known.length === 0 && v.length > 0 ? fallback : known;
}

export function cleanDisplay(v: unknown): DisplayOptions {
  if (!isRecord(v)) return defaultDisplay;
  const days = typeof v.completedDays === 'number' ? v.completedDays : 0;
  return {
    order: ORDERS.find((o) => o === v.order) ?? 'default',
    reverse: v.reverse === true,
    group: EXTRA_GROUPS.find((g) => g === v.group) ?? 'default',
    lanes: LANES.find((l) => l === v.lanes) ?? 'none',
    hideSubIssues: v.hideSubIssues === true,
    completedDays: COMPLETED_DAYS.find((d) => d === days) ?? 0,
    rowProps: cleanProps(v.rowProps, DEFAULT_ROW_PROPS),
    cardProps: cleanProps(v.cardProps, DEFAULT_CARD_PROPS),
  };
}

type Entries = Record<string, DisplayOptions & { at: number }>;
export const displayKey = (org: string, user: string) => `${DISPLAY_PREFIX}${org}:${user}`;

function readAll(key: string): Entries {
  try {
    const raw = localStorage.getItem(key);
    const v: unknown = raw ? JSON.parse(raw) : {};
    if (!isRecord(v)) return {};
    const out: Entries = {};
    for (const [place, e] of Object.entries(v)) {
      if (!isRecord(e)) continue;
      out[place] = { ...cleanDisplay(e), at: typeof e.at === 'number' && Number.isFinite(e.at) ? e.at : 0 };
    }
    return out;
  } catch {
    return {};
  }
}

export function readDisplay(key: string, place: string): DisplayOptions {
  const e = readAll(key)[place];
  if (!e) return defaultDisplay;
  const { at: _at, ...d } = e;
  void _at;
  return d;
}

/** The time of the last local change of a place's display options; 0 when there is none. */
export function readDisplayAt(key: string, place: string): number {
  return readAll(key)[place]?.at ?? 0;
}

export function saveDisplay(key: string, place: string, d: DisplayOptions, at = Date.now()): void {
  try {
    const all = readAll(key);
    if (isDefaultDisplay(d)) delete all[place];
    else all[place] = { ...d, at };
    const places = Object.keys(all);
    if (places.length > MAX_PLACES)
      places
        .sort((a, b) => all[a]!.at - all[b]!.at)
        .slice(0, places.length - MAX_PLACES)
        .forEach((p) => delete all[p]);
    if (Object.keys(all).length === 0) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify(all));
  } catch {
    /* blocked or full: the choice lasts until the page closes */
  }
}

/** The display options of a place, and the way to change them. Used by `useRememberedView`. */
export function useDisplayOptions(place: string) {
  const org = useOrgSlug();
  const qc = useQueryClient();
  const user = qc.getQueryData<Session | null>(keys.session)?.user.id ?? 'anon';
  const key = displayKey(org, user);
  const [tick, setTick] = useState(0);
  useEffect(() => {
    const on = (e: StorageEvent) => {
      if (e.key === key || e.key === null) {
        setMem({}); // another tab changed it: its value wins
        setTick((t) => t + 1);
      }
    };
    const onSync = () => {
      setMem({});
      setTick((t) => t + 1);
    };
    window.addEventListener('storage', on);
    window.addEventListener(DISPLAY_EVENT, onSync);
    return () => {
      window.removeEventListener('storage', on);
      window.removeEventListener(DISPLAY_EVENT, onSync);
    };
  }, [key]);
  // Kept in memory too: with storage blocked or full the choice still lasts until the page closes.
  const [mem, setMem] = useState<Record<string, DisplayOptions>>({});
  const memKey = `${key}|${place}`;
  const display = useMemo(
    () => mem[memKey] ?? readDisplay(key, place),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [key, place, tick, mem, memKey],
  );
  const setDisplay = useCallback(
    (next: DisplayOptions) => {
      saveDisplay(key, place, next);
      setMem((m) => ({ ...m, [memKey]: next }));
      setTick((t) => t + 1);
    },
    [key, place, memKey],
  );
  const resetDisplay = useCallback(() => setDisplay(defaultDisplay), [setDisplay]);
  return { display, setDisplay, resetDisplay };
}

/* ---- applying the options ---- */

const DAY = 86400000;

/** Sub-issues and old finished issues leave the page. Pure: `now` is given. */
export function filterIssues(issues: Issue[], d: DisplayOptions, now = Date.now()): Issue[] {
  if (!d.hideSubIssues && d.completedDays === 0) return issues;
  const cutoff = now - d.completedDays * DAY;
  return issues.filter((i) => {
    if (d.hideSubIssues && i.parent) return false;
    if (d.completedDays > 0) {
      const done = i.completedAt ?? i.canceledAt;
      if (done) {
        const t = Date.parse(done);
        if (!Number.isNaN(t) && t < cutoff) return false;
      }
    }
    return true;
  });
}

const TYPE_RANK: Record<string, number> = {
  triage: 0,
  backlog: 1,
  unstarted: 2,
  started: 3,
  completed: 4,
  canceled: 5,
};
const byTitle = (a: Issue, b: Issue) =>
  a.title.localeCompare(b.title, undefined, { numeric: true, sensitivity: 'base' });

/** Order the issues of one group. `reverse` flips the result; an issue with no due date stays last in both ways. */
export function orderIssues(
  issues: Issue[],
  d: DisplayOptions,
  /** The position of each state name (the lowest over the teams): the board and the list group by it too. */
  pos?: ReadonlyMap<string, number>,
): Issue[] {
  const dir = d.reverse ? -1 : 1;
  if (d.order === 'default') return d.reverse ? [...issues].reverse() : issues;
  const out = [...issues];
  if (d.order === 'dueDate') {
    return out.sort((a, b) => {
      if (!a.dueDate || !b.dueDate) return Number(!a.dueDate) - Number(!b.dueDate) || byTitle(a, b);
      return dir * a.dueDate.localeCompare(b.dueDate) || byTitle(a, b);
    });
  }
  if (d.order === 'status')
    return out.sort(
      (a, b) =>
        dir * ((TYPE_RANK[a.state.type] ?? 9) - (TYPE_RANK[b.state.type] ?? 9)) ||
        dir * ((pos?.get(a.state.name) ?? 0) - (pos?.get(b.state.name) ?? 0)) ||
        dir * a.state.name.localeCompare(b.state.name) ||
        byTitle(a, b),
    );
  return out.sort((a, b) => dir * byTitle(a, b));
}

export function orderGroups(groups: Group[], d: DisplayOptions, pos?: ReadonlyMap<string, number>): Group[] {
  if (d.order === 'default' && !d.reverse) return groups;
  return groups.map((g) => ({ ...g, issues: orderIssues(g.issues, d, pos) }));
}

/** The names a cycle group needs: the issue holds only the id (LAUN-365). The milestone group is the filter bar's (LAUN-279). */
export interface GroupLookups {
  cycles: ReadonlyMap<string, { name: string; team: string; number: number }>;
}
export const noLookups: GroupLookups = { cycles: new Map() };

export type CycleNames = GroupLookups['cycles'];

/** LAUN-401: the text of the Cycle property: the cycle's name, or the end of its id while the name is not known. */
export function cycleLabel(i: Issue, cycles?: CycleNames): string {
  const c = i.cycleId ? cycles?.get(i.cycleId) : undefined;
  return c ? c.name : `Cycle …${tail(i.cycleId ?? '')}`;
}

/** The end of an id: it keeps the header of a group whose name is not known (yet, or at all) unique and stable. */
const tail = (id: string) => id.replace(/-/g, '').slice(-6);

/** Display-only groups: none, team, parent issue, cycle. Never a drop target (`kind` is absent: see `dragOn`). */
export function extraGroups(
  kind: Exclude<ExtraGroup, 'default'>,
  issues: Issue[],
  lookups: GroupLookups = noLookups,
): Group[] {
  const base = { type: 'unstarted' as const, color: '#8a8f98', plain: true };
  if (kind === 'none') return [{ ...base, key: 'all', name: 'All issues', issues }];
  const map = new Map<string, Group>();
  const teams = new Set(issues.map((i) => i.team.id));
  const idOf = (i: Issue): string | null =>
    kind === 'team' ? i.team.id : kind === 'cycle' ? i.cycleId : (i.parent?.id ?? null);
  const nameOf = (i: Issue): string => {
    if (kind === 'team') return i.team.name;
    if (kind === 'parent') return i.parent ? `${i.parent.identifier} ${i.parent.title}` : 'No parent';
    if (!i.cycleId) return 'No cycle';
    const c = lookups.cycles.get(i.cycleId);
    // No name (not loaded, or the lookup failed or was skipped): a stable header that is still unique.
    if (!c) return `Cycle …${tail(i.cycleId)}`;
    // Cycle numbers repeat across teams: name the team when the page holds more than one.
    return teams.size > 1 ? `${i.team.key} ${c.name}` : c.name;
  };
  for (const i of issues) {
    const key = idOf(i) ?? NONE_KEY;
    let g = map.get(key);
    if (!g) {
      g = { ...base, key, name: nameOf(i), issues: [] };
      map.set(key, g);
    }
    g.issues.push(i);
  }
  // Cycles: newest first.
  // A group with no known name goes after the known ones, ordered by id, so it does not jump around.
  const rank = (g: Group): [number, string, number] => {
    if (kind === 'cycle') {
      const c = lookups.cycles.get(g.key);
      return c ? [0, '', -c.number] : [1, g.key, 0];
    }
    return [0, '', 0];
  };
  return [...map.values()].sort((a, b) => {
    const ra = rank(a);
    const rb = rank(b);
    return (
      Number(a.key === NONE_KEY) - Number(b.key === NONE_KEY) ||
      ra[0] - rb[0] ||
      ra[1].localeCompare(rb[1]) ||
      ra[2] - rb[2] ||
      a.name.localeCompare(b.name, undefined, { numeric: true })
    );
  });
}

/**
 * LAUN-401: split the cards of the board into swimlanes. Team, parent issue and cycle reuse `extraGroups`; assignee
 * and priority are made here. A lane with no cards is not drawn. The order of the lanes is stable: no value last.
 */
export function laneGroups(
  kind: Exclude<LaneKind, 'none'>,
  issues: Issue[],
  lookups: GroupLookups = noLookups,
): Group[] {
  if (kind === 'team' || kind === 'parent' || kind === 'cycle') return extraGroups(kind, issues, lookups);
  const base = { type: 'unstarted' as const, color: '#8a8f98', plain: true };
  const map = new Map<string, Group>();
  for (const i of issues) {
    const key = kind === 'assignee' ? (i.assignee?.id ?? NONE_KEY) : String(i.priority);
    let g = map.get(key);
    if (!g) {
      const name = kind === 'assignee' ? (i.assignee ? i.assignee.name : 'Unassigned') : i.priorityLabel;
      g = { ...base, key, name, issues: [] };
      map.set(key, g);
    }
    g.issues.push(i);
  }
  return [...map.values()].sort((a, b) => {
    if (kind === 'priority') {
      // Urgent (1) to Low (4), then "No priority" (0).
      const pa = Number(a.key) || 9;
      const pb = Number(b.key) || 9;
      return pa - pb;
    }
    return (
      Number(a.key === NONE_KEY) - Number(b.key === NONE_KEY) ||
      a.name.localeCompare(b.name, undefined, { numeric: true })
    );
  });
}

/** LAUN-365: the estimate points of a group. Issues with no estimate add nothing. */
export const estimateTotal = (issues: readonly Issue[]): number =>
  issues.reduce((n, i) => n + (i.estimate ?? 0), 0);

/* ---- the server copy (LAUN-365, decisions-T130) ---- */

/** The wire form: only what differs from the defaults; `{}` is all defaults. A list is sent only when it was chosen. */
export function toServerDisplay(d: DisplayOptions): ViewDisplayWire {
  const o: ViewDisplayWire = {};
  if (d.order !== 'default') o.order = d.order;
  if (d.reverse) o.reverse = true;
  if (d.group !== 'default') o.group = d.group;
  if (d.lanes !== 'none') o.lanes = d.lanes;
  if (d.hideSubIssues) o.hideSubIssues = true;
  if (d.completedDays) o.completedDays = d.completedDays as 7 | 30 | 90;
  if (!sameList(d.rowProps, DEFAULT_ROW_PROPS)) o.rowProps = [...d.rowProps];
  if (!sameList(d.cardProps, DEFAULT_CARD_PROPS)) o.cardProps = [...d.cardProps];
  return o;
}
type ViewDisplayWire = components['schemas']['ViewDisplay'];

/** What a stored server value (or a saved view's `display`) means here: a value the web does not know is dropped. */
export const fromServerDisplay = (v: unknown): DisplayOptions => cleanDisplay(v);

/**
 * LAUN-365: merge the server's display options into the local blob. The newer time wins per place (the server's
 * `at` is the time of its last write of any field; a PUT always carries the display that the sender holds).
 * A place only this device holds, or holds newer, comes back in `push`. Pure apart from localStorage.
 * A server `display` of null (or absent: an older server) means NEVER SYNCED: no device wrote display options for
 * the place, so it says nothing and never clears a local choice. A device that holds a non-default choice pushes it
 * (the upgrade case: a step-1 user's local options survive the first sync). `{}` is a real write of the defaults.
 */
export function reconcileDisplay(
  key: string,
  server: { place: string; display?: unknown; at: number }[],
): { changed: boolean; push: string[] } {
  const all = readAll(key);
  const seen = new Set<string>();
  const push: string[] = [];
  let changed = false;
  for (const s of server) {
    seen.add(s.place);
    const local = all[s.place];
    if (s.display === null || s.display === undefined) {
      if (local) push.push(s.place);
      continue;
    }
    const localAt = local ? local.at : -1;
    const remote = fromServerDisplay(s.display);
    if (s.at > localAt) {
      const same = local ? sameDisplay(local, remote) : isDefaultDisplay(remote);
      if (same) continue;
      changed = true;
      if (isDefaultDisplay(remote)) delete all[s.place];
      else all[s.place] = { ...remote, at: s.at };
    } else if (s.at < localAt && local && !sameDisplay(local, remote)) push.push(s.place);
  }
  for (const place of Object.keys(all)) if (!seen.has(place)) push.push(place);
  if (changed) writeAllEntries(key, all);
  return { changed, push };
}

const sameDisplay = (a: DisplayOptions, b: DisplayOptions): boolean =>
  JSON.stringify(toServerDisplay(a)) === JSON.stringify(toServerDisplay(b));

function writeAllEntries(key: string, all: Entries): void {
  try {
    if (Object.keys(all).length === 0) localStorage.removeItem(key);
    else localStorage.setItem(key, JSON.stringify(all));
  } catch {
    /* blocked or full */
  }
}

/** The name the hints use for the order in force. */
export function orderName(sort: SortKey, d: DisplayOptions, names: Record<SortKey, string>): string {
  return d.order !== 'default' ? ORDER_NAMES[d.order] : names[sort];
}
