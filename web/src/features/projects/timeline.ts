import type { Cycle, Project } from '../../api/types';
import { addDays, healthOf } from './projectsView';

/** LAUN-301 (decisions-T92): the pure parts of the projects timeline. Dates are `YYYY-MM-DD` strings; no clock is read. */

export type Zoom = 'day' | 'week' | 'month' | 'quarter';
export const ZOOMS: Zoom[] = ['day', 'week', 'month', 'quarter'];
export const ZOOM_LABEL: Record<Zoom, string> = {
  day: 'Day',
  week: 'Week',
  month: 'Month',
  quarter: 'Quarter',
};
/** Pixels for one day. */
export const PX_PER_DAY: Record<Zoom, number> = { day: 32, week: 12, month: 3.5, quarter: 1 };

export type TlGroup = 'none' | 'status' | 'lead' | 'initiative';
export const TL_GROUPS: TlGroup[] = ['none', 'status', 'lead', 'initiative'];
export const TL_GROUP_LABEL: Record<TlGroup, string> = {
  none: 'No grouping',
  status: 'Status',
  lead: 'Lead',
  initiative: 'Initiative',
};

export type TlProp = 'milestones' | 'dependencies' | 'lead' | 'priority' | 'status' | 'health';
export const TL_PROPS: { id: TlProp; label: string }[] = [
  { id: 'milestones', label: 'Milestones' },
  { id: 'dependencies', label: 'Dependencies' },
  { id: 'lead', label: 'Lead' },
  { id: 'priority', label: 'Priority' },
  { id: 'status', label: 'Status' },
  { id: 'health', label: 'Health' },
];
export const DEFAULT_TL_PROPS: TlProp[] = ['milestones', 'lead', 'status', 'health'];

const DAY_MS = 86_400_000;
const parse = (day: string): number => {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  return m ? Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) : NaN;
};
/** Whole days from `a` to `b` (negative when b is earlier). */
export const daysBetween = (a: string, b: string): number => Math.round((parse(b) - parse(a)) / DAY_MS);
/** The UTC date of an instant (decisions-T92 #9). */
export const dayOfInstant = (t: string): string => t.slice(0, 10);

export interface Bar {
  /** The first and last day drawn (both included). */
  start: string;
  end: string;
  /** Which of the two dates the project really has. */
  hasStart: boolean;
  hasTarget: boolean;
}

/** The bar of a project (T92 #4), or null when it has no date. `dates` overrides the stored ones (a drag or a pending save). */
export function barOf(
  p: Pick<Project, 'startDate' | 'targetDate'>,
  dates?: { startDate: string | null; targetDate: string | null },
): Bar | null {
  const s = dates ? dates.startDate : p.startDate;
  const t = dates ? dates.targetDate : p.targetDate;
  if (!s && !t) return null;
  const start = s ?? t!;
  const end = t ?? s!;
  return start <= end
    ? { start, end, hasStart: !!s, hasTarget: !!t }
    : { start: end, end: start, hasStart: !!s, hasTarget: !!t };
}

export interface Range {
  from: string;
  to: string;
  days: number;
}

/**
 * The drawn range: earliest to latest date given, plus a margin, always holding `today`. Snapped to the person's first day of the week (`firstDay`, 0 Sunday to 6; default Monday; day, week)
 * or the first of a month (month, quarter) at the start.
 */
export function rangeOf(dates: string[], today: string, zoom: Zoom, firstDay = 1): Range {
  const all = [...dates.filter((d) => !Number.isNaN(parse(d))), today].sort();
  const margin = zoom === 'day' ? 7 : zoom === 'week' ? 14 : zoom === 'month' ? 30 : 90;
  let from = addDays(all[0]!, -margin);
  let to = addDays(all[all.length - 1]!, margin);
  if (zoom === 'day' || zoom === 'week') {
    const dow = (new Date(parse(from)).getUTCDay() - firstDay + 7) % 7; // 0 = the person's first day
    from = addDays(from, -dow);
  } else {
    from = `${from.slice(0, 7)}-01`;
  }
  to = daysBetween(from, to) < 1 ? addDays(from, 1) : to;
  return { from, to, days: daysBetween(from, to) + 1 };
}

