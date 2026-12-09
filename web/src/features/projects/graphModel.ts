import type { ProjectGraphData } from './queries';

type Prediction = ProjectGraphData['prediction'];

const DAY = 86_400_000;
const t = (d: string) => Date.parse(`${d}T00:00:00Z`);

/** The x range: from the first point to the last, widened to hold the target date on either side. */
export function graphRange(
  g: Pick<ProjectGraphData, 'points' | 'targetDate'>,
): { from: number; to: number } | null {
  if (g.points.length === 0) return null;
  let from = t(g.points[0]!.date);
  let to = t(g.points[g.points.length - 1]!.date);
  if (g.targetDate) {
    from = Math.min(from, t(g.targetDate));
    to = Math.max(to, t(g.targetDate));
  }
  return { from, to: Math.max(to, from + DAY) };
}

/** The x position, 0 to 1, of an ISO date in the range. */
export function xFrac(range: { from: number; to: number }, date: string): number {
  return (t(date) - range.from) / (range.to - range.from);
}

/** The y axis top: a round number at or above the highest scope. */
export function yTop(g: Pick<ProjectGraphData, 'points'>): number {
  const max = Math.max(1, ...g.points.map((p) => p.scopePoints));
  const pow = 10 ** Math.floor(Math.log10(max));
  return Math.ceil(max / pow) * pow;
}

/** Whole days from a to b (ISO dates); positive when b is later. */
export function daysBetween(a: string, b: string): number {
  return Math.round((t(b) - t(a)) / DAY);
}

/** "N days late" or "N days early" against the target date; empty when there is none or it is the same day. */
export function targetGap(expected: string, target: string | null): string {
  if (!target) return '';
  const d = daysBetween(target, expected);
  if (d === 0) return ' That is the target date.';
  const n = Math.abs(d);
  return ` That is ${n} ${n === 1 ? 'day' : 'days'} ${d > 0 ? 'late' : 'early'} against the target.`;
}

/** One sentence for the prediction; the dates are in the org's calendar. Points are issues for a team with no estimates. */
export function predictionText(p: Prediction, targetDate: string | null = null): string {
  switch (p.status) {
    case 'not_enough_data':
      return 'The prediction needs one week of data.';
    case 'no_velocity':
      return 'No work was completed lately, so there is no finish date yet.';
    case 'complete':
      return 'All scope is done.';
    case 'inactive':
      return 'This project is archived.';
    default:
      return `Expected finish ${p.expected}, between ${p.optimistic} and ${p.pessimistic}. About ${(p.velocity ?? 0).toFixed(1)} points a week, ${(p.remainingPoints ?? 0).toFixed(1)} points left.${targetGap(p.expected ?? '', targetDate)}`;
  }
}
