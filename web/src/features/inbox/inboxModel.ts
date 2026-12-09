import type { InboxNotification, NameDisplay } from '../../api/types';
import { personName } from '../../lib/prefs';
import type { InboxFilter } from '../../api/notifications';

/** "Someone" stands in for a move made by GitLab, by the system, or by a user who was removed. */
const NOBODY = 'Someone';

/** One line under the issue title, in the style of Linear's inbox: who did what. No comment text (decisions-T13 #29). */
export function summary(n: InboxNotification, mode: NameDisplay = 'full'): string {
  const who = personName(n.actor, mode) || null;
  const by = who ?? NOBODY;
  switch (n.kind) {
    case 'assigned':
      return `${by} assigned this to you`;
    case 'mention':
      return `${by} mentioned you`;
    case 'comment':
      return `${by} commented`;
    case 'new_issue':
      return `${by} created this issue`;
    case 'state_change': {
      const { fromStateName: from, toStateName: to } = n.data;
      const move = from && to ? `from ${from} to ${to}` : to ? `to ${to}` : '';
      return who ? `${who} moved this ${move}`.trim() : `Moved ${move}`.trim();
    }
    case 'project_update_due':
      return 'A project update is due';
    case 'project_follow':
      return followSummary(n, by);
    case 'change_request':
      // A fixed sentence per outcome: no title, no host text (decisions-T68).
      switch (n.data.outcome) {
        case 'approved':
          return 'A linked change request was approved';
        case 'changes_requested':
          return 'Changes were requested on a linked change request';
        case 'merged':
          return 'A linked change request was merged';
        case 'closed':
          return 'A linked change request was closed';
        default:
          return 'A linked change request was updated';
      }
    case 'pulse_summary':
      return pulseSummary(n);
    case 'reminder':
      return 'Reminder';
    case 'document_update':
      // LAUN-395: fixed words; the document title is on the row, never the edit or the comment text.
      return n.data.what === 'comment' ? `${by} commented on this document` : `${by} edited this document`;
    default:
      return `${by} updated this`;
  }
}

/** The line of a pulse_summary row (LAUN-296): two counts, no project and no text. */
function pulseSummary(n: InboxNotification): string {
  const u = n.data.updates ?? 0;
  const p = n.data.projects ?? 0;
  const period = n.data.weekly ? 'this week' : 'since the last summary';
  return `${u} project ${u === 1 ? 'update' : 'updates'} ${period} from ${p} ${p === 1 ? 'project' : 'projects'}`;
}

/** The line of a project_follow row (LAUN-277): fixed words, the project is named in the row. */
function followSummary(n: InboxNotification, by: string): string {
  const project = n.project?.name ?? 'a project';
  switch (n.data.what) {
    case 'new_issue':
      return `${by} added an issue to ${project}`;
    case 'issue_closed':
      return `${by} ${n.data.stateType === 'canceled' ? 'canceled' : 'completed'} an issue in ${project}`;
    case 'update':
      return `${by} posted an update on ${project}`;
    case 'description':
      return `${by} changed the description of ${project}`;
    default:
      return `${by} changed ${project}`;
  }
}

/** Where a row leads and how it is named: an issue (identifier and title), a project (LAUN-196, LAUN-277) or a document reminder (LAUN-293). */
export function target(n: InboxNotification, org: string): { to: string; ident: string; title: string } {
  if (n.issue)
    return { to: `/${org}/issue/${n.issue.identifier}`, ident: n.issue.identifier, title: n.issue.title };
  if (n.project) return { to: `/${org}/projects/${n.project.id}`, ident: 'Project', title: n.project.name };
  if (n.kind === 'pulse_summary')
    return { to: `/${org}/pulse`, ident: 'Pulse', title: n.data.weekly ? 'Weekly summary' : 'Daily summary' };
  // The document page (LAUN-381) is the target of a reminder and of a document_update row.
  if (n.document)
    return { to: `/${org}/documents/${n.document.id}`, ident: 'Document', title: n.document.title };
  return { to: `/${org}/inbox`, ident: 'Notification', title: '' };
}

export function parseFilter(v: string | null): InboxFilter {
  return v === 'all' || v === 'archived' || v === 'snoozed' ? v : 'unread';
}

