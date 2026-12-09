import { useId, useRef, useState } from 'react';
import { ApiError } from '../../api/errors';
import { useProjectFollows, useProjectFollowWrites } from '../../api/projectFollows';
import type { ProjectFollowInput } from '../../api/types';
import ui from '../../styles/ui.module.css';
import { FOLLOW_CHOICES, followErrorText } from './projectFollowText';
import styles from './projects.module.css';

/**
 * LAUN-277 (decisions-T73). The follow control of a project: one button to follow, and when following a small
 * panel with the four choices and Unfollow. The server decides who is told and what; every text here is fixed.
 * While the list loads, or when the server refuses it (an agent token: 403), there is no control.
 */
export function ProjectFollowButton({ projectId }: { projectId: string }) {
  const q = useProjectFollows();
  const writes = useProjectFollowWrites();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const panel = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  if (!q.data) return null;
  const follow = q.data.find((f) => f.projectId === projectId);

  async function run(job: () => Promise<void>) {
    if (busy) return;
    setBusy(true);
    try {
      await job();
      setError(null);
    } catch (e) {
      setError(
        e instanceof ApiError && e.status === 404 ? 'This project no longer exists.' : followErrorText(),
      );
    } finally {
      setBusy(false);
    }
  }

  function close() {
    setOpen(false);
    trigger.current?.focus();
  }

  return (
    <span
      className={styles.followWrap}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && open) {
          e.stopPropagation();
          close();
        }
      }}
    >
      <button
        ref={trigger}
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        aria-expanded={follow ? open : undefined}
        aria-controls={follow ? panel : undefined}
        aria-disabled={busy || undefined}
        onClick={() => {
          if (!follow) void run(() => writes.save(projectId));
          else setOpen(!open);
        }}
      >
        {follow ? 'Following' : 'Follow'}
      </button>
      {!follow && error && (
        <span role="alert" className={styles.followError}>
          {error}
        </span>
      )}
      {follow && open && (
        <div
          id={panel}
          role="group"
          aria-label="What you hear about this project"
          className={styles.followPanel}
        >
          {FOLLOW_CHOICES.map((c) => (
            <label key={c.key} className={styles.followChoice}>
              <input
                type="checkbox"
                checked={follow[c.key as keyof ProjectFollowInput] ?? false}
                aria-disabled={busy || undefined}
                onChange={(e) => void run(() => writes.save(projectId, { [c.key]: e.target.checked }))}
              />
              <span>
                {c.label}
                <span className={styles.followHint}>{c.hint}</span>
              </span>
            </label>
          ))}
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-disabled={busy || undefined}
            onClick={() =>
              void run(async () => {
                await writes.remove(projectId);
                close();
              })
            }
          >
            Unfollow
          </button>
          {error && (
            <span role="alert" className={styles.followError}>
              {error}
            </span>
          )}
        </div>
      )}
    </span>
  );
}
