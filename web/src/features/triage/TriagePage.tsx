import { useEffect, useRef, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import {
  useTeams,
  useTriageCounts,
  useTriageDecision,
  useTriageIssues,
  useTriageSnooze,
  type TriageDecisionInput,
} from '../../api/queries';
import type { Issue } from '../../api/types';
import { useHotkeys } from '../../lib/hotkeys';
import { usePageTitle } from '../../lib/documentTitle';
import { relativeTime, fullDate } from '../../lib/time';
import { Dialog } from '../../ui/Dialog';
import { PriorityIcon, StatusIcon } from '../../ui/Icons';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { IssueSearchPicker } from '../issues/IssueSearchPicker';
import ui from '../../styles/ui.module.css';
import styles from './triage.module.css';

type Action = Exclude<TriageDecisionInput['action'], 'undo'>;
type Carry = NonNullable<TriageDecisionInput['carryOver']>[number];
const CARRY: { key: Carry; label: string }[] = [
  { key: 'comments', label: 'Comments' },
  { key: 'attachments', label: 'Files and links' },
  { key: 'relations', label: 'Relations' },
  { key: 'followers', label: 'Followers' },
];
type View = 'queue' | 'snoozed';
type Dialogue = { kind: Action; issue: Issue } | { kind: 'snooze'; issue: Issue } | null;

/** What a refused triage call says (decisions-T94). The server text is shown for a 400 (a bad original). */
function failText(e: unknown, what: string, undo = false): string {
  if (e instanceof ApiError) {
    if (e.status === 403 && undo) return 'Only the person who triaged this issue can undo it.';
    if (e.status === 403) return 'Write access is needed to triage an issue.';
    if (e.status === 503 && e.code === 'attachments_unavailable')
      return 'Files are not available on this server, so they cannot be copied. Copy without files.';
    if (e.status === 404) return `${what} is gone, or you cannot see it.`;
    // The server says which conflict it is: not in Triage, archived, no canceled state, a duplicate that exists.
    if (e.status === 409 && e.message) return `${what}: ${e.message}. The list is refreshed.`;
    if (e.status === 400 && e.message) return e.message;
  }
  return `Could not triage ${what}. Try again.`;
}

/** The first morning from now, in the browser's own time zone: tomorrow at 09:00. */
function tomorrowMorning(now = new Date()): Date {
  const d = new Date(now);
  d.setDate(d.getDate() + 1);
  d.setHours(9, 0, 0, 0);
  return d;
}

/** The next Monday at 09:00 (a week away at most, never today). */
function nextWeek(now = new Date()): Date {
  const d = new Date(now);
  d.setDate(d.getDate() + ((8 - d.getDay()) % 7 || 7));
  d.setHours(9, 0, 0, 0);
  return d;
}

/**
 * The Triage inbox of one team (LAUN-281, decisions-T94 #22): the issues in a Triage state, newest activity first,
 * with accept (a), decline (d), mark as duplicate (m) and snooze (s). The snooze is the caller's own and private;
 * it is not the notification snooze of the notification inbox. j/k or the arrows move the row, Enter opens it.
 */
export function TriagePage() {
  const org = useOrgSlug();
  const { team = '' } = useParams();
  const teams = useTeams();
  const teamRow = teams.data?.find((t) => t.key.toLowerCase() === team.toLowerCase());
  const [view, setView] = useState<View>('queue');
  const list = useTriageIssues(teamRow?.key, view);
  const counts = useTriageCounts();
  const mine = counts.data?.find((c) => c.teamId === teamRow?.id);
  const decide = useTriageDecision();
  const snooze = useTriageSnooze();
  const [index, setIndex] = useState(0);
  const [dialogue, setDialogue] = useState<Dialogue>(null);
  const [error, setError] = useState<string | null>(null);
  const [announce, setAnnounce] = useState('');
  const [refocus, setRefocus] = useState(false);
  // The caller's last decision, offered for undo until the next one (decisions-T121 #10).
  const [last, setLast] = useState<{ issue: string; action: Action } | null>(null);
  const listRef = useRef<HTMLUListElement>(null);
  const nav = useNavigate();
  usePageTitle('Triage');

  const items = list.data?.pages.flatMap((p) => p.items) ?? [];
  const active = Math.min(index, Math.max(0, items.length - 1));
  const current: Issue | undefined = items[active];
  useEffect(() => {
    setIndex(0);
  }, [view, teamRow?.key]);
  // After an action the row is gone once the list refetches: focus goes to the row now at that place.
  useEffect(() => {
    if (!refocus || list.isFetching) return;
    (listRef.current?.children[active] as HTMLElement | undefined)?.focus();
    setRefocus(false);
  }, [refocus, list.isFetching, active, items.length]);

  const open = (kind: Action | 'snooze', issue: Issue | undefined) => {
    if (!issue) return;
    setError(null);
    if (kind === 'snooze' && view === 'snoozed') {
      snooze.mutate(
        { issue: issue.identifier, remove: true },
        { onError: (e) => setError(failText(e, issue.identifier)) },
      );
      return;
    }
    setDialogue({ kind, issue } as Dialogue);
  };
  useHotkeys(
    {
      j: () => setIndex(Math.min(active + 1, items.length - 1)),
      ArrowDown: () => setIndex(Math.min(active + 1, items.length - 1)),
      k: () => setIndex(Math.max(active - 1, 0)),
      ArrowUp: () => setIndex(Math.max(active - 1, 0)),
      a: () => view === 'queue' && open('accept', current),
      d: () => view === 'queue' && open('decline', current),
      m: () => view === 'queue' && open('duplicate', current),
      s: () => open('snooze', current),
      Enter: () => current && nav(`/${org}/issue/${current.identifier}`),
    },
    !!teamRow,
  );

  let body;
  if (teams.isPending) body = <SkeletonRows />;
  else if (teams.isError)
    body = (
      <ErrorState error={teams.error} onRetry={() => void teams.refetch()} title="Could not load teams" />
    );
  else if (!teamRow) body = <EmptyState title="Team not found" />;
  else if (list.isPending) body = <SkeletonRows />;
  else if (list.isError)
    body = (
      <ErrorState error={list.error} onRetry={() => void list.refetch()} title="Could not load Triage" />
    );
  else if (items.length === 0)
    body = (
      <EmptyState title={view === 'queue' ? 'Triage is empty' : 'Nothing is snoozed'}>
        {view === 'queue' && (
          <p>
            Issues that enter the Triage state of this team show up here. Accept, decline or mark each one as
            a duplicate.
          </p>
        )}
      </EmptyState>
    );
  else
    body = (
      <>
        <ul
          ref={listRef}
          className={styles.list}
          aria-label={view === 'queue' ? 'Triage queue' : 'Snoozed Triage issues'}
        >
          {items.map((i, n) => (
            <li
              key={i.id}
              className={`${styles.row} ${n === active ? styles.active : ''}`}
              aria-current={n === active ? 'true' : undefined}
              tabIndex={-1}
              onClick={() => setIndex(n)}
            >
              <Link to={`/${org}/issue/${i.identifier}`} className={styles.title}>
                <PriorityIcon priority={i.priority} />
                <StatusIcon type={i.state.type} color={i.state.color} name={i.state.name} />
                <span className={styles.id}>{i.identifier}</span>
                <span className={styles.text}>{i.title}</span>
              </Link>
              <span className={styles.meta} title={fullDate(i.createdAt)}>
                {i.creator ? `${i.creator.name}, ` : ''}
                {relativeTime(i.createdAt)}
              </span>
              <span className={styles.actions}>
                {view === 'queue' ? (
                  <>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      aria-label={`Accept ${i.identifier}`}
                      onClick={() => open('accept', i)}
                    >
                      Accept
                    </button>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      aria-label={`Decline ${i.identifier}`}
                      onClick={() => open('decline', i)}
                    >
                      Decline
                    </button>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      aria-label={`Mark ${i.identifier} as a duplicate`}
                      onClick={() => open('duplicate', i)}
                    >
                      Duplicate
                    </button>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.ghost}`}
                      aria-label={`Snooze ${i.identifier}`}
                      onClick={() => open('snooze', i)}
                    >
                      Snooze
                    </button>
                  </>
                ) : (
                  <button
                    type="button"
                    className={`${ui.btn} ${ui.ghost}`}
                    aria-label={`Unsnooze ${i.identifier}`}
                    onClick={() => open('snooze', i)}
                  >
                    Unsnooze
                  </button>
                )}
              </span>
            </li>
          ))}
        </ul>
        {list.hasNextPage && (
          <div className={styles.more}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              disabled={list.isFetchingNextPage}
              onClick={() => void list.fetchNextPage()}
            >
              Load more
            </button>
          </div>
        )}
      </>
    );

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.h1}>{teamRow ? `${teamRow.key} Triage` : 'Triage'}</h1>
        <div className={styles.tabs} role="group" aria-label="Triage view">
          <button
            type="button"
            aria-pressed={view === 'queue'}
            className={styles.tab}
            onClick={() => setView('queue')}
          >
            Queue{mine ? ` (${mine.count})` : ''}
          </button>
          <button
            type="button"
            aria-pressed={view === 'snoozed'}
            className={styles.tab}
            onClick={() => setView('snoozed')}
          >
            Snoozed{mine && mine.snoozed > 0 ? ` (${mine.snoozed})` : ''}
          </button>
        </div>
        <span className={styles.keys} aria-hidden="true">
          j/k move · Enter open · a accept · d decline · m duplicate · s snooze
        </span>
      </div>
      <p className="sr-only" role="status" aria-live="polite">
        {announce}
      </p>
      {last && (
        <p className={styles.help}>
          {PAST[last.action]} {last.issue}.{' '}
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            disabled={decide.isPending}
            aria-label={`Undo triage of ${last.issue}`}
            onClick={() =>
              decide.mutate(
                { issue: last.issue, action: 'undo' },
                {
                  onSuccess: () => {
                    setAnnounce(`Undid the decision on ${last.issue}.`);
                    setLast(null);
                    setRefocus(true);
                  },
                  onError: (e) => {
                    setLast(null);
                    setError(failText(e, last.issue, true));
                  },
                },
              )
            }
          >
            Undo
          </button>
        </p>
      )}
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.scroll}>{body}</div>
      {dialogue && dialogue.kind === 'snooze' && (
        <SnoozeDialog
          issue={dialogue.issue}
          onClose={() => setDialogue(null)}
          pending={snooze.isPending}
          onPick={(pick) =>
            snooze.mutate(
              { issue: dialogue.issue.identifier, ...pick },
              {
                onSuccess: () => {
                  setDialogue(null);
                  setAnnounce(`Snoozed ${dialogue.issue.identifier}. ${Math.max(0, items.length - 1)} left.`);
                  setRefocus(true);
                },
                onError: (e) => {
                  setDialogue(null);
                  setError(failText(e, dialogue.issue.identifier));
                },
              },
            )
          }
        />
      )}
      {dialogue && dialogue.kind !== 'snooze' && (
        <DecisionDialog
          action={dialogue.kind}
          issue={dialogue.issue}
          pending={decide.isPending}
          onClose={() => setDialogue(null)}
          onSubmit={(input) =>
            decide.mutate(input, {
              onSuccess: () => {
                setDialogue(null);
                // A decision that copied things cannot be undone (the server refuses it).
                setLast(
                  input.carryOver?.length ? null : { issue: input.issue, action: input.action as Action },
                );
                setAnnounce(
                  `${PAST[input.action as Action]} ${input.issue}. ${Math.max(0, items.length - 1)} left.`,
                );
                setRefocus(true);
              },
              onError: (e) => {
                setDialogue(null);
                setError(failText(e, input.issue));
              },
            })
          }
        />
      )}
    </div>
  );
}

const PAST: Record<Action, string> = {
  accept: 'Accepted',
  decline: 'Declined',
  duplicate: 'Marked as duplicate',
};
const VERB: Record<Action, string> = { accept: 'Accept', decline: 'Decline', duplicate: 'Mark as duplicate' };
const HELP: Record<Action, string> = {
  accept: "The issue moves to the team's default state.",
  decline:
    "The issue moves to the team's Canceled state (else its first canceled state that is not Duplicate).",
  duplicate:
    'The issue is linked to the original and moves to the Duplicate state. Its comments and files stay on it; tick below to copy them to the original too.',
};

function DecisionDialog({
  action,
  issue,
  pending,
  onClose,
  onSubmit,
}: {
  action: Action;
  issue: Issue;
  pending: boolean;
  onClose: () => void;
  onSubmit: (input: TriageDecisionInput) => void;
}) {
  const [comment, setComment] = useState('');
  const [original, setOriginal] = useState<Issue | null>(null);
  const [carry, setCarry] = useState<Carry[]>([]);
  const ready = action !== 'duplicate' || original !== null;
  const submit = () => {
    if (!ready || pending) return;
    onSubmit({
      issue: issue.identifier,
      action,
      comment: comment.trim(),
      duplicateOf: original?.identifier,
      carryOver: action === 'duplicate' ? carry : undefined,
    });
  };
  return (
    <Dialog
      title={`${VERB[action]} ${issue.identifier}`}
      width={520}
      onClose={onClose}
      onKey={(e) => {
        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) {
          e.preventDefault();
          submit();
        }
      }}
      footer={
        <>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Cancel
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.primary}`}
            disabled={!ready || pending}
            onClick={submit}
          >
            {VERB[action]}
          </button>
        </>
      }
    >
      <p className={styles.help}>
        {issue.title}. {HELP[action]}
      </p>
      {action === 'duplicate' && (
        <div className={styles.field}>
          <span className={styles.label}>Original issue</span>
          <IssueSearchPicker
            ariaLabel="Original issue"
            triggerLabel="Original issue"
            exclude={[issue.identifier]}
            display={original ? `${original.identifier} ${original.title}` : 'Choose the original issue'}
            selected={original?.identifier}
            onSelect={setOriginal}
          />
        </div>
      )}
      {action === 'duplicate' && (
        <fieldset className={styles.field}>
          <legend className={styles.label}>Also copy to the original (optional)</legend>
          <p className={styles.help}>
            Copying shows this issue&apos;s comments, files and links to everyone who can see the original.
          </p>
          {CARRY.map((c) => (
            <label key={c.key}>
              <input
                type="checkbox"
                checked={carry.includes(c.key)}
                onChange={(e) =>
                  setCarry(e.target.checked ? [...carry, c.key] : carry.filter((k) => k !== c.key))
                }
              />{' '}
              {c.label}
            </label>
          ))}
        </fieldset>
      )}
      <label className={styles.field}>
        <span className={styles.label}>Comment (optional)</span>
        <textarea
          className={ui.textarea}
          rows={3}
          value={comment}
          onChange={(e) => setComment(e.target.value)}
          data-autofocus={action !== 'duplicate' ? '' : undefined}
          placeholder={action === 'decline' ? 'Why is it declined?' : 'Add a comment'}
        />
      </label>
    </Dialog>
  );
}

function SnoozeDialog({
  issue,
  pending,
  onClose,
  onPick,
}: {
  issue: Issue;
  pending: boolean;
  onClose: () => void;
  onPick: (p: { until?: string; untilActivity?: boolean }) => void;
}) {
  return (
    <Dialog title={`Snooze ${issue.identifier}`} width={420} onClose={onClose}>
      <p className={styles.help}>
        Hide {issue.identifier} from your Triage queue for now. Only you are affected. It comes back at that
        time, or sooner when someone else comments or changes it.
      </p>
      <div className={styles.snoozeChoices}>
        <button
          type="button"
          className={`${ui.btn}`}
          disabled={pending}
          data-autofocus
          onClick={() => onPick({ until: tomorrowMorning().toISOString(), untilActivity: true })}
        >
          Until tomorrow morning
        </button>
        <button
          type="button"
          className={`${ui.btn}`}
          disabled={pending}
          onClick={() => onPick({ until: nextWeek().toISOString(), untilActivity: true })}
        >
          Until next week
        </button>
        <button
          type="button"
          className={`${ui.btn}`}
          disabled={pending}
          onClick={() => onPick({ untilActivity: true })}
        >
          Until new activity
        </button>
      </div>
    </Dialog>
  );
}
