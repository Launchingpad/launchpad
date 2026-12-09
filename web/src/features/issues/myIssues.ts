import type { Issue } from '../../api/types';
import type { Group } from '../../lib/group';
import { sortByPriority } from '../../lib/group';
import type { IssueApiQuery, SortKey } from './filters';

// LAUN-292 (decisions-T61): the My Issues tabs and the focus order of the Assigned tab.

/** Used when the focus reads failed: every issue falls to its state group. */
export const NO_FOCUS: FocusSets = { blocked: new Set(), cycle: new Set() };

export const MY_TABS = ['assigned', 'created', 'subscribed', 'activity'] as const;
export type MyTab = (typeof MY_TABS)[number];

export const MY_TAB_NAMES: Record<MyTab, string> = {
  assigned: 'Assigned',
  created: 'Created',
  subscribed: 'Subscribed',
  activity: 'Activity',
};

export const isMyTab = (v: string | undefined): v is MyTab => MY_TABS.includes(v as MyTab);

/** The place of a tab's remembered layout and sort. Assigned keeps the old `mine` place. */
export const myPlace = (tab: MyTab): string => (tab === 'assigned' ? 'mine' : `mine:${tab}`);

const TAB_PREFIX = 'launchpad.mytab.v1:';
const tabKey = (org: string, user: string) => `${TAB_PREFIX}${org}:${user}`;

/** The last tab of this person in this org, on this device. A bad or missing value is Assigned. */
export function readMyTab(org: string, user: string): MyTab {
  try {
    const v = localStorage.getItem(tabKey(org, user)) ?? undefined;
    return isMyTab(v) ? v : 'assigned';
  } catch {
    return 'assigned';
  }
}

export function saveMyTab(org: string, user: string, tab: MyTab): void {
  try {
    localStorage.setItem(tabKey(org, user), tab);
  } catch {
    /* a full or blocked store: the tab is not remembered */
  }
}

/** The extra API parameters of a tab. Assigned is the list with `assignee=me` (the page locks it). */
export function tabQuery(tab: MyTab): Partial<IssueApiQuery> {
  switch (tab) {
    case 'created':
      return { createdBy: 'me' };
    case 'subscribed':
      return { subscriber: 'me' };
    case 'activity':
      return { involved: 'me' };
    default:
      return {};
  }
}

/** Ids of the caller's assigned issues that are blocked, and that sit in an active cycle (the server says so). */
export interface FocusSets {
  blocked: ReadonlySet<string>;
  cycle: ReadonlySet<string>;
}

export const FOCUS_GROUPS = [
  'Urgent',
  'Blocked',
  'Current cycle',
  'Active',
  'Triage',
  'Backlog',
  'Done',
] as const;
export type FocusName = (typeof FOCUS_GROUPS)[number];

/** The first group of the order that holds the issue. Done and canceled work is only ever Done. */
export function focusGroupOf(i: Issue, sets: FocusSets): FocusName {
  const t = i.state.type;
  if (t === 'completed' || t === 'canceled') return 'Done';
  if (i.priority === 1) return 'Urgent';
  if (sets.blocked.has(i.id)) return 'Blocked';
  if (sets.cycle.has(i.id)) return 'Current cycle';
  if (t === 'started') return 'Active';
  if (t === 'triage') return 'Triage';
  return 'Backlog'; // backlog and unstarted
}

/** Groups in focus order; a group with no issue is left out. Each group keeps the order the list has (or priority). */
export function groupByFocus(issues: Issue[], sets: FocusSets, sort: SortKey): Group[] {
  const by = new Map<FocusName, Issue[]>();
  for (const i of issues) {
    const n = focusGroupOf(i, sets);
    by.set(n, [...(by.get(n) ?? []), i]);
  }
  const out: Group[] = [];
  for (const name of FOCUS_GROUPS) {
    const list = by.get(name);
    if (!list?.length) continue;
    out.push({
      key: `focus:${name}`,
      name,
      type:
        name === 'Done'
          ? 'completed'
          : name === 'Triage'
            ? 'triage'
            : name === 'Backlog'
              ? 'backlog'
              : 'started',
      color: 'var(--muted)',
      plain: true,
      issues: sort === 'priority' ? sortByPriority(list) : list,
    });
  }
  return out;
}
