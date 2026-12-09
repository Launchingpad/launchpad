import { useId, useState } from 'react';
import { Link } from 'react-router-dom';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import {
  useAddProjectDependency,
  useProjectDependencies,
  useRemoveProjectDependency,
  type ProjectDependency,
} from '../../api/projectDependencies';
import type { Project } from '../../api/types';
import { ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import { formatDay } from './projects';
import { useAllProjects } from './queries';
import styles from './projects.module.css';

/** A fixed sentence for a failed change. No server text reaches the screen. */
export function dependencyErrorText(err: unknown, adding: boolean): string {
  const what = adding ? 'add the dependency' : 'remove the dependency';
  if (!(err instanceof ApiError)) return `Could not ${what}. Try again.`;
  switch (err.status) {
    case 0:
      return 'Could not reach the server. Check your connection and try again.';
    case 401:
      return 'You are signed out. Sign in again.';
    case 403:
      return 'You need write access to change dependencies.';
    case 404:
      return 'The server cannot find the project. Reload the page and try again.';
    case 409:
      // The server text only picks one of OUR sentences; it never reaches the screen.
      return /loop/i.test(err.message)
        ? 'That would make a loop of projects that block each other.'
        : 'These projects already depend on each other.';
    case 429:
      return 'Too many requests. Wait a moment and try again.';
    case 400:
      if (!adding) return `Could not ${what}. Try again.`;
      if (/at most/i.test(err.message)) return 'A project holds at most 50 dependencies.';
      if (/itself/i.test(err.message)) return 'A project cannot depend on itself.';
      if (/unknown projectId/i.test(err.message)) return 'That project is not available.';
      return `Could not ${what}. Try again.`;
    default:
      return `Could not ${what}. Try again.`;
  }
}

/** The mark of a violated edge: words and an icon, not colour only. */
export function ViolatedMark({ title }: { title: string }) {
  return (
    <span className={styles.depViolated} title={title}>
      <span aria-hidden="true">{'⚠'} </span>
      Dependency violated
    </span>
  );
}

function EdgeRow({ d, onRemove, busy }: { d: ProjectDependency; onRemove: () => void; busy: boolean }) {
  const org = useOrgSlug();
  const p = d.project;
  const blocker = d.type === 'blockedBy';
  return (
    <li className={styles.depRow}>
      <Link to={`/${org}/projects/${p.id}`} className={styles.depName}>
        {p.emoji ? <span aria-hidden="true">{p.emoji} </span> : null}
        {p.name}
      </Link>
      <span className={styles.dates}>
        {blocker ? (
          p.targetDate ? (
            <>
              <span className={styles.srOnly}>Target date </span>
              {formatDay(p.targetDate)}
            </>
          ) : (
            <span className={styles.muted}>No target date</span>
          )
        ) : p.startDate ? (
          <>
            <span className={styles.srOnly}>Start date </span>
            {formatDay(p.startDate)}
          </>
        ) : (
          <span className={styles.muted}>No start date</span>
        )}
      </span>
      {d.violated && (
        <ViolatedMark
          title={
            blocker
              ? 'This project starts before the target date of the project that blocks it.'
              : 'That project starts before the target date of this one.'
          }
        />
      )}
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        disabled={busy}
        aria-label={`Remove the dependency on ${p.name}`}
        onClick={onRemove}
      >
        Remove
      </button>
    </li>
  );
}

/** The Dependencies section of the project page (LAUN-274): blocked by, blocking, and a form to add one. */
export function ProjectDependencies({ project }: { project: Project }) {
  const ids = useId();
  const q = useProjectDependencies(project.id);
  const all = useAllProjects();
  const add = useAddProjectDependency(project.id);
  const remove = useRemoveProjectDependency(project.id);
  const [type, setType] = useState<'blockedBy' | 'blocks'>('blockedBy');
  const [other, setOther] = useState('');
  const [problem, setProblem] = useState<string | null>(null);

  if (q.isPending) return <SkeletonRows />;
  if (q.isError)
    return (
      <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load dependencies" />
    );
  const linked = new Set([...q.data.blocks, ...q.data.blockedBy].map((d) => d.project.id));
  const choices = (all.data ?? []).filter((p) => p.id !== project.id && !linked.has(p.id));

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!other) return;
    setProblem(null);
    try {
      await add.mutateAsync({ type, otherId: other });
      setOther('');
    } catch (err) {
      setProblem(dependencyErrorText(err, true));
    }
  }
  async function drop(id: string) {
    setProblem(null);
    try {
      await remove.mutateAsync(id);
    } catch (err) {
      setProblem(dependencyErrorText(err, false));
    }
  }

  const group = (title: string, rows: ProjectDependency[]) => (
    <div>
      <h3 className={styles.depH3}>{title}</h3>
      {rows.length === 0 ? (
        <p className={styles.muted}>None</p>
      ) : (
        <ul className={styles.depList} aria-label={title}>
          {rows.map((d) => (
            <EdgeRow key={d.id} d={d} busy={remove.isPending} onRemove={() => void drop(d.id)} />
          ))}
        </ul>
      )}
    </div>
  );

  return (
    <section aria-labelledby={`${ids}-h`} className={styles.logoSection}>
      <h2 id={`${ids}-h`} className={styles.h2}>
        Dependencies
      </h2>
      {group('Blocked by', q.data.blockedBy)}
      {group('Blocking', q.data.blocks)}
      <form className={styles.depForm} onSubmit={(e) => void submit(e)}>
        <label>
          <span className="sr-only">Kind of dependency</span>
          <select
            className={ui.select}
            value={type}
            onChange={(e) => setType(e.target.value as 'blockedBy' | 'blocks')}
          >
            <option value="blockedBy">Blocked by</option>
            <option value="blocks">Blocking</option>
          </select>
        </label>
        <label>
          <span className="sr-only">Project</span>
          <select className={ui.select} value={other} onChange={(e) => setOther(e.target.value)}>
            <option value="">Choose a project</option>
            {choices.map((p) => (
              <option key={p.id} value={p.id}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={!other || add.isPending}>
          Add dependency
        </button>
      </form>
      {problem && (
        <p className={styles.logoProblem} role="alert">
          {problem}
        </p>
      )}
    </section>
  );
}
