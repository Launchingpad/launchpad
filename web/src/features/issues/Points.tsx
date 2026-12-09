import type { Issue } from '../../api/types';
import { estimateTotal } from './displayOptions';
import styles from './issues.module.css';

/**
 * LAUN-365: the estimate total of a group, next to its count. Shown only when some issue of the group has an
 * estimate. `partial`: more issues exist than are loaded, so the total covers the loaded ones only (a "+" and a
 * title say so). A screen reader hears a separate phrase ("5 points"), not a second number after the count.
 */
export function Points({ issues, partial = false }: { issues: readonly Issue[]; partial?: boolean }) {
  if (!issues.some((i) => i.estimate != null)) return null;
  const n = estimateTotal(issues);
  const unit = n === 1 ? 'pt' : 'pts';
  const word = n === 1 ? 'point' : 'points';
  return (
    <span
      className={styles.count}
      title={
        partial
          ? 'Estimate total of the loaded issues in this group; more issues are not loaded yet'
          : 'Estimate total of the issues in this group'
      }
    >
      <span aria-hidden="true">
        {n}
        {partial ? '+' : ''} {unit}
      </span>
      <span className="sr-only">
        , {n}
        {partial ? ' or more' : ''} {word} estimated
      </span>
    </span>
  );
}
