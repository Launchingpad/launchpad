import type { Cycle } from '../../api/types';
import { lastDayMs, localDay } from './cycles';
import {
  seriesOf,
  verdictText,
  targetLine,
  usesPoints,
  verdict,
  type Measure,
  type Series,
  type Verdict,
} from './cycleGraph';
import type { CycleSnapshot } from './queries';

const DAY = 86400_000;

export interface BurnDay {
  /** Days since the first day of the chart. */
  index: number;
  /** UTC midnight of the calendar day. */
  time: number;
  /** A daily row exists for the day. */
  scope: number | null;
  done: number | null;
  /** `done + started`: the started line sits on top of done (LAUN-307). */
  top: number | null;
  /** The target at the end of the day (decisions-T83 #4). */
  target: number;
}

export interface BurnModel {
  days: BurnDay[];
  /** Highest value to draw (at least 1). */
  max: number;
  /** Index of today, when it is inside the chart. */
  today: number | null;
  /** The unit drawn: `points` falls back to `issues` with no estimates (decisions-T83 #3). */
  unit: Measure;
  /** The newest row, in the unit. */
  last: Series;
  /** On track or behind, for a running cycle; `null` otherwise or without scope. */
  verdict: Verdict | null;
  /** The target the verdict compared with: the end of yesterday, the start of today. */
  verdictTarget: number | null;
  /** The target line is drawn whenever there is scope, in every cycle. */
  hasTarget: boolean;
}

const parseDate = (d: string): number | undefined => {
  const m = /^(\d{4})-(\d{2})-(\d{2})$/.exec(d);
  return m ? Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3])) : undefined;
};

/**
 * The days of a burn-up chart: every calendar day from the cycle's first day to its last (or to the last
 * row, if later), each with its row's scope and done counts, or `null` where the job wrote no row.
 * Rows are dates in the team's zone; `zone` turns the cycle's instants into the same dates.
 */
export function burnModel(
  cycle: Pick<Cycle, 'startsAt' | 'endsAt'>,
  rows: CycleSnapshot[],
  zone: string | undefined,
  now: number,
  measure: Measure = 'issues',
  past = false,
  weekend?: readonly number[],
): BurnModel | null {
  const byTime = new Map<number, CycleSnapshot>();
  for (const r of rows) {
    const t = parseDate(r.date);
    if (t !== undefined) byTime.set(t, r);
  }
  if (byTime.size === 0) return null;
  const times = [...byTime.keys()];
  const s = localDay(cycle.startsAt, zone);
  const e = lastDayMs(cycle, zone); // a mid-day end (Mark complete) counts its own day
  const first = Math.min(s ?? Infinity, ...times);
  const last = Math.max(e === undefined ? -Infinity : e, ...times);
  const n = Math.round((last - first) / DAY) + 1;
  const sorted = [...byTime.entries()].sort((a, b) => a[0] - b[0]).map((e) => e[1]);
  const points = usesPoints(sorted, measure);
  const unit: Measure = points ? 'points' : 'issues';
  const newest = seriesOf(sorted[sorted.length - 1]!, points);
  const dayTimes: number[] = [];
  for (let i = 0; i < n && i < 400; i++) dayTimes.push(first + i * DAY);
  const scopeAt = dayTimes.map((t) => {
    const r = byTime.get(t);
    return r ? seriesOf(r, points).scope : null;
  });
  const targets = targetLine(dayTimes, scopeAt, weekend);
  const days: BurnDay[] = [];
  let max = Math.max(1, newest.scope);
  dayTimes.forEach((time, i) => {
    const r = byTime.get(time);
    const v = r ? seriesOf(r, points) : null;
    if (v) max = Math.max(max, v.scope, v.done + v.started);
    days.push({
      index: i,
      time,
      scope: v?.scope ?? null,
      done: v?.done ?? null,
      top: v ? v.done + v.started : null,
      target: targets[i]!,
    });
  });
  if (!days.some((d) => d.scope !== null)) return null;
  const t = localDay(new Date(now).toISOString(), zone);
  const today =
    t !== undefined && t >= first && t <= first + (days.length - 1) * DAY
      ? Math.round((t - first) / DAY)
      : null;
  // A running cycle only; compared with the target at the START of today (the end of yesterday).
  const ref = today === null || past ? null : today === 0 ? 0 : days[today - 1]!.target;
  const v = ref === null ? null : verdict(newest.done, ref, newest.scope);
  return {
    days,
    max,
    today,
    unit,
    last: newest,
    verdict: v,
    verdictTarget: v ? ref : null,
    hasTarget: newest.scope > 0,
  };
}

/** Whole-number ticks from 0 up to and including a top of at most about `want` steps (counts are whole issues). */
export function yTicks(max: number, want = 4): number[] {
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

const fmt = new Intl.DateTimeFormat('en-GB', { timeZone: 'UTC', day: 'numeric', month: 'short' });
export const dayLabel = (time: number) => fmt.format(time);

/** One line a screen reader gets for the whole chart. */
export function burnSummary(m: BurnModel): string {
  const withRows = m.days.filter((d) => d.scope !== null);
  const last = withRows[withRows.length - 1]!;
  const v = m.verdict ? ` ${verdictText(m.verdict)}.` : '';
  return `Burn-up chart, ${dayLabel(m.days[0]!.time)} to ${dayLabel(m.days[m.days.length - 1]!.time)}. On ${dayLabel(
    last.time,
  )}: ${last.done} of ${last.scope} ${m.unit} done.${v}`;
}
