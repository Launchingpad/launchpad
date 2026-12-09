import type { components } from '../../api/schema';
import type { FilterRule } from '../issues/advancedFilter';

// LAUN-304 (docs/internal/decisions-T101-insights.md): the pure parts of the Insights page.

export type Insights = components['schemas']['Insights'];
export type InsightStats = components['schemas']['InsightStats'];
export type InsightSlice = components['schemas']['InsightSlice'];
export type InsightSegment = components['schemas']['InsightSegment'];
export type InsightPoint = components['schemas']['InsightPoint'];

export type Measure = Insights['measure'];
export const MEASURES: { id: Measure; label: string }[] = [
  { id: 'count', label: 'Issue count' },
  { id: 'estimate', label: 'Effort (estimate points)' },
  { id: 'cycleTime', label: 'Cycle time (started to done)' },
  { id: 'leadTime', label: 'Lead time (created to done)' },
  { id: 'triageTime', label: 'Triage time (created to leaving Triage)' },
  { id: 'age', label: 'Issue age (open issues)' },
];

export type Dim =
  | 'team'
  | 'state'
  | 'stateType'
  | 'assignee'
  | 'creator'
  | 'label'
  | 'project'
  | 'milestone'
  | 'cycle'
  | 'priority'
  | 'created'
  | 'completed';
export const DIMS: { id: Dim; label: string }[] = [
  { id: 'team', label: 'Team' },
  { id: 'state', label: 'Status' },
  { id: 'stateType', label: 'Status type' },
  { id: 'assignee', label: 'Assignee' },
  { id: 'creator', label: 'Creator' },
  { id: 'label', label: 'Label' },
  { id: 'project', label: 'Project' },
  { id: 'milestone', label: 'Milestone' },
  { id: 'cycle', label: 'Cycle' },
  { id: 'priority', label: 'Priority' },
  { id: 'created', label: 'Created (period)' },
  { id: 'completed', label: 'Completed (period)' },
];
export const isTimeDim = (d: string): boolean => d === 'created' || d === 'completed';
export const isTimeMeasure = (m: Measure): boolean => m !== 'count' && m !== 'estimate';

export const STATE_TYPES = ['triage', 'backlog', 'unstarted', 'started', 'completed', 'canceled'] as const;
export type Bucket = 'day' | 'week' | 'month';

/** The page state: it lives in the URL, so a view can be shared (and a dashboard can store the query). */
export interface InsightsState {
  measure: Measure;
  slice: Dim | 'none';
  segment: Dim | 'none';
  bucket: Bucket;
  cumulative: boolean;
  /** LAUN-426: the burn-up view (scope and done lines, two cumulative calls); count or estimate only. */
  burnup: boolean;
  team?: string;
  stateType: string[];
  priority?: number;
  label?: string;
  project?: string;
  createdFrom?: string;
  createdTo?: string;
  completedFrom?: string;
  completedTo?: string;
  includeArchived: boolean;
}

export const defaultState: InsightsState = {
  measure: 'count',
  slice: 'stateType',
  segment: 'none',
  bucket: 'week',
  cumulative: false,
  burnup: false,
  stateType: [],
  includeArchived: false,
};

const oneOf = <T extends string>(v: string | null, all: readonly T[]): T | undefined =>
  all.find((a) => a === v);
const day = (v: string | null): string | undefined => (v && /^\d{4}-\d{2}-\d{2}$/.test(v) ? v : undefined);

export function parseState(sp: URLSearchParams): InsightsState {
  const dims = DIMS.map((d) => d.id);
  const slice = sp.has('slice') ? (oneOf(sp.get('slice'), [...dims, 'none']) ?? 'stateType') : 'stateType';
  let segment = oneOf(sp.get('segment'), [...dims, 'none']) ?? 'none';
  if (segment === slice) segment = 'none';
  const p = sp.get('priority');
  const pr = p === null || p === '' ? undefined : Number(p);
  const measure =
    oneOf(
      sp.get('measure'),
      MEASURES.map((m) => m.id),
    ) ?? 'count';
  const st: InsightsState = {
    measure,
    slice,
    segment,
    bucket: oneOf(sp.get('bucket'), ['day', 'week', 'month'] as const) ?? 'week',
    cumulative: sp.get('cumulative') === 'true' && isTimeDim(slice) && !isTimeMeasure(measure),
    burnup: sp.get('burnup') === 'true' && !isTimeMeasure(measure),
    team: sp.get('team') || undefined,
    stateType: (sp.get('stateType') ?? '')
      .split(',')
      .filter((s): s is (typeof STATE_TYPES)[number] => (STATE_TYPES as readonly string[]).includes(s)),
    priority: pr !== undefined && Number.isInteger(pr) && pr >= 0 && pr <= 4 ? pr : undefined,
    label: sp.get('label') || undefined,
    project: sp.get('project') || undefined,
    createdFrom: day(sp.get('createdFrom')),
    createdTo: day(sp.get('createdTo')),
    completedFrom: day(sp.get('completedFrom')),
    completedTo: day(sp.get('completedTo')),
    includeArchived: sp.get('includeArchived') === 'true',
  };
  return st;
}