export const FILTER_LABEL: Record<InboxFilter, string> = {
  unread: 'Unread',
  all: 'All',
  archived: 'Archived',
  snoozed: 'Snoozed',
};

export const EMPTY: Record<InboxFilter, { title: string; text: string }> = {
  unread: { title: 'You are all caught up', text: 'New activity on your issues shows here.' },
  all: {
    title: 'No notifications yet',
    text: 'You hear about assignments, mentions, comments and state changes.',
  },
  archived: { title: 'Nothing archived', text: 'Archived notifications show here.' },
  snoozed: { title: 'Nothing snoozed', text: 'Snoozed notifications wait here until their time.' },
};

/** The badge text: no more than two digits and a plus. */
export function badgeText(count: number): string {
  return count > 99 ? '99+' : String(count);
}

// ---------- LAUN-294 (decisions-T82): scope, display options, search, grouping ----------

export type Kind = InboxNotification['kind'];
export const KINDS: Kind[] = [
  'assigned',
  'mention',
  'comment',
  'state_change',
  'new_issue',
  'project_update_due',
  'change_request',
  'project_follow',
  'reminder',
  'pulse_summary',
  'document_update',
];
export const KIND_LABEL: Record<Kind, string> = {
  assigned: 'Assignment',
  mention: 'Mention',
  comment: 'Comment',
  state_change: 'State change',
  new_issue: 'New issue',
  project_update_due: 'Project update due',
  change_request: 'Change request',
  project_follow: 'Followed project',
  reminder: 'Reminder',
  pulse_summary: 'Pulse summary',
  document_update: 'Document update',
};

export type Scope = 'all' | 'priority';
export const SCOPE_LABEL: Record<Scope, string> = { priority: 'Priority', all: 'All activity' };
export type GroupBy = 'none' | 'issue' | 'type' | 'day';
export const GROUP_LABEL: Record<GroupBy, string> = {
  none: 'None',
  issue: 'Issue',
  type: 'Type',
  day: 'Day',
};
export type BadgeMode = 'count' | 'dot' | 'off';
export const BADGE_LABEL: Record<BadgeMode, string> = { count: 'Count', dot: 'Dot', off: 'Off' };

export interface InboxPrefs {
  scope: Scope;
  priorityKinds: Kind[];
  unreadFirst: boolean;
  groupBy: GroupBy;
  badge: BadgeMode;
}

export const DEFAULT_PREFS: InboxPrefs = {
  scope: 'all',
  priorityKinds: ['assigned', 'mention'],
  unreadFirst: false,
  groupBy: 'none',
  badge: 'count',
};

const PREFS_PREFIX = 'launchpad.inbox.v1:';
export const prefsKey = (org: string, user: string) => `${PREFS_PREFIX}${org}:${user}`;

/** Read a stored value; anything unknown falls back to the default (decisions-T82 #2). */
export function parsePrefs(raw: string | null): InboxPrefs {
  if (!raw) return DEFAULT_PREFS;
  try {
    return normalizePrefs(JSON.parse(raw));
  } catch {
    return DEFAULT_PREFS;
  }
}

/** Make a value of unknown shape (storage, or the server) into prefs; a field that is not known is its default. */
export function normalizePrefs(p: unknown): InboxPrefs {
  if (typeof p !== 'object' || p === null) return DEFAULT_PREFS;
  const v = p as Partial<Record<keyof InboxPrefs, unknown>>;
  const kinds = Array.isArray(v.priorityKinds)
    ? KINDS.filter((k) => (v.priorityKinds as unknown[]).includes(k))
    : DEFAULT_PREFS.priorityKinds;
  return {
    scope: v.scope === 'priority' ? 'priority' : 'all',
    priorityKinds: kinds,
    unreadFirst: v.unreadFirst === true,
    groupBy: v.groupBy === 'issue' || v.groupBy === 'type' || v.groupBy === 'day' ? v.groupBy : 'none',
    badge: v.badge === 'dot' || v.badge === 'off' ? v.badge : 'count',
  };
}

/**
 * The words the server gets: at most 8 words and 200 bytes, no control character (the server answers 400
 * otherwise). The page itself still narrows the loaded rows with every word.
 */