/** Left offset in pixels of a day (its left edge). */
export const xOf = (r: Range, day: string, zoom: Zoom): number => daysBetween(r.from, day) * PX_PER_DAY[zoom];
/** Width in pixels of a span of `start`..`end` days, both included. */
export const widthOf = (start: string, end: string, zoom: Zoom): number =>
  (daysBetween(start, end) + 1) * PX_PER_DAY[zoom];

export interface Tick {
  day: string;
  label: string;
  /** A stronger line: a month or a quarter start. */
  major: boolean;
}
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** The axis ticks of a range at a zoom. */
export function ticksOf(r: Range, zoom: Zoom, firstDay = 1): Tick[] {
  const out: Tick[] = [];
  for (let i = 0; i < r.days; i++) {
    const day = addDays(r.from, i);
    const dom = Number(day.slice(8, 10));
    const month = Number(day.slice(5, 7));
    const dow = (new Date(parse(day)).getUTCDay() - firstDay + 7) % 7;
    if (zoom === 'day')
      out.push({ day, label: dom === 1 ? `${dom} ${MONTHS[month - 1]}` : String(dom), major: dom === 1 });
    else if (zoom === 'week') {
      if (dow === 0) out.push({ day, label: `${dom} ${MONTHS[month - 1]}`, major: dom <= 7 });
    } else if (zoom === 'month') {
      if (dom === 1) out.push({ day, label: `${MONTHS[month - 1]} ${day.slice(0, 4)}`, major: month === 1 });
    } else if (dom === 1 && (month - 1) % 3 === 0) {
      out.push({ day, label: `Q${(month - 1) / 3 + 1} ${day.slice(0, 4)}`, major: month === 1 });
    }
  }
  return out;
}

/** Shift a day by `n` days. */
export const shiftDay = (day: string, n: number): string => addDays(day, n);

export type Edge = 'both' | 'start' | 'target';
export interface Dates {
  startDate: string | null;
  targetDate: string | null;
}

/**
 * The new dates after a move of `delta` days (T92 #12, #13). `both` shifts the two dates; `start` / `target` change one.
 * A project with one date moves that one whatever the edge. The start never passes the target (the moved edge stops).
 */
export function moveDates(cur: Dates, edge: Edge, delta: number): Dates {
  const { startDate: s, targetDate: t } = cur;
  if (delta === 0) return cur;
  if (!s || !t) {
    const only = s ?? t;
    if (!only) return cur;
    const moved = shiftDay(only, delta);
    return s ? { startDate: moved, targetDate: null } : { startDate: null, targetDate: moved };
  }
  if (edge === 'both') return { startDate: shiftDay(s, delta), targetDate: shiftDay(t, delta) };
  if (edge === 'start') return { startDate: shiftDay(s, delta) > t ? t : shiftDay(s, delta), targetDate: t };
  return { startDate: s, targetDate: shiftDay(t, delta) < s ? s : shiftDay(t, delta) };
}

export const sameDates = (a: Dates, b: Dates): boolean =>
  a.startDate === b.startDate && a.targetDate === b.targetDate;

/** The PATCH body of a date change: only the fields that differ. */
export function datePatch(from: Dates, to: Dates): { startDate?: string | null; targetDate?: string | null } {
  const o: { startDate?: string | null; targetDate?: string | null } = {};
  if (from.startDate !== to.startDate) o.startDate = to.startDate;
  if (from.targetDate !== to.targetDate) o.targetDate = to.targetDate;
  return o;
}

export interface DependencyEdge {
  blockerId: string;
  blockedId: string;
  /** Names from the edge read, for an end that is not in the drawn rows (the screen reader table). */
  blockerName?: string;
  blockedName?: string;
}

/**
 * The T76 #15 rule, from the dates: violated when the blocked project has a start, the blocker has a target, the start is
 * STRICTLY before the target, and neither project is finished.
 */
export function isViolated(
  blocker: Pick<Project, 'state' | 'targetDate'>,
  blocked: Pick<Project, 'state' | 'startDate'>,
): boolean {
  const done = (s: string) => s === 'completed' || s === 'canceled';
  if (done(blocker.state) || done(blocked.state)) return false;
  return !!blocked.startDate && !!blocker.targetDate && blocked.startDate < blocker.targetDate;
}

