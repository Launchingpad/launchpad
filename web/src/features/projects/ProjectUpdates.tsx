import { useEffect, useRef, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { PersonName } from '../../ui/PersonName';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import type { Project } from '../../api/types';
import { fullDate, relativeTime } from '../../lib/time';
import { uuid } from '../../lib/uuid';
import { ErrorState, SkeletonRows } from '../../ui/States';
import { ReactionBar } from '../../ui/ReactionBar';
import { useToast } from '../../ui/Toast';
import { useAuthedSession } from '../auth/session';
import { useIsOrgAdmin } from '../settings/access';
import {
  useCreateProjectUpdate,
  useDeleteProjectUpdate,
  useEditProjectUpdate,
  useProjectUpdates,
  type ProjectUpdate,
  type ProjectUpdateHealth,
} from './queries';
import { UpdateScheduleForm } from './UpdateScheduleForm';
import ui from '../../styles/ui.module.css';
import styles from './projects.module.css';

export const HEALTH_LABEL: Record<ProjectUpdateHealth, string> = {
  on_track: 'On track',
  at_risk: 'At risk',
  off_track: 'Off track',
};
const HEALTHS: ProjectUpdateHealth[] = ['on_track', 'at_risk', 'off_track'];

/** The viewer's local calendar date of an ISO time ("2026-10-30"). */
function localDate(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso.slice(0, 10);
  const two = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${two(d.getMonth() + 1)}-${two(d.getDate())}`;
}

/** An update as Markdown, for the clipboard (LAUN-280). The body is copied as it was written. */
export function updateAsMarkdown(projectName: string, u: ProjectUpdate): string {
  const who = u.author ? u.author.name : 'Someone';
  const head = `### ${projectName}: ${HEALTH_LABEL[u.health]}\n\n_${who}, ${localDate(u.createdAt)}_`;
  return u.body ? `${head}\n\n${u.body}\n` : `${head}\n`;
}

function UpdateItem({
  project,
  u,
  highlighted,
  onDeleted,
}: {
  project: Project;
  u: ProjectUpdate;
  highlighted: boolean;
  onDeleted: (id: string) => void;
}) {
  const org = useOrgSlug();
  const toast = useToast();
  const { user } = useAuthedSession();
  const isAdmin = useIsOrgAdmin();
  const edit = useEditProjectUpdate(project.id);
  const del = useDeleteProjectUpdate(project.id);
  const [mode, setMode] = useState<'view' | 'edit' | 'delete'>('view');
  const [health, setHealth] = useState<ProjectUpdateHealth>(u.health);
  const [body, setBody] = useState(u.body);
  const [error, setError] = useState<string | null>(null);
  const editBtn = useRef<HTMLButtonElement>(null);
  const deleteBtn = useRef<HTMLButtonElement>(null);
  // Set when Save or Cancel closes the form: the focus then returns to the Edit button.
  const refocus = useRef<'edit' | 'delete' | null>(null);
  const mine = u.author?.id === user.id;
  const archived = project.archivedAt !== null;
  // T71 #8: an archived project keeps its updates read-only, except that an admin may still delete (clean-up).
  const canEdit = mine && !archived;
  const canDelete = archived ? isAdmin : mine || isAdmin;
  const msg = (e: unknown, fallback: string) => (e instanceof ApiError && e.message ? e.message : fallback);

  useEffect(() => {
    if (mode !== 'view' || !refocus.current) return;
    (refocus.current === 'edit' ? editBtn.current : deleteBtn.current)?.focus();
    refocus.current = null;
  }, [mode]);

  const copy = async (text: string, done: string) => {
    try {
      await navigator.clipboard.writeText(text);
      toast.show(done);
    } catch {
      toast.show('Could not copy', { kind: 'error' });
    }
  };
  const link = () => `${window.location.origin}/${org}/projects/${project.id}#update-${u.id}`;

  return (
    <li
      id={`update-${u.id}`}
      tabIndex={-1}
      className={`${styles.update} ${highlighted ? styles.updateTarget : ''}`}
    >
      <div className={styles.updateHead}>
        <span className={`${styles.updateHealth} ${styles[`updateHealth_${u.health}`] ?? ''}`}>
          {HEALTH_LABEL[u.health]}
        </span>
        <span className={styles.muted}>
          <PersonName person={u.author} fallback="Someone" /> · {relativeTime(u.createdAt)}
          {u.editedAt && (
            <>
              {' '}
              ·{' '}
              <time dateTime={u.editedAt} title={fullDate(u.editedAt)}>
                edited {relativeTime(u.editedAt)}
                <span className="sr-only"> ({fullDate(u.editedAt)})</span>
              </time>
              {u.editedHealthChanged && ', health changed'}
            </>
          )}
        </span>
      </div>
      {mode === 'edit' ? (
        <form
          aria-label="Edit update"
          onSubmit={async (e) => {
            e.preventDefault();
            setError(null);
            const change: { health?: ProjectUpdateHealth; body?: string } = {};
            if (health !== u.health) change.health = health;
            if (body !== u.body) change.body = body;
            try {
              if (change.health !== undefined || change.body !== undefined) {
                await edit.mutateAsync({ id: u.id, body: change });
              }
              refocus.current = 'edit';
              setMode('view');
            } catch (err) {
              setError(msg(err, 'Could not save the update.'));
            }
          }}
        >
          <strong>Editing this update</strong>
          <label className="sr-only" htmlFor={`eh-${u.id}`}>
            Health
          </label>
          <select
            id={`eh-${u.id}`}
            className={ui.select}
            value={health}
            onChange={(e) => setHealth(e.target.value as ProjectUpdateHealth)}
          >
            {HEALTHS.map((h) => (
              <option key={h} value={h}>
                {HEALTH_LABEL[h]}
              </option>
            ))}
          </select>
          <label className="sr-only" htmlFor={`eb-${u.id}`}>
            Update text
          </label>
          <textarea
            id={`eb-${u.id}`}
            className={ui.textarea}
            rows={3}
            maxLength={50000}
            value={body}
            onChange={(e) => setBody(e.target.value)}
          />
          {error && <div role="alert">{error}</div>}
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={edit.isPending}>
            Save
          </button>
          <button
            type="button"
            className={ui.btn}
            onClick={() => {
              // Cancel drops unsaved changes without asking (T71 #8).
              refocus.current = 'edit';
              setMode('view');
              setHealth(u.health);
              setBody(u.body);
              setError(null);
            }}
          >
            Cancel
          </button>
        </form>
      ) : (
        u.body && <p className={styles.updateBody}>{u.body}</p>
      )}
      <ReactionBar
        target={{ kind: 'update', projectId: project.id, id: u.id }}
        groups={u.reactions}
        label="Update reactions"
      />
      {mode !== 'edit' && (
        <div className={styles.updateHead}>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() => void copy(updateAsMarkdown(project.name, u), 'Markdown copied')}
          >
            Copy as Markdown
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() => void copy(link(), 'Link copied')}
          >
            Copy link
          </button>
          {canEdit && (
            <button
              ref={editBtn}
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => {
                setHealth(u.health);
                setBody(u.body);
                setMode('edit');
              }}
            >
              Edit
            </button>
          )}
          {canDelete && (
            <button
              ref={deleteBtn}
              type="button"
              className={`${ui.btn} ${ui.ghost} ${ui.danger}`}
              onClick={() => setMode('delete')}
            >
              Delete
            </button>
          )}
        </div>
      )}
      {mode === 'delete' && (
        <div
          className={ui.banner}
          role="alertdialog"
          aria-label="Confirm delete"
          onKeyDown={(e) => {
            if (e.key === 'Escape') {
              e.stopPropagation();
              refocus.current = 'delete';
              setMode('view');
            }
          }}
        >
          <span>Delete this update? Its reactions go with it. This cannot be undone.</span>
          <button
            type="button"
            className={`${ui.btn} ${ui.danger}`}
            disabled={del.isPending}
            onClick={async () => {
              setError(null);
              try {
                await del.mutateAsync(u.id);
                onDeleted(u.id);
              } catch (err) {
                setError(msg(err, 'Could not delete the update.'));
                refocus.current = 'delete';
                setMode('view');
              }
            }}
          >
            Delete
          </button>
          <button
            type="button"
            className={ui.btn}
            autoFocus
            onClick={() => {
              refocus.current = 'delete';
              setMode('view');
            }}
          >
            Keep
          </button>
        </div>
      )}
      {mode !== 'edit' && error && <div role="alert">{error}</div>}
    </li>
  );
}

