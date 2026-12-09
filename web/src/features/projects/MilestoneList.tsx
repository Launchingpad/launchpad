import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { ApiError } from '../../api/errors';
import { Dialog } from '../../ui/Dialog';
import { StatusIcon } from '../../ui/Icons';
import { ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import { currentMilestoneId, milestoneStatus, reorderPlan, sortMilestones } from './milestones';
import { MILESTONE_COLOR, MILESTONE_GLYPH, MILESTONE_STATUS_NAME } from './milestones';
import { ProjectProgress } from './ProjectProgress';
import { useFormatDay } from '../../lib/useFormatDay';
import {
  useConvertMilestone,
  useDeleteMilestone,
  useMilestones,
  useReorderMilestones,
  type Milestone,
} from './queries';
import styles from './projects.module.css';

function errorText(err: unknown, what: string): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return `You do not have access to ${what}.`;
    if (err.status === 404) return 'This milestone is already gone. Reload the page.';
    if (err.status === 400) return err.message;
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return `Could not ${what}. Try again.`;
}

/**
 * LAUN-279 (decisions-T66): the milestones of a project, in their order. Each row has a progress bar, a status
 * glyph, a mark on the current milestone (the first one not complete), a link that filters the issue list, and the
 * delete and convert actions. A row is dragged by its handle; the Up and Down buttons do the same by keyboard.
 */
export function MilestoneList({ projectId, filterId }: { projectId: string; filterId?: string }) {
  const org = useOrgSlug();
  const fmtDay = useFormatDay();
  const q = useMilestones(projectId);
  const reorder = useReorderMilestones(projectId);
  const [dragId, setDragId] = useState<string | null>(null);
  const [over, setOver] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [deleting, setDeleting] = useState<Milestone | null>(null);
  const [converting, setConverting] = useState<Milestone | null>(null);
  const list = useMemo(() => sortMilestones(q.data ?? []), [q.data]);
  const current = useMemo(() => currentMilestoneId(list), [list]);

  if (q.isPending) return <SkeletonRows />;
  if (q.isError)
    return <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load milestones" />;
  if (list.length === 0) return null;

  const move = (id: string, to: number) => {
    const plan = reorderPlan(list, id, to);
    if (plan.length === 0) return;
    setError(null);
    reorder.mutate(plan, {
      onError: (e) =>
        setError(`${errorText(e, 'reorder the milestones')} The order may be partial: check it below.`),
    });
  };

  return (
    <section aria-labelledby="milestones-h" className={styles.milestones}>
      <h2 id="milestones-h" className={styles.h2}>
        Milestones
      </h2>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <ul className={styles.msList}>
        {list.map((m, i) => {
          const status = milestoneStatus(m);
          return (
            <li
              key={m.id}
              className={`${styles.ms} ${over === m.id && dragId !== m.id ? styles.msOver : ''}`}
              data-milestone={m.name}
              draggable={!reorder.isPending}
              onDragStart={(e) => {
                if (reorder.isPending) {
                  e.preventDefault();
                  return;
                }
                setDragId(m.id);
                e.dataTransfer.effectAllowed = 'move';
                e.dataTransfer.setData('text/plain', m.id);
              }}
              onDragOver={(e) => {
                if (!dragId) return;
                e.preventDefault();
                setOver(m.id);
              }}
              onDragLeave={() => setOver((o) => (o === m.id ? null : o))}
              onDrop={(e) => {
                e.preventDefault();
                if (dragId && dragId !== m.id && !reorder.isPending) move(dragId, i);
                setDragId(null);
                setOver(null);
              }}
              onDragEnd={() => {
                setDragId(null);
                setOver(null);
              }}
            >
              <span className={styles.msHandle} aria-hidden="true" title="Drag to reorder">
                ⋮⋮
              </span>
              <StatusIcon type={MILESTONE_GLYPH[status]} color={MILESTONE_COLOR[status]} name={m.name} />
              <span className={styles.msMain}>
                <span className={styles.msName}>
                  {m.name}
                  <span className={styles.srOnly}> ({MILESTONE_STATUS_NAME[status]})</span>
                  {m.id === current && <span className={styles.msCurrent}>Current</span>}
                </span>
                <span className={styles.dates}>
                  {m.targetDate ? (
                    <>
                      <span className={styles.srOnly}>Target date </span>
                      {fmtDay(m.targetDate)}
                    </>
                  ) : (
                    <span className={styles.muted}>No target date</span>
                  )}
                </span>
              </span>
              <ProjectProgress project={{ name: m.name, issueCounts: m.issueCounts }} />
              <span className={styles.msActions}>
                <Link
                  to={`/${org}/projects/${projectId}?milestone=${m.id}`}
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-current={filterId === m.id ? 'true' : undefined}
                  aria-label={`Show the issues of ${m.name}`}
                >
                  Issues
                </Link>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Move ${m.name} up`}
                  disabled={i === 0 || reorder.isPending}
                  onClick={() => move(m.id, i - 1)}
                >
                  Up
                </button>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Move ${m.name} down`}
                  disabled={i === list.length - 1 || reorder.isPending}
                  onClick={() => move(m.id, i + 1)}
                >
                  Down
                </button>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Convert ${m.name} to a project`}
                  onClick={() => setConverting(m)}
                >
                  Convert
                </button>
                <button
                  type="button"
                  className={`${ui.btn} ${ui.ghost}`}
                  aria-label={`Delete ${m.name}`}
                  onClick={() => setDeleting(m)}
                >
                  Delete
                </button>
              </span>
            </li>
          );
        })}
      </ul>
      {deleting && <DeleteMilestoneDialog milestone={deleting} onClose={() => setDeleting(null)} />}
      {converting && <ConvertMilestoneDialog milestone={converting} onClose={() => setConverting(null)} />}
    </section>
  );
}

function DeleteMilestoneDialog({ milestone, onClose }: { milestone: Milestone; onClose: () => void }) {
  const del = useDeleteMilestone();
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog title={`Delete ${milestone.name}?`} width={460} onClose={onClose}>
      <p>
        This deletes the milestone. Its issues are not deleted: they stay in the project and have no
        milestone.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.footer}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          disabled={del.isPending}
          onClick={() =>
            del.mutate(milestone.id, {
              onSuccess: onClose,
              onError: (e) => setError(errorText(e, 'delete the milestone')),
            })
          }
        >
          {del.isPending ? 'Deleting…' : 'Delete milestone'}
        </button>
      </div>
    </Dialog>
  );
}

function ConvertMilestoneDialog({ milestone, onClose }: { milestone: Milestone; onClose: () => void }) {
  const org = useOrgSlug();
  const navigate = useNavigate();
  const conv = useConvertMilestone();
  const [error, setError] = useState<string | null>(null);
  return (
    <Dialog title={`Convert ${milestone.name} to a project?`} width={480} onClose={onClose}>
      <p>
        This makes a new project with the name, the description and the target date of the milestone, and the
        lead and the teams of this project. All the issues of the milestone move to the new project. The
        milestone is deleted.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.footer}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose} data-autofocus>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.primary}`}
          disabled={conv.isPending}
          onClick={() =>
            conv.mutate(milestone.id, {
              onSuccess: (p) => navigate(`/${org}/projects/${p.id}`),
              onError: (e) => setError(errorText(e, 'convert the milestone')),
            })
          }
        >
          {conv.isPending ? 'Converting…' : 'Convert to project'}
        </button>
      </div>
    </Dialog>
  );
}
