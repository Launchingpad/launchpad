import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { ApiError } from '../../api/errors';
import {
  useCreateRecurringIssue,
  useDeleteRecurringIssue,
  useLabels,
  useRecurringIssues,
  useUpdateRecurringIssue,
} from '../../api/queries';
import type { RecurringIssue, UpdateRecurringIssueInput } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import rec from './recurring.module.css';
import {
  DEFAULT_RUN_TIME,
  ISO_WEEKDAYS,
  RepeatFields,
  repeatBody,
  repeatValid,
  UNIT,
  type Frequency,
  type RepeatValue,
} from './repeat';

const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

function ordinal(n: number): string {
  const rest = n % 100;
  if (rest >= 11 && rest <= 13) return `${n}th`;
  return `${n}${({ 1: 'st', 2: 'nd', 3: 'rd' } as Record<number, string>)[n % 10] ?? 'th'}`;
}

/** The weekday or day of the month a schedule repeats on, from its start date ("2026-11-20"). */
export function repeatsOn(frequency: Frequency, startDate: string): string {
  const [y, m, d] = startDate.split('-').map(Number);
  if (!y || !m || !d) return '';
  if (frequency === 'weekly') return `on ${WEEKDAYS[new Date(Date.UTC(y, m - 1, d)).getUTCDay()]}s`;
  if (frequency === 'monthly')
    return d > 28 ? `on the ${ordinal(d)} (the last day in a shorter month)` : `on the ${ordinal(d)}`;
  return '';
}

/** "Every day", "Every 3 weeks on Fridays", "Every week on Mondays and Wednesdays at 09:30". */
export function recurringSummary(
  r: Pick<RecurringIssue, 'frequency' | 'interval'> & {
    startDate?: string;
    weekdays?: number[];
    runTime?: string;
  },
): string {
  const [one, many] = UNIT[r.frequency];
  const base = r.interval === 1 ? `Every ${one}` : `Every ${r.interval} ${many}`;
  let on = r.startDate ? repeatsOn(r.frequency, r.startDate) : '';
  if (r.frequency === 'weekly' && r.weekdays && r.weekdays.length > 0) {
    const names = r.weekdays.map((n) => `${ISO_WEEKDAYS.find((d) => d.n === n)?.long ?? n}s`);
    on = `on ${names.length > 1 ? `${names.slice(0, -1).join(', ')} and ${names.at(-1)}` : names[0]}`;
  }
  const at = r.runTime && r.runTime !== DEFAULT_RUN_TIME ? ` at ${r.runTime}` : '';
  return `${on ? `${base} ${on}` : base}${at}`;
}

/** A moment in the team's time zone, e.g. "20 Nov 2026, 00:01 (Europe/London)". */
export function inZone(iso: string, zone: string): string {
  const at = new Date(iso);
  try {
    return `${at.toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short', timeZone: zone })} (${zone})`;
  } catch {
    return (
      at.toLocaleString('en-GB', { dateStyle: 'medium', timeStyle: 'short', timeZone: 'UTC' }) + ' (UTC)'
    );
  }
}

/** Why a schedule is paused, in words (a fixed set from the server). */
export function pausedText(reason: RecurringIssue['pausedReason']): string {
  switch (reason) {
    case 'creator':
      return 'paused: its creator is no longer an active member';
    case 'access':
      return 'paused: its creator lost access to this team';
    case 'errors':
      return 'paused: five runs failed in a row';
    default:
      return 'paused';
  }
}

export function recurringErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 403) return 'You do not have access to change recurring issues.';
    if (err.status === 404) return 'That recurring issue or team no longer exists.';
    if (err.status === 0) return 'Could not reach the server. Nothing changed. Try again.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
    if (err.status === 400) return 'The server refused that value. Check the title and the schedule.';
  }
  return 'Could not save the recurring issue. Nothing changed. Try again.';
}

const sameList = (a: readonly unknown[], b: readonly unknown[]) =>
  a.length === b.length && [...a].sort().join() === [...b].sort().join();

/**
 * The schedule form. Without `existing` it adds a schedule (from scratch, or copying `issue`); with it, it edits that
 * schedule and sends only what changed (LAUN-392).
 */