/** The Updates section of the project page (LAUN-196): the reminder schedule, a composer and the list, newest first. */
export function ProjectUpdates({ project, canPost }: { project: Project; canPost: boolean }) {
  const id = project.id;
  const q = useProjectUpdates(id);
  const { hash } = useLocation();
  const [highlight, setHighlight] = useState<string | null>(null);
  const handledHash = useRef<string | null>(null);
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);

  // A link `#update-<id>` (Copy link): once the updates have loaded (the query follows every page up to its cap),
  // scroll to it, focus it and mark it for a moment. A target that is not there is ignored. Re-runs on a hash change.
  const loaded = q.data !== undefined;
  useEffect(() => {
    const m = /^#(update-.+)$/.exec(hash);
    if (!m || !loaded || handledHash.current === hash) return;
    const el = document.getElementById(m[1]!);
    if (!el) return;
    handledHash.current = hash;
    const reduce = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;
    el.scrollIntoView?.({ block: 'center', behavior: reduce ? 'auto' : 'smooth' });
    el.focus({ preventScroll: true });
    setHighlight(m[1]!);
    if (timer.current) clearTimeout(timer.current);
    timer.current = setTimeout(() => setHighlight(null), 2500);
  }, [hash, loaded]);
  useEffect(() => () => clearTimeout(timer.current), []);
  useEffect(() => {
    if (!/^#update-/.test(hash)) handledHash.current = null;
  }, [hash]);

  // After a delete the focus goes to the next update, else the one before, else the heading.
  const afterDelete = (deleted: string) => {
    const list = q.data ?? [];
    const i = list.findIndex((x) => x.id === deleted);
    const next = list[i + 1] ?? list[i - 1];
    const el = (next && document.getElementById(`update-${next.id}`)) || document.getElementById('updates-h');
    el?.focus();
  };
  const post = useCreateProjectUpdate(id);
  const [health, setHealth] = useState<ProjectUpdateHealth>('on_track');
  const [body, setBody] = useState('');
  // Set at once (state would be one render late): a second Enter or click must not start a second post.
  const inFlight = useRef(false);
  // One key per attempt. A retry of the SAME draft keeps it; a changed draft or a success makes a new one.
  const attempt = useRef<{ key: string; draft: string } | null>(null);

  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (inFlight.current) return;
    const draft = JSON.stringify([health, body]);
    if (!attempt.current || attempt.current.draft !== draft) attempt.current = { key: uuid(), draft };
    inFlight.current = true;
    post.mutate(
      { body: { health, body }, key: attempt.current.key },
      {
        onSuccess: () => {
          attempt.current = null;
          setBody('');
        },
        onSettled: () => {
          inFlight.current = false;
        },
      },
    );
  };

  return (
    <section aria-labelledby="updates-h" className={styles.updates}>
      <h2 id="updates-h" tabIndex={-1} className={styles.h2}>
        Updates
      </h2>
      {canPost && (
        <>
          <h3 className={styles.subHead}>Reminder schedule</h3>
          <UpdateScheduleForm key={`${project.version}`} project={project} />
          <h3 className={styles.subHead}>Post an update</h3>
          <form onSubmit={submit} className={styles.updateForm} aria-label="Post an update">
            <div className={ui.field}>
              <label htmlFor="pu-health">Health</label>
              <select
                id="pu-health"
                className={ui.select}
                value={health}
                onChange={(e) => setHealth(e.target.value as ProjectUpdateHealth)}
              >
                {HEALTHS.map((h) => (
                  <option key={h} value={h}>
                    {HEALTH_LABEL[h]}
                  </option>
                ))}
              </select>
            </div>
            <div className={ui.field}>
              <label htmlFor="pu-body">Optional text</label>
              <textarea
                id="pu-body"
                className={ui.textarea}
                rows={3}
                maxLength={50000}
                placeholder="Plain text for now"
                value={body}
                onChange={(e) => setBody(e.target.value)}
              />
            </div>
            {post.isError && (
              <div role="alert">
                {post.error instanceof ApiError && post.error.message
                  ? post.error.message
                  : 'Could not post the update.'}
              </div>
            )}
            <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={post.isPending}>
              Post update
            </button>
          </form>
        </>
      )}
      {q.isPending ? (
        <SkeletonRows />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load updates" />
      ) : q.data.length === 0 ? (
        <p className={styles.muted}>No updates yet.</p>
      ) : (
        <ul className={styles.msList}>
          {q.data.map((u) => (
            <UpdateItem
              key={u.id}
              project={project}
              u={u}
              highlighted={highlight === `update-${u.id}`}
              onDeleted={afterDelete}
            />
          ))}
        </ul>
      )}
    </section>
  );
}
