import { useId, useRef, useState, type FormEvent } from 'react';
import {
  useCreateInitiativeUpdate,
  useDeleteInitiativeUpdate,
  useEditInitiativeUpdate,
  useInitiativeUpdates,
  type Initiative,
  type InitiativeUpdate,
  type InitiativeUpdateHealth,
} from '../../api/initiatives';
import { ApiError } from '../../api/errors';
import { fullDate, relativeTime } from '../../lib/time';
import { uuid } from '../../lib/uuid';
import ui from '../../styles/ui.module.css';
import { PersonName } from '../../ui/PersonName';
import { ErrorState, SkeletonRows } from '../../ui/States';
import { useAuthedSession } from '../auth/session';
import { useIsOrgAdmin } from '../settings/access';
import { INITIATIVE_HEALTHS, INITIATIVE_HEALTH_LABEL, InitiativeHealth } from './InitiativeHealth';
import styles from './initiatives.module.css';

const msg = (e: unknown, fallback: string) => (e instanceof ApiError && e.message ? e.message : fallback);

function UpdateItem({ initiative, u }: { initiative: Initiative; u: InitiativeUpdate }) {
  const { user } = useAuthedSession();
  const isAdmin = useIsOrgAdmin();
  const edit = useEditInitiativeUpdate(initiative.id);
  const del = useDeleteInitiativeUpdate(initiative.id);
  const [mode, setMode] = useState<'view' | 'edit' | 'delete'>('view');
  const [health, setHealth] = useState<InitiativeUpdateHealth>(u.health);
  const [body, setBody] = useState(u.body);
  const [error, setError] = useState<string | null>(null);
  const mine = u.author?.id === user.id;
  // An archived initiative is read-only, and so are its updates: the server answers 409 to a post, edit or
  // delete until it is restored (decisions-T136 #9).
  const archived = initiative.archivedAt !== null;
  const canEdit = mine && !archived;
  const canDelete = !archived && (mine || isAdmin);

  async function save(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const change: { health?: InitiativeUpdateHealth; body?: string } = {};
    if (health !== u.health) change.health = health;
    if (body !== u.body) change.body = body;
    try {
      if (change.health !== undefined || change.body !== undefined) {
        await edit.mutateAsync({ update: u.id, body: change });
      }
      setMode('view');
    } catch (err) {
      setError(msg(err, 'Could not save the update.'));
    }
  }

  return (
    <li id={`update-${u.id}`} className={styles.update}>
      <div className={styles.updateHead}>
        <InitiativeHealth health={u.health} />
        <span className={styles.muted}>
          <PersonName person={u.author} fallback="Someone" /> · {relativeTime(u.createdAt)}
          {u.editedAt && (
            <>
              {' · '}
              <time dateTime={u.editedAt} title={fullDate(u.editedAt)}>
                edited {relativeTime(u.editedAt)}
              </time>
              {u.editedHealthChanged && ', health changed'}
            </>
          )}
        </span>
      </div>
      {mode === 'edit' ? (
        <form aria-label="Edit update" onSubmit={(e) => void save(e)} className={styles.updateForm}>
          <label className="sr-only" htmlFor={`eh-${u.id}`}>
            Health
          </label>
          <select
            id={`eh-${u.id}`}
            className={ui.select}
            value={health}
            onChange={(e) => setHealth(e.target.value as InitiativeUpdateHealth)}
          >
            {INITIATIVE_HEALTHS.map((h) => (
              <option key={h} value={h}>
                {INITIATIVE_HEALTH_LABEL[h]}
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
          <div className={styles.updateHead}>
            <button
              type="submit"
              className={`${ui.btn} ${ui.primary}`}
              aria-disabled={edit.isPending || undefined}
            >
              Save
            </button>
            <button
              type="button"
              className={ui.btn}
              onClick={() => {
                setMode('view');
                setHealth(u.health);
                setBody(u.body);
                setError(null);
              }}
            >
              Cancel
            </button>
          </div>
        </form>
      ) : (
        u.body && <p className={styles.updateBody}>{u.body}</p>
      )}
      {mode === 'view' && (canEdit || canDelete) && (
        <div className={styles.updateHead}>
          {canEdit && (
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setMode('edit')}>
              Edit
            </button>
          )}
          {canDelete && (
            <button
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
        <div className={ui.banner} role="alertdialog" aria-label="Confirm delete">
          <span>Delete this update? This cannot be undone.</span>
          <button
            type="button"
            className={`${ui.btn} ${ui.danger}`}
            aria-disabled={del.isPending || undefined}
            onClick={async () => {
              setError(null);
              try {
                await del.mutateAsync(u.id);
              } catch (err) {
                setError(msg(err, 'Could not delete the update.'));
                setMode('view');
              }
            }}
          >
            Delete
          </button>
          <button type="button" className={ui.btn} autoFocus onClick={() => setMode('view')}>
            Keep
          </button>
        </div>
      )}
      {mode !== 'edit' && error && <div role="alert">{error}</div>}
    </li>
  );
}

/** The Updates section of the initiative page (LAUN-272): a composer and the list, newest first. */
export function InitiativeUpdates({ initiative }: { initiative: Initiative }) {
  const ids = useId();
  const q = useInitiativeUpdates(initiative.id);
  const post = useCreateInitiativeUpdate(initiative.id);
  const [health, setHealth] = useState<InitiativeUpdateHealth>('on_track');
  const [body, setBody] = useState('');
  const [problem, setProblem] = useState<string | null>(null);
  // Set at once (state is one render late): a second click must not start a second post.
  const inFlight = useRef(false);
  // One key per attempt. A retry of the SAME draft keeps it; a changed draft or a success makes a new one.
  const attempt = useRef<{ key: string; draft: string } | null>(null);
  const archived = initiative.archivedAt !== null;

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (inFlight.current) return;
    const draft = JSON.stringify([health, body]);
    if (!attempt.current || attempt.current.draft !== draft) attempt.current = { key: uuid(), draft };
    inFlight.current = true;
    setProblem(null);
    try {
      await post.mutateAsync({ body: { health, body }, key: attempt.current.key });
      attempt.current = null;
      setBody('');
    } catch (err) {
      setProblem(msg(err, 'Could not post the update.'));
    } finally {
      inFlight.current = false;
    }
  }

  return (
    <section className={styles.section} aria-labelledby={`${ids}-h`}>
      <h2 id={`${ids}-h`}>Updates</h2>
      {!archived && (
        <form onSubmit={(e) => void submit(e)} className={styles.updateForm} aria-label="Post an update">
          <label htmlFor={`${ids}-health`}>Health</label>
          <select
            id={`${ids}-health`}
            className={ui.select}
            value={health}
            onChange={(e) => setHealth(e.target.value as InitiativeUpdateHealth)}
          >
            {INITIATIVE_HEALTHS.map((h) => (
              <option key={h} value={h}>
                {INITIATIVE_HEALTH_LABEL[h]}
              </option>
            ))}
          </select>
          <label htmlFor={`${ids}-body`}>Optional text</label>
          <textarea
            id={`${ids}-body`}
            className={ui.textarea}
            rows={3}
            maxLength={50000}
            placeholder="Plain text for now"
            value={body}
            onChange={(e) => setBody(e.target.value)}
          />
          {problem && (
            <p role="alert" className={styles.problem}>
              {problem}
            </p>
          )}
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            aria-disabled={post.isPending || undefined}
          >
            Post update
          </button>
        </form>
      )}
      <div className={styles.card}>
        {q.isPending ? (
          <SkeletonRows />
        ) : q.isError ? (
          <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load updates" />
        ) : q.data.length === 0 ? (
          <p className={styles.empty}>No updates yet.</p>
        ) : (
          <ul className={styles.updateList}>
            {q.data.map((u) => (
              <UpdateItem key={u.id} initiative={initiative} u={u} />
            ))}
          </ul>
        )}
      </div>
    </section>
  );
}