function RecurringForm({
  teamKey,
  issue,
  initialTitle,
  initialLabels,
  existing,
  onDone,
  onCancel,
}: {
  teamKey: string;
  /** Identifier of the issue the schedule copies (the "make recurring" action). */
  issue?: string;
  initialTitle?: string;
  /** Label ids of that issue: preselected, and copied to every new issue. */
  initialLabels?: string[];
  existing?: RecurringIssue;
  onDone: () => void;
  onCancel?: () => void;
}) {
  const create = useCreateRecurringIssue(teamKey);
  const update = useUpdateRecurringIssue(teamKey);
  const labels = useLabels(teamKey);
  const [title, setTitle] = useState(existing?.title ?? initialTitle ?? '');
  const [repeat, setRepeat] = useState<RepeatValue>(
    existing
      ? {
          mode: existing.frequency,
          interval: existing.interval,
          weekdays: existing.weekdays,
          runTime: existing.runTime,
        }
      : { mode: 'weekly', interval: 1, weekdays: [], runTime: DEFAULT_RUN_TIME },
  );
  const [dueIn, setDueIn] = useState(existing?.dueInDays != null ? String(existing.dueInDays) : '');
  const [startDate, setStartDate] = useState(existing?.startDate ?? '');
  const [labelIds, setLabelIds] = useState<string[]>(existing?.labelIds ?? initialLabels ?? []);
  const [wait, setWait] = useState(existing?.waitForDone ?? false);
  const [error, setError] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;
  const freq: Frequency = repeat.mode === 'none' ? 'weekly' : repeat.mode;
  const valid =
    (issue !== undefined || title.trim() !== '') &&
    repeatValid(repeat) &&
    (dueIn === '' || (Number(dueIn) >= 0 && Number(dueIn) <= 365));
  const pickable = labels.data ?? [];
  // The fields that differ from the saved schedule. An edit with none has nothing to save.
  const editBody: UpdateRecurringIssueInput = {};
  if (existing) {
    if (title.trim() !== existing.title) editBody.title = title.trim();
    if (freq !== existing.frequency) editBody.frequency = freq;
    if (repeat.interval !== existing.interval) editBody.interval = repeat.interval;
    if (repeat.runTime !== existing.runTime) editBody.runTime = repeat.runTime;
    const days = freq === 'weekly' ? repeat.weekdays : [];
    if (!sameList(days, existing.weekdays)) editBody.weekdays = [...days].sort();
    if (startDate !== '' && startDate !== existing.startDate) editBody.startDate = startDate;
    const due = dueIn === '' ? null : Number(dueIn);
    if (due !== existing.dueInDays) editBody.dueInDays = due;
    if (wait !== existing.waitForDone) editBody.waitForDone = wait;
    if (!sameList(labelIds, existing.labelIds)) editBody.labels = labelIds;
  }
  const dirty = !existing || Object.keys(editBody).length > 0;
  const titleRef = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (existing) titleRef.current?.focus(); // an edit opens on its title
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  function submit() {
    setError(null);
    const opts = { onSuccess: onDone, onError: (e: unknown) => setError(recurringErrorText(e)) };
    const sched = repeatBody({ ...repeat, mode: freq });
    if (existing) {
      update.mutate({ id: existing.id, body: editBody }, opts);
      return;
    }
    create.mutate(
      {
        ...sched,
        ...(issue ? { issue } : {}),
        ...(issue === undefined || title.trim() !== initialTitle ? { title: title.trim() } : {}),
        ...(dueIn !== '' ? { dueInDays: Number(dueIn) } : {}),
        ...(startDate !== '' ? { startDate } : {}),
        ...(wait ? { waitForDone: true } : {}),
        // From an issue the labels are sent always: an empty list means none, not "copy".
        ...(labelIds.length > 0 || issue !== undefined ? { labels: labelIds } : {}),
      },
      opts,
    );
  }

  const idp = existing ? `rec-${existing.id}` : 'rec';
  return (
    <form
      className={`${rec.form} ${existing ? rec.editRow : ''}`}
      aria-label={existing ? `Edit ${existing.title}` : undefined}
      onSubmit={(e) => {
        e.preventDefault();
        if (valid) submit();
      }}
    >
      <fieldset disabled={pending} style={{ border: 0, margin: 0, padding: 0, minWidth: 0 }}>
        <legend className="sr-only">{existing ? 'Edit recurring issue' : 'New recurring issue'}</legend>
        <div className={ui.field}>
          <label htmlFor={`${idp}-title`}>Title</label>
          <input
            id={`${idp}-title`}
            className={ui.input}
            value={title}
            maxLength={500}
            onChange={(e) => setTitle(e.target.value)}
            data-autofocus
            ref={titleRef}
          />
        </div>
        <RepeatFields value={repeat} onChange={setRepeat} idPrefix={idp} />
        <div className={ui.field}>
          <label htmlFor={`${idp}-start`}>
            {existing ? 'Start date' : 'Start date (optional, default today)'}
          </label>
          <input
            id={`${idp}-start`}
            className={ui.input}
            type="date"
            min="2000-01-01"
            max="2100-12-31"
            value={startDate}
            onChange={(e) => setStartDate(e.target.value)}
          />
          {startDate !== '' && repeatsOn(freq, startDate) !== '' && repeat.weekdays.length === 0 && (
            <span className={ui.hint}>Repeats {repeatsOn(freq, startDate)}.</span>
          )}
        </div>
        <div className={ui.field}>
          <label htmlFor={`${idp}-due`}>Due after (days, optional)</label>
          <input
            id={`${idp}-due`}
            className={ui.input}
            type="number"
            min={0}
            max={365}
            value={dueIn}
            onChange={(e) => setDueIn(e.target.value)}
          />
        </div>
        {pickable.length > 0 && (
          <fieldset className={rec.labelBoxes}>
            <legend>Labels for every new issue</legend>
            {pickable.map((l) => (
              <label key={l.id} className={rec.labelBox}>
                <input
                  type="checkbox"
                  checked={labelIds.includes(l.id)}
                  onChange={(e) =>
                    setLabelIds((cur) => (e.target.checked ? [...cur, l.id] : cur.filter((x) => x !== l.id)))
                  }
                />
                <span>{l.name}</span>
              </label>
            ))}
          </fieldset>
        )}
        <label className={rec.labelBox}>
          <input type="checkbox" checked={wait} onChange={(e) => setWait(e.target.checked)} />
          <span>Wait until the last issue is done before making a new one</span>
        </label>
      </fieldset>
      <p className={ui.hint}>
        The team makes a new issue at the chosen time in its time zone on each due day. The next one comes at
        the next due time. Changing the schedule later does not change issues it already made.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.actions}>
        {onCancel && (
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onCancel}>
            Cancel
          </button>
        )}
        <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={!valid || pending || !dirty}>
          {existing ? 'Save changes' : 'Add recurring issue'}
        </button>
      </div>
    </form>
  );
}

