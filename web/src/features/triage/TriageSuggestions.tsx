import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { errorMessage } from '../../api/errors';
import { useDecideSuggestion, useIssueSuggestions } from '../../api/queries';
import type { SuggestionKind } from '../../api/types';
import { uuid } from '../../lib/uuid';
import { StatusIcon } from '../../ui/Icons';
import ui from '../../styles/ui.module.css';
import styles from './suggestions.module.css';

// LAUN-314 (decisions-T118): rule-based hints for a triage issue. No model and no outside service: the server
// reads the issues the caller can see. Accept applies the hint through the normal write; Dismiss hides it for
// the caller. Nothing is applied by itself.

const REASON: Record<string, string> = {
  similar: 'on a similar issue',
  reporter: "in the reporter's recent issues",
};
const why = (reasons: string[]) => reasons.map((r) => REASON[r] ?? r).join(', ');

function Actions({
  label,
  busy,
  onAccept,
  onDismiss,
}: {
  label: string;
  busy: boolean;
  onAccept: () => void;
  onDismiss: () => void;
}) {
  return (
    <>
      <button
        type="button"
        className={ui.btn}
        disabled={busy}
        aria-label={`Accept ${label}`}
        onClick={onAccept}
      >
        Accept
      </button>
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        disabled={busy}
        aria-label={`Dismiss ${label}`}
        onClick={onDismiss}
      >
        Dismiss
      </button>
    </>
  );
}

/** The hints of one issue; nothing is drawn when there are none, until the person has acted. */
export function TriageSuggestions({ identifier }: { identifier: string }) {
  const org = useOrgSlug();
  const q = useIssueSuggestions(identifier);
  const decide = useDecideSuggestion(identifier);
  const [error, setError] = useState<string | null>(null);
  const [acted, setActed] = useState(false);
  // One Idempotency-Key per hint (kind and value): a retry of the same hint reuses its key, a different
  // hint never does, so a failed accept cannot be answered with the stored reply of another body.
  const keys = useRef(new Map<string, string>());
  const heading = useRef<HTMLHeadingElement>(null);
  const focusHeading = useRef(false);
  const s = q.data;
  const open = s ? s.duplicates.length + s.labels.length + s.assignees.length : 0;
  // After a hint is gone (and its button with it), keyboard focus moves to the heading.
  useEffect(() => {
    if (focusHeading.current) {
      focusHeading.current = false;
      heading.current?.focus();
    }
  });
  if (q.isError) {
    return (
      <p role="alert" className={ui.hint}>
        Suggestions are not available right now.
      </p>
    );
  }
  if (!s || (open === 0 && !acted && !error)) return null;

  const run = (accept: boolean, kind: SuggestionKind, value: string) => {
    setError(null);
    const id = `${accept ? 'a' : 'd'}:${kind}:${value}`;
    const idempotencyKey = keys.current.get(id) ?? uuid();
    keys.current.set(id, idempotencyKey);
    decide.mutate(
      { accept, kind, value, idempotencyKey },
      {
        onSuccess: () => {
          keys.current.delete(id);
          setActed(true);
          focusHeading.current = true;
        },
        onError: (e) => setError(errorMessage(e)),
      },
    );
  };
  const busy = decide.isPending;

  return (
    <section className={styles.block} aria-label="Suggestions">
      <h2 className={styles.title} ref={heading} tabIndex={-1}>
        Suggestions
      </h2>
      {open === 0 && <p className={styles.why}>No more suggestions.</p>}
      {s.duplicates.length > 0 && (
        <div className={styles.group}>
          <h3 className={styles.groupTitle}>Possible duplicates</h3>
          <ul className={styles.list}>
            {s.duplicates.map((d) => (
              <li key={d.issue.id} className={styles.row}>
                {d.issue.stateType && <StatusIcon type={d.issue.stateType} color="currentColor" />}
                <Link to={`/${org}/issue/${d.issue.identifier}`} className={styles.what}>
                  {d.issue.identifier} {d.issue.title}
                </Link>
                <span className={styles.why}>{Math.round(d.score * 100)}% alike</span>
                <Actions
                  label={`duplicate of ${d.issue.identifier}`}
                  busy={busy}
                  onAccept={() => run(true, 'duplicate', d.issue.identifier)}
                  onDismiss={() => run(false, 'duplicate', d.issue.identifier)}
                />
              </li>
            ))}
          </ul>
        </div>
      )}
      {s.labels.length > 0 && (
        <div className={styles.group}>
          <h3 className={styles.groupTitle}>Labels</h3>
          <ul className={styles.list}>
            {s.labels.map((l) => (
              <li key={l.id} className={styles.row}>
                <span className={styles.what}>
                  <span className={styles.dot} style={{ background: l.color }} aria-hidden="true" />
                  {l.name}
                </span>
                <span className={styles.why}>{why(l.reasons)}</span>
                <Actions
                  label={`label ${l.name}`}
                  busy={busy}
                  onAccept={() => run(true, 'label', l.id)}
                  onDismiss={() => run(false, 'label', l.id)}
                />
              </li>
            ))}
          </ul>
        </div>
      )}
      {s.assignees.length > 0 && (
        <div className={styles.group}>
          <h3 className={styles.groupTitle}>Assignee</h3>
          <ul className={styles.list}>
            {s.assignees.map((a) => (
              <li key={a.user.id} className={styles.row}>
                <span className={styles.what}>{a.user.name || a.user.username}</span>
                <span className={styles.why}>{why(a.reasons)}</span>
                <Actions
                  label={`assignee ${a.user.name || a.user.username}`}
                  busy={busy}
                  onAccept={() => run(true, 'assignee', a.user.id)}
                  onDismiss={() => run(false, 'assignee', a.user.id)}
                />
              </li>
            ))}
          </ul>
        </div>
      )}
      {error && (
        <span role="alert" className={ui.hint}>
          {error}
        </span>
      )}
    </section>
  );
}