export interface CycleBand {
  id: string;
  label: string;
  from: string;
  to: string;
}
/** Cycles as bands from the start day to the end day (T92 #9; the end day is exclusive). */
export function cycleBands(
  cycles: Pick<Cycle, 'id' | 'number' | 'name' | 'startsAt' | 'endsAt'>[],
): CycleBand[] {
  return cycles
    .map((c) => ({
      id: c.id,
      label: `C${c.number}`,
      from: dayOfInstant(c.startsAt),
      // endsAt is exclusive (the next cycle's startsAt): the band ends the day before, so two bands never share a day.
      to: addDays(dayOfInstant(c.endsAt), -1),
    }))
    .map((b) => (b.to < b.from ? { ...b, to: b.from } : b))
    .sort((a, b) => a.from.localeCompare(b.from));
}

export interface TlGroupRows {
  id: string;
  name: string;
  projects: Project[];
}

export interface GroupOptions {
  /** Status id to its place in the org's order (LAUN-369): status groups follow it; unknown ids go last. */
  statusPosition?: Map<string, number>;
  /** Project id to its initiatives, in list order (LAUN-369): a project sits under its FIRST one. */
  initiativesOf?: Map<string, { id: string; name: string }[]>;
}

/** Group rows (T92 #6, LAUN-369); the order inside a group is the order given. An empty group is left out. */
export function groupRows(list: Project[], by: TlGroup, opts: GroupOptions = {}): TlGroupRows[] {
  if (by === 'none') return [{ id: '', name: '', projects: list }];
  const buckets = new Map<string, TlGroupRows>();
  for (const p of list) {
    let key: string;
    let name: string;
    if (by === 'status') {
      key = p.status.id;
      name = p.status.name;
    } else if (by === 'initiative') {
      const first = opts.initiativesOf?.get(p.id)?.[0];
      key = first?.id ?? '';
      name = first?.name ?? 'No initiative';
    } else {
      key = p.lead?.username ?? '';
      name = p.lead?.name ?? 'No lead';
    }
    const g = buckets.get(key) ?? { id: key || 'none', name, projects: [] };
    g.projects.push(p);
    buckets.set(key, g);
  }
  const out = [...buckets.values()];
  if (by === 'status' && opts.statusPosition) {
    const pos = opts.statusPosition;
    const at = (g: TlGroupRows) => pos.get(g.id) ?? Number.MAX_SAFE_INTEGER;
    // Array sort is stable: groups the order does not know keep first-seen order.
    out.sort((a, b) => at(a) - at(b));
  } else if (by === 'initiative') {
    // "No initiative" goes last.
    out.sort((a, b) => Number(a.id === 'none') - Number(b.id === 'none'));
  }
  return out;
}

/** The edges of the per-project reads, once each: `blocks` rows (p blocks other) and `blockedBy` rows (other blocks p). */
export function edgesFromReads(
  reads: {
    projectId: string;
    blocks: { project: { id: string; name?: string } }[];
    blockedBy: { project: { id: string; name?: string } }[];
  }[],
): DependencyEdge[] {
  const seen = new Map<string, DependencyEdge>();
  const out: DependencyEdge[] = [];
  const add = (blockerId: string, blockedId: string, blockerName?: string, blockedName?: string) => {
    const k = `${blockerId}>${blockedId}`;
    const had = seen.get(k);
    if (had) {
      // The same edge from the other end's read: keep any name the first read lacked.
      had.blockerName ??= blockerName;
      had.blockedName ??= blockedName;
      return;
    }
    const e = { blockerId, blockedId, blockerName, blockedName };
    seen.set(k, e);
    out.push(e);
  };
  for (const r of reads) {
    for (const e of r.blocks) add(r.projectId, e.project.id, undefined, e.project.name);
    for (const e of r.blockedBy) add(e.project.id, r.projectId, e.project.name, undefined);
  }
  return out;
}

/** The label of a bar for a screen reader: name, dates, status and health. */
export function barLabel(p: Project, dates: Dates, today: string, fmt: (d: string) => string): string {
  const range =
    dates.startDate && dates.targetDate
      ? `${fmt(dates.startDate)} to ${fmt(dates.targetDate)}`
      : dates.targetDate
        ? `target ${fmt(dates.targetDate)}`
        : dates.startDate
          ? `start ${fmt(dates.startDate)}`
          : 'no dates';
  const h = healthOf({ state: p.state, targetDate: dates.targetDate }, today);
  return `${p.name}, ${range}, status ${p.status.name}, ${h === 'none' ? 'no health data' : h === 'on' ? 'on track' : h === 'risk' ? 'at risk' : 'off track'}`;
}
