import type { CycleCapacity } from './queries';
import { capacityPercent, capacityText } from './capacity';
import styles from './cycles.module.css';

/** LAUN-270: planned load against the team's recent velocity. The sentence carries the verdict; the bar is extra. */
export function CapacityBar({ capacity }: { capacity: CycleCapacity }) {
  const pct = capacityPercent(capacity);
  return (
    <div className={styles.capacity} data-verdict={capacity.verdict} role="group" aria-label="Cycle capacity">
      <span className={styles.capacityText}>{capacityText(capacity)}</span>
      {capacity.velocity !== null && (
        <div
          className={styles.capacityTrack}
          role="meter"
          aria-label="Planned load against velocity"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={pct}
          aria-valuetext={capacityText(capacity)}
        >
          <div className={styles.capacityFill} style={{ width: `${pct}%` }} />
        </div>
      )}
    </div>
  );
}