/** The query string of both the page URL and `GET /insights` (they are the same names); defaults are left out. */
export function writeState(s: InsightsState): URLSearchParams {
  const sp = new URLSearchParams();
  if (s.measure !== 'count') sp.set('measure', s.measure);
  if (s.slice !== 'stateType') sp.set('slice', s.slice);
  if (s.segment !== 'none') sp.set('segment', s.segment);
  if (isTimeDim(s.slice) || isTimeDim(s.segment) || (s.burnup && !isTimeMeasure(s.measure))) {
    if (s.bucket !== 'week') sp.set('bucket', s.bucket);
  }
  if (s.cumulative && isTimeDim(s.slice) && !isTimeMeasure(s.measure)) sp.set('cumulative', 'true');
  if (s.burnup && !isTimeMeasure(s.measure)) sp.set('burnup', 'true');
  if (s.team) sp.set('team', s.team);
  if (s.stateType.length) sp.set('stateType', s.stateType.join(','));
  if (s.priority !== undefined) sp.set('priority', String(s.priority));
  if (s.label) sp.set('label', s.label);
  if (s.project) sp.set('project', s.project);
  for (const k of ['createdFrom', 'createdTo', 'completedFrom', 'completedTo'] as const) {
    if (s[k]) sp.set(k, s[k]!);
  }
  if (s.includeArchived) sp.set('includeArchived', 'true');
  return sp;
}

/** The API query: the same names, with the slice always sent and points asked for the time measures. */
export function toApiQuery(s: InsightsState): Record<string, string | boolean> {
  const q: Record<string, string | boolean> = { measure: s.measure, slice: s.slice };
  if (s.segment !== 'none') q.segment = s.segment;
  if (isTimeDim(s.slice) || isTimeDim(s.segment)) q.bucket = s.bucket;
  if (s.cumulative && isTimeDim(s.slice) && !isTimeMeasure(s.measure)) q.cumulative = true;
  if (isTimeMeasure(s.measure)) q.points = true;
  for (const [k, v] of writeState(s))
    if (!(k in q) && !['slice', 'segment', 'bucket', 'cumulative', 'burnup'].includes(k)) q[k] = v;
  return q;
}

/**
 * The two API queries of the burn-up view (LAUN-426, decisions-T101 #10, #20): the scope line is `slice=created` and
 * the done line `slice=completed`, both cumulative, with the same period and the filters that do not distort a
 * line. The completed dates and the status type are left out: they would cut the scope line down to the done issues
 * (or the done line to nothing), so the chart would not show the scope.
 */
export function burnupQueries(s: InsightsState): {
  scope: Record<string, string | boolean>;
  done: Record<string, string | boolean>;
} {
  const base: InsightsState = {
    ...s,
    burnup: false,
    segment: 'none',
    cumulative: true,
    stateType: [],
    completedFrom: undefined,
    completedTo: undefined,
  };
  return {
    scope: toApiQuery({ ...base, slice: 'created' }),
    done: toApiQuery({ ...base, slice: 'completed' }),
  };
}

export interface BurnupPoint {
  key: string;
  label: string;
  scope: number;
  done: number;
}

/**
 * Joins the two cumulative answers on the period key. A period missing from one answer has no change in that line,
 * so the line keeps its last value there (and is 0 before its first period). Keys are ISO dates, so a text sort is
 * time order. Each answer keeps only its latest 200 periods (`capped` holds `slices`), so before the first period of
 * a cut answer the other line would be joined to a false 0: those periods are dropped.
 */
