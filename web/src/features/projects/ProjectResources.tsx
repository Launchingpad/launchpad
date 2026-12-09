import { useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/errors';
import type { Project } from '../../api/types';
import { ErrorState, SkeletonRows } from '../../ui/States';
import {
  MAX_RESOURCES,
  useProjectResourceActions,
  useProjectResources,
  type ProjectResource,
} from './resourceQueries';
import ui from '../../styles/ui.module.css';
import styles from './projects.module.css';

const msg = (e: unknown, fallback: string) => (e instanceof ApiError && e.message ? e.message : fallback);

function hostOf(url: string): string {
  try {
    return new URL(url).hostname;
  } catch {
    return url;
  }
}

/** Where focus goes once the list has changed (a button that vanishes or is replaced must not drop focus to body). */
type Focus =
  { kind: 'row'; id: string } | { kind: 'rowIndex'; index: number } | { kind: 'heading' } | { kind: 'label' };

/**
 * The Resources section of the project page (LAUN-276, decisions-T69): external links with a label. A link is a
 * plain anchor with rel noopener noreferrer; nothing fetches it. Order is changed with the Up and Down buttons.
 * A button that is busy is aria-disabled (not disabled), so the focused button keeps focus.
 */
export function ProjectResources({ project, canEdit }: { project: Project; canEdit: boolean }) {
  const q = useProjectResources(project.id);
  const act = useProjectResourceActions(project.id);
  const [editing, setEditing] = useState<string | null>(null);
  const [label, setLabel] = useState('');
  const [url, setUrl] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [announce, setAnnounce] = useState('');
  const heading = useRef<HTMLHeadingElement>(null);
  const labelInput = useRef<HTMLInputElement>(null);
  const rows = useRef(new Map<string, HTMLAnchorElement>());
  const want = useRef<Focus | null>(null);

  const items = q.data ?? [];
  const full = items.length >= MAX_RESOURCES;
  const busy = act.add.isPending || act.edit.isPending || act.remove.isPending || act.reorder.isPending;

  // Apply the focus a finished action asked for, after the list re-rendered.
  useEffect(() => {
    const w = want.current;
    if (!w) return;
    want.current = null;
    if (w.kind === 'label') labelInput.current?.focus();
    else if (w.kind === 'heading') heading.current?.focus();
    else if (w.kind === 'row') rows.current.get(w.id)?.focus();
    else {
      const id = items[Math.min(w.index, items.length - 1)]?.id;
      (id ? rows.current.get(id) : heading.current)?.focus();
    }
  });

  const startEdit = (r: ProjectResource) => {
    setEditing(r.id);
    setLabel(r.label);
    setUrl(r.url);
    setError(null);
    want.current = { kind: 'label' };
  };
  const stopEdit = () => {
    setEditing(null);
    setLabel('');
    setUrl('');
  };
  const submit = (e: React.FormEvent) => {
    e.preventDefault();
    if (busy) return;
    setError(null);
    const body = { label: label.trim(), url: url.trim() };
    if (editing) {
      const id = editing;
      act.edit.mutate(
        { id, body },
        {
          onSuccess: () => {
            want.current = { kind: 'row', id };
            stopEdit();
          },
          onError: (er) => setError(msg(er, 'Could not save the link.')),
        },
      );
    } else {
      act.add.mutate(body, {
        onSuccess: () => {
          want.current = { kind: 'label' };
          stopEdit();
        },
        onError: (er) => setError(msg(er, 'Could not add the link.')),
      });
    }
  };
  const move = (i: number, d: -1 | 1) => {
    if (busy) return;
    setError(null);
    const ids = items.map((r) => r.id);
    const j = i + d;
    const moved = items[i]!;
    [ids[i], ids[j]] = [ids[j]!, ids[i]!];
    act.reorder.mutate(ids, {
      onSuccess: () => {
        want.current = { kind: 'row', id: moved.id };
        setAnnounce(`Moved ${moved.label} to position ${j + 1} of ${items.length}`);
      },
      onError: (er) => setError(msg(er, 'Could not reorder.')),
    });
  };
  const remove = (i: number) => {
    if (busy) return;
    setError(null);
    const r = items[i]!;
    act.remove.mutate(r.id, {
      onSuccess: () => {
        if (editing === r.id) stopEdit();
        // The neighbour that takes its place (the next row, else the previous one), else the heading.
        want.current = items.length > 1 ? { kind: 'rowIndex', index: i } : { kind: 'heading' };
        setAnnounce(`Removed ${r.label}`);
      },
      onError: (er) => setError(msg(er, 'Could not remove the link.')),
    });
  };

  return (
    <section aria-labelledby="resources-h" className={styles.updates}>
      <h2 id="resources-h" className={styles.h2} ref={heading} tabIndex={-1}>
        Resources
      </h2>
      <div role="status" aria-live="polite" className="sr-only">
        {announce}
      </div>
      {q.isPending ? (
        <SkeletonRows />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} title="Could not load resources" />
      ) : items.length === 0 ? (
        <p className={styles.muted}>No links yet.</p>
      ) : (
        <ul className={styles.msList} aria-label="Project resources">
          {items.map((r, i) => {
            const who = `${r.label} (${hostOf(r.url)}, ${i + 1} of ${items.length})`;
            return (
              <li key={r.id} className={styles.resourceRow}>
                <a
                  href={r.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className={styles.resourceLink}
                  ref={(el) => {
                    if (el) rows.current.set(r.id, el);
                    else rows.current.delete(r.id);
                  }}
                >
                  {r.label}
                </a>
                <span className={`${styles.muted} ${styles.resourceUrl}`}>{r.url}</span>
                {canEdit && (
                  <span className={styles.resourceActions}>
                    <button
                      type="button"
                      className={ui.btn}
                      aria-label={`Move ${who} up`}
                      aria-disabled={i === 0 || busy}
                      onClick={() => i > 0 && move(i, -1)}
                    >
                      Up
                    </button>
                    <button
                      type="button"
                      className={ui.btn}
                      aria-label={`Move ${who} down`}
                      aria-disabled={i === items.length - 1 || busy}
                      onClick={() => i < items.length - 1 && move(i, 1)}
                    >
                      Down
                    </button>
                    <button
                      type="button"
                      className={ui.btn}
                      aria-label={`Edit ${who}`}
                      onClick={() => startEdit(r)}
                    >
                      Edit
                    </button>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.danger}`}
                      aria-label={`Remove ${who}`}
                      aria-disabled={busy}
                      onClick={() => remove(i)}
                    >
                      Remove
                    </button>
                  </span>
                )}
              </li>
            );
          })}
        </ul>
      )}
      {/* Outside the form: the form is hidden when the project is full, and a failed remove has no form. */}
      {error && <div role="alert">{error}</div>}
      {canEdit && !q.isPending && !q.isError && (editing || !full) && (
        <form
          onSubmit={submit}
          className={styles.updateForm}
          aria-label={editing ? 'Edit link' : 'Add a link'}
        >
          <div className={ui.field}>
            <label htmlFor="pr-label">Label</label>
            <input
              id="pr-label"
              ref={labelInput}
              className={ui.input}
              required
              maxLength={100}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
            />
          </div>
          <div className={ui.field}>
            <label htmlFor="pr-url">URL</label>
            <input
              id="pr-url"
              className={ui.input}
              type="url"
              required
              maxLength={2048}
              placeholder="https://"
              value={url}
              onChange={(e) => setUrl(e.target.value)}
            />
          </div>
          <div className={styles.resourceActions}>
            <button type="submit" className={`${ui.btn} ${ui.primary}`} aria-disabled={busy}>
              {editing ? 'Save link' : 'Add link'}
            </button>
            {editing && (
              <button type="button" className={ui.btn} onClick={stopEdit}>
                Cancel
              </button>
            )}
          </div>
        </form>
      )}
      {canEdit && !editing && full && (
        <p className={styles.muted}>A project holds at most {MAX_RESOURCES} links.</p>
      )}
    </section>
  );
}