/** The recurring issues of one team: list, edit, pause or resume, delete, add (LAUN-263, LAUN-392). */
export function RecurringIssuesDialog({ teamKey, onClose }: { teamKey: string; onClose: () => void }) {
  const org = useOrgSlug();
  const list = useRecurringIssues(teamKey);
  const update = useUpdateRecurringIssue(teamKey);
  const remove = useDeleteRecurringIssue(teamKey);
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<string | null>(null);
  // After Save or Cancel the focus goes back to the row's Edit button (the form it was in is gone).
  const backTo = useRef<string | null>(null);
  useEffect(() => {
    if (editing === null && backTo.current) {
      document.getElementById(`rec-edit-${backTo.current}`)?.focus();
      backTo.current = null;
    }
  }, [editing, list.data]);
  const closeEdit = (id: string) => {
    backTo.current = id;
    setEditing(null);
  };
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const fail = (e: unknown) => setError(recurringErrorText(e));

  return (
    <Dialog title={`Recurring issues for ${teamKey}`} width={560} onClose={onClose}>
      {list.isPending ? (
        <p className={ui.hint} role="status">
          Loading
        </p>
      ) : list.isError ? (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          Could not load the recurring issues.
        </p>
      ) : list.data.length === 0 ? (
        <p className={ui.hint}>No recurring issues yet.</p>
      ) : (
        <ul className={rec.list} aria-label="Recurring issues">
          {list.data.map((r) => (
            <li key={r.id} className={rec.item}>
              {editing === r.id ? (
                <RecurringForm
                  teamKey={teamKey}
                  existing={r}
                  onDone={() => closeEdit(r.id)}
                  onCancel={() => closeEdit(r.id)}
                />
              ) : (
                <>
                  <div className={rec.itemText}>
                    <div className={rec.title}>{r.title}</div>
                    <div className={rec.meta}>
                      {recurringSummary(r)}, from {r.startDate}
                      {r.paused
                        ? `, ${pausedText(r.pausedReason)}`
                        : `, next ${inZone(r.nextRunAt, r.timeZone)}`}
                    </div>
                    <div className={rec.meta}>
                      {r.lastRunAt ? `Last made ${inZone(r.lastRunAt, r.timeZone)}` : 'Nothing made yet'}
                      {r.lastIssueIdentifier && (
                        <>
                          {' ('}
                          <Link className={rec.link} to={`/${org}/issue/${r.lastIssueIdentifier}`}>
                            {r.lastIssueIdentifier}
                          </Link>
                          {')'}
                        </>
                      )}
                      {r.failCount > 0 && !r.paused
                        ? `, ${r.failCount} failed ${r.failCount === 1 ? 'run' : 'runs'} in a row, retrying`
                        : ''}
                    </div>
                    {(r.waitForDone || r.labelIds.length > 0) && (
                      <div className={rec.meta}>
                        {[
                          r.waitForDone && 'Waits until the last issue is done',
                          r.labelIds.length > 0 &&
                            `${r.labelIds.length} ${r.labelIds.length === 1 ? 'label' : 'labels'}`,
                        ]
                          .filter(Boolean)
                          .join(', ')}
                      </div>
                    )}
                  </div>
                  {confirmDelete === r.id ? (
                    <>
                      <span className={rec.meta} role="alert">
                        Delete this schedule? Issues it made stay.
                      </span>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        aria-label={`Confirm delete ${r.title}`}
                        disabled={remove.isPending}
                        onClick={() => {
                          setError(null);
                          remove.mutate(r.id, { onError: fail, onSettled: () => setConfirmDelete(null) });
                        }}
                      >
                        Confirm delete
                      </button>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        aria-label={`Keep ${r.title}`}
                        onClick={() => setConfirmDelete(null)}
                      >
                        Keep
                      </button>
                    </>
                  ) : (
                    <>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        id={`rec-edit-${r.id}`}
                        aria-label={`Edit ${r.title}`}
                        onClick={() => {
                          setError(null);
                          setAdding(false);
                          setEditing(r.id);
                        }}
                      >
                        Edit
                      </button>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        aria-label={`${r.paused ? 'Resume' : 'Pause'} ${r.title}`}
                        disabled={update.isPending}
                        onClick={() => {
                          setError(null);
                          update.mutate({ id: r.id, body: { paused: !r.paused } }, { onError: fail });
                        }}
                      >
                        {r.paused ? 'Resume' : 'Pause'}
                      </button>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        aria-label={`Delete ${r.title}`}
                        onClick={() => setConfirmDelete(r.id)}
                      >
                        Delete
                      </button>
                    </>
                  )}
                </>
              )}
            </li>
          ))}
        </ul>
      )}
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      {adding ? (
        <RecurringForm teamKey={teamKey} onDone={() => setAdding(false)} onCancel={() => setAdding(false)} />
      ) : (
        <div className={styles.actions}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Close
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.primary}`}
            onClick={() => {
              setEditing(null);
              setAdding(true);
            }}
          >
            Add recurring issue
          </button>
        </div>
      )}
    </Dialog>
  );
}

/** "Make recurring" on an issue page: a schedule that copies this issue's fields and labels. */
export function MakeRecurringDialog({
  teamKey,
  identifier,
  title,
  labelIds,
  onDone,
  onClose,
}: {
  teamKey: string;
  identifier: string;
  title: string;
  labelIds?: string[];
  onDone: () => void;
  onClose: () => void;
}) {
  return (
    <Dialog title={`Make ${identifier} recurring`} width={480} onClose={onClose}>
      <RecurringForm
        teamKey={teamKey}
        issue={identifier}
        initialTitle={title}
        initialLabels={labelIds ?? []}
        onDone={onDone}
        onCancel={onClose}
      />
    </Dialog>
  );
}