export function burnupSeries(scope: Insights, done: Insights): BurnupPoint[] {
  const a = new Map(scope.slices.map((x) => [x.key, x] as const));
  const b = new Map(done.slices.map((x) => [x.key, x] as const));
  const cutAt = [scope, done]
    .filter((d) => d.capped.includes('slices') && d.slices.length > 0)
    .map((d) => d.slices[0]!.key)
    .sort()
    .at(-1);
  const keys = [...new Set([...a.keys(), ...b.keys()])].sort();
  let sv = 0;
  let dv = 0;
  // Carry the last value forward over ALL periods, then cut: a line that ended before the cut keeps its value.
  return keys
    .map((key) => {
      const x = a.get(key);
      const y = b.get(key);
      if (x) sv = x.stats.sum;
      if (y) dv = y.stats.sum;
      return { key, label: (x ?? y)!.label, scope: sv, done: dv };
    })
    .filter((pt) => cutAt === undefined || pt.key >= cutAt);
}

// ---------- values ----------

/** Seconds as "3d 4h", "5h 30m", "45m" or "30s": the two largest units. */
export function formatDuration(sec: number): string {
  const s = Math.max(0, Math.round(sec));
  if (s < 60) return `${s}s`;
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  const m = Math.floor((s % 3600) / 60);
  if (d > 0) return h ? `${d}d ${h}h` : `${d}d`;
  if (h > 0) return m ? `${h}h ${m}m` : `${h}h`;
  return `${m}m`;
}

/** A value of the measure: a count, points, or a duration. `null` is a dash. */
export function formatValue(measure: Measure, v: number | null | undefined): string {
  if (v === null || v === undefined) return '–';
  if (isTimeMeasure(measure)) return formatDuration(v);
  return Number.isInteger(v) ? String(v) : v.toFixed(1);
}

/** The headline number of a group: its sum for count and effort, its median for a time measure. */
export function headline(measure: Measure, st: InsightStats): number | null {
  return isTimeMeasure(measure) ? st.p50 : st.sum;
}

// ---------- table and CSV ----------

export interface TableRow {
  key: string;
  label: string;
  segment: string | null;
  stats: InsightStats;
}

/** One row per slice (and per slice and segment when there is a segment): the rows of the table and the CSV. */
export function tableRows(d: Insights): TableRow[] {
  const out: TableRow[] = [];
  const seg = new Map(d.segments.map((s) => [s.key, s.label]));
  for (const s of d.slices) {
    out.push({ key: s.key, label: s.label, segment: null, stats: s.stats });
    for (const c of s.segments) {
      out.push({ key: s.key, label: s.label, segment: seg.get(c.key) ?? c.key, stats: c.stats });
    }
  }
  return out;
}

