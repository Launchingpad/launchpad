import type { CycleSnapshot } from './queries';

/** LAUN-307, decisions-T83: the unit of the cycle graph, from the team setting. */
export type Measure = 'issues' | 'points';

export interface Series {
  /** The unit really used: `points` falls back to `issues` while the cycle has no estimated work. */
  unit: Measure;
  scope: number;
  started: number;
  done: number;
}

/** One snapshot row in the asked unit; `points` comes from `usesPoints` (the fallback of decisions-T83 #3). */
export function seriesOf(row: CycleSnapshot, points: boolean): Series {
  if (points)
    return {
      unit: 'points',
      scope: row.scopePoints,
      started: row.startedPoints,
      done: row.completedPoints,
    };
  return { unit: 'issues', scope: row.scopeCount, started: row.startedCount, done: row.completedCount };
}

/** Points are used for the whole cycle when its newest row has estimated scope (one unit for every day). */
export function usesPoints(rows: CycleSnapshot[], measure: Measure): boolean {
  const last = rows[rows.length - 1];
  return measure === 'points' && !!last && last.scopePoints > 0;
}

/**
 * The cycle success score: completed counts 100 percent, started 25, the rest 0, as a whole percent.
 * `null` when the scope is 0 (decisions-T83 #7).
 */
export function successScore(s: Pick<Series, 'scope' | 'started' | 'done'>): number | null {
  if (s.scope <= 0) return null;
  return Math.round(((s.done + 0.25 * s.started) / s.scope) * 100);
}

/** The default weekend: Sunday (0) and Saturday (6). */
export const DEFAULT_WEEKEND: readonly number[] = [0, 6];

/**
 * A weekend day is a flat day (decisions-T83 #4). `time` is UTC midnight of the calendar day; `weekend` holds
 * weekday numbers, 0 Sunday to 6 Saturday: the team's `cycleWeekendDays` (decisions-T132 #3).
 */
export const isWeekend = (time: number, weekend: readonly number[] = DEFAULT_WEEKEND): boolean =>
  weekend.includes(new Date(time).getUTCDay());

/**
 * The target for each day. Entry `i` is the target at the END of day `i`. `scopes[i]` is the scope known on day `i`
 * (`null`: carry the last known one forward; leading `null`s take the first known). Each working day closes an equal
 * share of what is left, so a line keeps its PAST slope when the scope changes and steepens (or flattens) after the
 * change. The team's weekend days are flat (Saturday and Sunday by default); a cycle with no working day spreads over every day (decisions-T83 #4).
 */
export function targetLine(
  days: number[],
  scopes: (number | null)[],
  weekend: readonly number[] = DEFAULT_WEEKEND,
): number[] {
  if (days.length === 0) return [];
  let cur = scopes.find((s) => s !== null) ?? 0;
  const sc = scopes.map((s) => (cur = s ?? cur));
  const anyWork = days.some((t) => !isWeekend(t, weekend));
  const work = days.map((t) => !anyWork || !isWeekend(t, weekend));
  const left: number[] = new Array(days.length).fill(0);
  let n = 0;
  for (let i = days.length - 1; i >= 0; i--) {
    if (work[i]) n += 1;
    left[i] = n;
  }
  let prev = 0;
  return days.map((_, i) => {
    // The target never exceeds the scope of its day, a weekend after a scope cut included.
    prev = Math.min(prev, sc[i]!);
    if (work[i]) prev = Math.min(sc[i]!, prev + (sc[i]! - prev) / left[i]!);
    return prev;
  });
}

export type Verdict = 'on-track' | 'behind';

/** At or above the target is on track (decisions-T83 #5). `target` is the one at the START of today. `null` without scope. */
export function verdict(done: number, target: number, scope: number): Verdict | null {
  if (scope <= 0) return null;
  return done >= target ? 'on-track' : 'behind';
}

export const verdictText = (v: Verdict): string => (v === 'on-track' ? 'On track' : 'Behind');

/** The unit word for a sentence: "5 of 12 points". */
export const unitWord = (u: Measure): string => (u === 'points' ? 'points' : 'issues');

/** The formula of the success score, for a tooltip (decisions-T83 #7). */
export const SUCCESS_FORMULA =
  'Done issues count 100 percent, started 25 percent, the rest 0: (done + 0.25 * started) / scope.';

const round1 = (n: number) => Math.round(n * 10) / 10;

/** The tooltip of the verdict: what was compared (decisions-T83 #5). */
export const verdictTitle = (done: number, target: number, unit: Measure): string =>
  `${round1(done)} ${unitWord(unit)} done, against a target of ${round1(target)} at the start of today.`;
