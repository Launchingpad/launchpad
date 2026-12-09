import type { Initiative } from '../../api/initiatives';
import { initiativeProgress } from './initiativeText';
import styles from './initiatives.module.css';

/** Done over scope of the visible projects' issues (decisions-T99 #20). An empty initiative says so. */
export function InitiativeProgress({ initiative }: { initiative: Pick<Initiative, 'name' | 'rollup'> }) {
  const { done, scope, pct } = initiativeProgress(initiative);
  const projects = initiative.rollup.projectCount;
  if (projects === 0) return <span className={styles.progress}>No projects</span>;
  if (scope === 0) return <span className={styles.progress}>No issues</span>;
  return (
    <span className={styles.progress}>
      <span
        className={styles.bar}
        role="progressbar"
        aria-label={`${initiative.name} progress`}
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={pct}
        aria-valuetext={`${pct}%, ${done} of ${scope} issues done`}
      >
        <span className={styles.fill} style={{ width: `${pct}%` }} />
      </span>
      <span>
        {pct}% ({done}/{scope})
      </span>
    </span>
  );
}