export function serverQuery(q: string): string {
  let out = q
    // eslint-disable-next-line no-control-regex -- control characters are the point
    .replace(/[\u0000-\u001f\u007f-\u009f]/g, ' ')
    .trim()
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 8)
    .join(' ');
  const enc = new TextEncoder();
  while (enc.encode(out).length > 200) out = out.slice(0, -1);
  return out.trim();
}

/** The priority words of an issue, as the server searches them (LAUN-362). */
const PRIORITY_WORD = [undefined, 'urgent', 'high', 'medium', 'low'];

/** Does the row match the search words? Every word must be found (title, identifier, type, team, state, priority, assignee, actor). */
export function matchesQuery(n: InboxNotification, q: string): boolean {
  const words = q.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return true;
  const hay = [
    n.issue?.title,
    n.issue?.identifier,
    n.issue?.teamKey,
    n.issue?.stateName,
    n.issue ? PRIORITY_WORD[n.issue.priority] : undefined,
    n.issue?.assignee?.name,
    n.issue?.assignee?.username,
    n.project?.name,
    KIND_LABEL[n.kind],
    n.kind,
    n.actor?.name,
    n.actor?.username,
  ]
    .filter(Boolean)
    .join('\n')
    .toLowerCase();
  return words.every((w) => hay.includes(w));
}

export interface RowGroup {
  key: string;
  label: string;
  rows: InboxNotification[];
}

export interface ViewOptions {
  scope: Scope;
  priorityKinds: Kind[];
  unreadFirst: boolean;
  groupBy: GroupBy;
  query: string;
}

const newest = (a: InboxNotification, b: InboxNotification) => b.createdAt.localeCompare(a.createdAt);
const localDay = (iso: string) => {
  const d = new Date(iso);
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
};

/** Filter, sort and group the loaded rows. The shown order is the order of `groups` (J and K follow it). */
export function arrange(
  rows: InboxNotification[],
  v: ViewOptions,
): { rows: InboxNotification[]; groups: RowGroup[] | null; hidden: boolean } {
  let list = rows;
  if (v.scope === 'priority') list = list.filter((n) => v.priorityKinds.includes(n.kind));
  if (v.query.trim()) list = list.filter((n) => matchesQuery(n, v.query));
  const hidden = list.length === 0 && rows.length > 0;
  const sorter = (a: InboxNotification, b: InboxNotification) => {
    if (v.unreadFirst) {
      const d = Number(b.readAt === null) - Number(a.readAt === null);
      if (d !== 0) return d;
    }
    return newest(a, b);
  };
  list = [...list].sort(sorter);
  if (v.groupBy === 'none') return { rows: list, groups: null, hidden };
  const map = new Map<string, RowGroup>();
  for (const n of list) {
    let key: string;
    let label: string;
    if (v.groupBy === 'type') {
      key = n.kind;
      label = KIND_LABEL[n.kind];
    } else if (v.groupBy === 'day') {
      key = localDay(n.createdAt);
      label = new Date(n.createdAt).toLocaleDateString(undefined, {
        weekday: 'short',
        day: 'numeric',
        month: 'short',
        year: 'numeric',
      });
    } else {
      key = n.issue ? `i:${n.issue.id}` : n.project ? `p:${n.project.id}` : 'none';
      label = n.issue ? `${n.issue.identifier} ${n.issue.title}` : (n.project?.name ?? 'Other');
    }
    const g = map.get(key) ?? { key, label, rows: [] };
    g.rows.push(n);
    map.set(key, g);
  }
  const groups = [...map.values()];
  if (v.groupBy === 'type')
    groups.sort((a, b) => KINDS.indexOf(a.rows[0]!.kind) - KINDS.indexOf(b.rows[0]!.kind));
  else if (v.groupBy === 'day') groups.sort((a, b) => b.key.localeCompare(a.key));
  // Issue groups keep first-seen order: the group of the newest row first (or the first unread one, when unread first).
  return { rows: groups.flatMap((g) => g.rows), groups, hidden };
}

/** Is the list cut by the Priority scope or by search words? Then "mark all read" acts on the shown rows only. */
export const isFiltered = (v: Pick<ViewOptions, 'scope' | 'query'>): boolean =>
  v.scope === 'priority' || v.query.trim() !== '';
