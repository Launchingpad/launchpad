import { useId, useState } from 'react';
import { ApiError } from '../../api/errors';
import type { Project } from '../../api/types';
import { PriorityIcon } from '../../ui/Icons';
import { PRIORITIES } from '../../lib/priority';
import { useUpdateProject } from './queries';
import ui from '../../styles/ui.module.css';
import styles from './projects.module.css';

/** A fixed sentence for a failed save. No server text reaches the screen. */
export function projectPriorityErrorText(err: unknown): string {
  if (!(err instanceof ApiError)) return 'Could not save the priority. Try again.';
  switch (err.status) {
    case 0:
      return 'Could not reach the server. Check your connection and try again.';
    case 401:
      return 'You are signed out. Sign in again.';
    case 403:
      return 'You need write access to change the priority.';
    case 404:
      return 'The server cannot find the project. Reload the page and try again.';
    case 429:
      return 'Too many requests. Wait a moment and try again.';
    default:
      return 'Could not save the priority. Try again.';
  }
}

/** The Priority section of the project page (LAUN-275): one select over the five values; 0 means none. */
export function ProjectPriorityField({ project }: { project: Project }) {
  return <PriorityField key={project.id} project={project} />;
}

function PriorityField({ project }: { project: Project }) {
  const save = useUpdateProject(project.id);
  const ids = useId();
  const [problem, setProblem] = useState<string | null>(null);
  const current = project.priority ?? 0;

  async function apply(next: number) {
    setProblem(null);
    try {
      await save.mutateAsync({ priority: next });
    } catch (err) {
      setProblem(projectPriorityErrorText(err));
    }
  }

  return (
    <section aria-labelledby={`${ids}-h`} className={styles.logoSection}>
      <h2 id={`${ids}-h`} className={styles.h2}>
        Priority
      </h2>
      <div className={styles.logoBody}>
        <span className={styles.prioCell}>
          <PriorityIcon priority={current} />
          <select
            className={`${ui.select} ${styles.prioSelect}`}
            aria-labelledby={`${ids}-h`}
            value={current}
            disabled={save.isPending}
            onChange={(e) => void apply(Number(e.target.value))}
          >
            {PRIORITIES.map((p) => (
              <option key={p.value} value={p.value}>
                {p.label}
              </option>
            ))}
          </select>
        </span>
        {problem && (
          <p className={styles.muted} role="alert">
            {problem}
          </p>
        )}
      </div>
    </section>
  );
}
