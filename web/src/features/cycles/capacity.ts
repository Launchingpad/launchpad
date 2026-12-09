import type { CycleCapacity } from './queries';

const num = (n: number) => (Number.isInteger(n) ? String(n) : n.toFixed(1));

/** The sentence for the capacity bar. Words and numbers, so the verdict never rests on colour. */
export function capacityText(c: CycleCapacity): string {
  const unit = c.unit === 'points' ? 'points' : 'issues';
  if (c.velocity === null)
    return `Planned: ${num(c.planned)} ${unit}. No completed cycle yet, so no velocity to compare with.`;
  const avg = `${num(c.velocity)} ${unit} (average of the last ${c.historyCycles} completed ${
    c.historyCycles === 1 ? 'cycle' : 'cycles'
  })`;
  if (c.verdict === 'unknown') return `Planned: ${num(c.planned)} ${unit}. Velocity: ${avg}.`;
  const rem = c.remaining ?? 0;
  const head = c.verdict === 'fits' ? 'Fits' : 'Over capacity';
  const tail =
    c.verdict === 'fits'
      ? rem === 0
        ? 'exactly at velocity'
        : `${num(rem)} ${unit} to spare`
      : `${num(-rem)} ${unit} over`;
  return `${head}: planned ${num(c.planned)} of ${avg}; ${tail}.`;
}

/** Bar fill, 0 to 100 (the planned share of the velocity; full when over or when velocity is 0). */
export function capacityPercent(c: CycleCapacity): number {
  if (c.velocity === null) return 0;
  if (c.velocity <= 0) return c.planned > 0 ? 100 : 0;
  return Math.max(0, Math.min(100, Math.round((c.planned / c.velocity) * 100)));
}