const csvCell = (v: string): string => {
  // A spreadsheet runs a cell that starts with = + - @ as a formula: the group name is data, so quote it as text.
  const safe = /^[=+\-@\t\r]/.test(v) ? `'${v}` : v;
  return /[",\n\r]/.test(safe) ? `"${safe.replace(/"/g, '""')}"` : safe;
};

/** The numbers the page shows, as CSV: group names and numbers only, never issue text. Times are seconds. */
export function toCsv(d: Insights): string {
  const head = [
    'slice_by',
    'segment_by',
    'group',
    'segment',
    'count',
    'sum',
    'avg',
    'min',
    'p25',
    'p50',
    'p75',
    'p90',
    'p95',
    'max',
    'unit',
  ];
  const num = (n: number | null): string => (n === null || n === undefined ? '' : String(n));
  const lines = [head.join(',')];
  const row = (label: string, seg: string, st: InsightStats) =>
    lines.push(
      [
        d.slice,
        d.segment,
        csvCell(label),
        csvCell(seg),
        num(st.count),
        num(st.sum),
        st.avg === null ? '' : String(Math.round(st.avg * 100) / 100),
        num(st.min),
        num(st.p25),
        num(st.p50),
        num(st.p75),
        num(st.p90),
        num(st.p95),
        num(st.max),
        d.unit,
      ].join(','),
    );
  row('Total', '', d.total);
  for (const r of tableRows(d)) row(r.label, r.segment ?? '', r.stats);
  return lines.join('\r\n') + '\r\n';
}

// ---------- links ----------

/** The issue-list parameter a group opens, by dimension (the list cannot filter by the others). */
const LIST_PARAM: Partial<Record<Dim, string>> = {
  team: 'team',
  state: 'state',
  assignee: 'assignee',
  label: 'label',
  project: 'project',
  priority: 'priority',
};

/** The query keys `parseState` reads (and the ones that only shape the chart). */
const READ_KEYS = new Set([
  'measure',
  'slice',
  'segment',
  'bucket',
  'cumulative',
  'points',
  'team',
  'stateType',
  'priority',
  'label',
  'project',
  'createdFrom',
  'createdTo',
  'completedFrom',
  'completedTo',
  'includeArchived',
]);

/**
 * True when every filter of a stored query is one the page state holds. A dashboard filter the state drops
 * (assignee, createdBy, state, cycle, parent, query, archived ...) still counts in the bar, so a link built from the
 * state would show more issues than the bar counted: such a widget gets no link.
 */
export function queryFullyRead(sp: URLSearchParams): boolean {
  for (const k of sp.keys()) if (!READ_KEYS.has(k)) return false;
  return true;
}

/** The dimensions the list reads through its typed filter (`f=`): the list has no flat parameter for them. */
const LIST_RULE: Partial<Record<Dim, string>> = {
  stateType: 'stateType',
  creator: 'createdBy',
  cycle: 'cycle',
};

/** What a period slice needs to become a date range (LAUN-426). */
export interface PeriodLink {
  /** The slice key: the first local date of the period (`YYYY-MM-DD`). */
  key: string;
  bucket: Bucket | null;
  /** The org zone of the periods; only `UTC` can be a link, because the list's dates are UTC days. */
  timeZone: string;
  cumulative: boolean;
}

const isoDay = (d: Date): string => d.toISOString().slice(0, 10);

/** The first day after a period that starts on `key` (UTC day maths), or null for a key that is not a day. */
export function periodEnd(key: string, bucket: Bucket): string | null {
  if (!/^\d{4}-\d{2}-\d{2}$/.test(key)) return null;
  const d = new Date(`${key}T00:00:00Z`);
  if (Number.isNaN(d.getTime())) return null;
  if (bucket === 'day') d.setUTCDate(d.getUTCDate() + 1);
  else if (bucket === 'week') d.setUTCDate(d.getUTCDate() + 7);
  else d.setUTCMonth(d.getUTCMonth() + 1);
  return isoDay(d);
}

/**
 * The issue list for one group, with the page's own filters the list can express; null when it cannot. The flat
 * parameters carry team, priority, label, project and the group where the list has one; everything else goes in
 * the list's typed filter (`f=`, decisions-T81): the status type, creator and cycle groups, the page's status type
 * and date filters, and a period (a date range, only for a UTC org and a bar that is not a running total).
 */
export function listLink(
  org: string,
  s: InsightsState,
  dim: Dim | 'none',
  ref: string | null,
  period?: PeriodLink,
): string | null {
  // The list has no archive switch in a link: it would show fewer issues than the bar counted.
  if (s.includeArchived) return null;
  const flat = dim === 'none' ? undefined : LIST_PARAM[dim];
  const rule = dim === 'none' ? undefined : LIST_RULE[dim];
  const time = dim === 'created' || dim === 'completed';
  if (dim !== 'none') {
    if (time) {
      if (!period || period.cumulative || period.timeZone !== 'UTC' || !period.bucket) return null;
    } else if ((!flat && !rule) || ref === null) return null;
  }
  const rules: FilterRule[] = [];
  // Segmenting by completion period keeps only completed issues in every bar (the server adds the same rule).
  if (s.segment === 'completed') rules.push({ field: 'completedAt', op: 'set' });
  if (s.stateType.length) rules.push({ field: 'stateType', op: 'in', value: s.stateType });
  const range = (field: string, from?: string, to?: string) => {
    if (from) rules.push({ field, op: 'after', value: from });
    if (to) rules.push({ field, op: 'before', value: to });
  };
  range('createdAt', s.createdFrom, s.createdTo);
  range('completedAt', s.completedFrom, s.completedTo);
  if (rule && ref !== null) rules.push({ field: rule, op: 'in', value: [ref] });
  if (time && period?.bucket) {
    const end = periodEnd(period.key, period.bucket);
    if (!end) return null;
    range(dim === 'created' ? 'createdAt' : 'completedAt', period.key, end);
  }
  const sp = new URLSearchParams();
  if (s.team) sp.set('team', s.team);
  if (s.priority !== undefined) sp.set('priority', String(s.priority));
  if (s.label) sp.set('label', s.label);
  if (s.project) sp.set('project', s.project);
  if (flat && ref !== null) sp.set(flat, ref);
  if (rules.length) sp.set('f', JSON.stringify(rules.length === 1 ? rules[0] : { and: rules }));
  const q = sp.toString();
  return `/${org}/issues${q ? `?${q}` : ''}`;
}

// ---------- charts ----------

/** Whole-number ticks from 0 up to a top of about `want` steps. */
export function ticks(max: number, want = 4): number[] {
  const top = Math.max(1, Math.ceil(max));
  const raw = top / want;
  const pow = 10 ** Math.floor(Math.log10(raw));
  const step = Math.max(1, [1, 2, 5, 10].map((k) => k * pow).find((c) => c >= raw) ?? Math.ceil(raw));
  const out: number[] = [];
  for (let v = 0; ; v += step) {
    out.push(v);
    if (v >= top) break;
  }
  return out;
}

export interface TimeUnit {
  name: string;
  secs: number;
}
const UNITS: TimeUnit[] = [
  { name: 'min', secs: 60 },
  { name: 'h', secs: 3600 },
  { name: 'd', secs: 86400 },
];
/** The unit an axis counts in, so the largest value is at least 1 of it (and under about 1000 of it). */
export function axisUnit(maxSeconds: number): TimeUnit {
  let u = UNITS[0]!;
  for (const c of UNITS) if (maxSeconds >= c.secs) u = c;
  return u;
}

/** The text a screen reader gets for a chart: the measure, the groups and the headline of the first few. */
export function summary(d: Insights): string {
  const m = MEASURES.find((x) => x.id === d.measure)?.label ?? d.measure;
  if (!d.slices.length) return `${m}: ${d.total.count} issues, no groups.`;
  const first = d.slices
    .slice(0, 5)
    .map((s) => `${s.label} ${formatValue(d.measure, headline(d.measure, s.stats))}`)
    .join('; ');
  return `${m}: ${d.total.count} issues in ${d.slices.length} groups. ${first}${d.slices.length > 5 ? '; and more, see the table' : ''}.`;
}

/** A point's x as a time, a y in seconds; the segment key picks the colour. */
export interface ScatterModel {
  points: { id: string; identifier: string; t: number; y: number; seg: string | null }[];
  tMin: number;
  tMax: number;
  yMax: number;
  lines: { name: 'p25' | 'p50' | 'p75' | 'p95'; y: number }[];
}

export type ScatterKey = 'ArrowRight' | 'ArrowLeft' | 'ArrowUp' | 'ArrowDown' | 'Home' | 'End';

/**
 * The keyboard model of the scatterplot (LAUN-426): the chart is ONE tab stop and the arrow keys move between its
 * dots (up to 1,000). Left and right walk the dots in time order, up and down in order of value (up is the longer),
 * Home and End jump to the first and last in time. With no active dot any of these keys picks the first in time.
 * Ties are broken by id so the order is the same on every render. Returns the id of the next dot, or the same id at
 * an end (the key does nothing there).
 */
export function scatterNext(m: ScatterModel, activeId: string | null, key: ScatterKey): string | null {
  if (!m.points.length) return null;
  const byT = [...m.points].sort((a, b) => a.t - b.t || a.id.localeCompare(b.id));
  const byY = [...m.points].sort((a, b) => a.y - b.y || a.id.localeCompare(b.id));
  if (key === 'Home') return byT[0]!.id;
  if (key === 'End') return byT[byT.length - 1]!.id;
  const list = key === 'ArrowUp' || key === 'ArrowDown' ? byY : byT;
  const at = activeId === null ? -1 : list.findIndex((p) => p.id === activeId);
  if (at < 0) return byT[0]!.id;
  const step = key === 'ArrowRight' || key === 'ArrowUp' ? 1 : -1;
  return list[Math.min(list.length - 1, Math.max(0, at + step))]!.id;
}

export function scatterModel(d: Insights): ScatterModel | null {
  if (!d.points.length) return null;
  const points = d.points.map((p) => ({
    id: p.id,
    identifier: p.identifier,
    t: Date.parse(p.at),
    y: p.value,
    seg: p.segment,
  }));
  const ts = points.map((p) => p.t);
  const lines = (['p25', 'p50', 'p75', 'p95'] as const)
    .map((name) => ({ name, y: d.total[name] }))
    .filter((l): l is { name: 'p25' | 'p50' | 'p75' | 'p95'; y: number } => l.y !== null);
  return {
    points,
    tMin: Math.min(...ts),
    tMax: Math.max(...ts),
    yMax: Math.max(1, ...points.map((p) => p.y), ...lines.map((l) => l.y)),
    lines,
  };
}
