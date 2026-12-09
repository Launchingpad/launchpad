import { useId, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { ApiError } from '../../api/errors';
import { useBulkMoveIssues, useMoveIssue, useTeams } from '../../api/queries';
import type { Issue, MoveIssueResult } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import { useToast } from '../../ui/Toast';
import ui from '../../styles/ui.module.css';
import detail from './detail.module.css';

export function moveErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 0) return 'Could not reach the server. Check your connection and try again.';
    if (err.status === 403) return 'Write access is needed to move an issue.';
    if (err.status === 404) return 'This issue is gone or you can no longer see it. Reload the page.';
    if (err.status === 409) return 'The issue changed, or it is archived. Reload it and try again.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
    if (err.status === 400) return 'That team is not available. Pick another team.';
  }
  return 'Could not move the issue. Try again.';
}

/**
 * What the move left behind, as one short sentence (empty when nothing was dropped). Several results (a bulk
 * move) are summed: "Not carried over: 7 labels, 3 cycles, 2 subscribers." (LAUN-256, decisions-T93 #38).
 */
export function droppedText(results: MoveIssueResult | MoveIssueResult[]): string {
  const list = Array.isArray(results) ? results : [results];
  let labels = 0;
  let cycles = 0;
  let subscribers = 0;
  for (const r of list) {
    labels += r.dropped.labels.length;
    if (r.dropped.cycle) cycles += 1;
    subscribers += r.dropped.subscribers;
  }
  const parts: string[] = [];
  if (labels) parts.push(`${labels} ${labels === 1 ? 'label' : 'labels'}`);
  if (cycles) parts.push(cycles === 1 ? 'the cycle' : `${cycles} cycles`);
  if (subscribers) parts.push(`${subscribers} ${subscribers === 1 ? 'subscriber' : 'subscribers'}`);
  return parts.length ? `Not carried over: ${parts.join(', ')}.` : '';
}

/**
 * Move one issue, or the selected ones, to another team (LAUN-256, decisions-T93 #33). The list holds the teams
 * the person sees; a team every issue is in already is left out. A toast reports the new identifier and what was
 * not carried over, with Undo: one more move back, with the state, labels and cycle the issue had (`previous`).
 */
export function MoveIssueDialog({
  issues,
  onClose,
  onDone,
}: {
  issues: Issue[];
  onClose: () => void;
  /** After a successful move (the selection is spent). */
  onDone?: () => void;
}) {
  const org = useOrgSlug();
  const navigate = useNavigate();
  const toast = useToast();
  const teams = useTeams();
  const move = useMoveIssue();
  const bulk = useBulkMoveIssues();
  const [team, setTeam] = useState('');
  const [error, setError] = useState<string | null>(null);
  const sent = useRef(false);
  const selectId = useId();
  const single = issues.length === 1 ? issues[0]! : null;
  const options = (teams.data ?? []).filter((t) => !issues.every((i) => i.team.key === t.key));
  const pending = move.isPending || bulk.isPending;

  const undo = async (done: { issue: string; prev: MoveIssueResult['previous'] }[]) => {
    let failed = 0;
    for (const { issue, prev } of done) {
      try {
        await move.mutateAsync({
          issue,
          body: {
            team: prev.teamId,
            state: prev.stateId,
            labels: prev.labelIds,
            cycleId: prev.cycleId ?? undefined,
          },
        });
      } catch {
        failed += 1;
      }
    }
    if (failed) toast.show(`Could not move ${failed} back.`, { kind: 'error' });
    else toast.show('Moved back.');
  };

  const report = (results: MoveIssueResult[], failed: number) => {
    const moved = results.filter((r) => r.moved);
    if (moved.length === 0) {
      toast.show(failed ? 'Nothing was moved.' : 'Already in that team.', {
        kind: failed ? 'error' : 'info',
      });
      return;
    }
    const first = moved[0]!;
    const head =
      moved.length === 1 ? `Moved to ${first.issue.identifier}.` : `Moved ${moved.length} issues to ${team}.`;
    const text = [head, droppedText(moved), failed ? `${failed} could not be moved.` : '']
      .filter(Boolean)
      .join(' ');
    const done = moved.map((r) => ({ issue: r.issue.identifier, prev: r.previous }));
    toast.show(text, {
      kind: failed ? 'error' : 'info',
      ms: 10_000,
      action: (
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => void undo(done)}>
          Undo
        </button>
      ),
    });
  };

  const submit = () => {
    if (!team || sent.current) return;
    sent.current = true;
    setError(null);
    const fail = (e: unknown) => {
      sent.current = false;
      setError(moveErrorText(e));
    };
    if (single) {
      move.mutate(
        { issue: single.identifier, body: { team } },
        {
          onSuccess: (r) => {
            report([r], 0);
            onDone?.();
            onClose();
            // The page's address held the old identifier: show the new one (the old one still opens it).
            if (r.moved) navigate(`/${org}/issue/${r.issue.identifier}`, { replace: true });
          },
          onError: fail,
        },
      );
      return;
    }
    bulk.mutate(
      { issues: issues.map((i) => i.identifier), team },
      {
        onSuccess: (r) => {
          const ok = r.items.flatMap((i) => (i.result ? [i.result] : []));
          const failed = r.items.filter((i) => i.status === 'failed').length;
          report(ok, failed);
          onDone?.();
          onClose();
        },
        onError: fail,
      },
    );
  };

  return (
    <Dialog
      title={
        single ? `Move ${single.identifier} to another team` : `Move ${issues.length} issues to another team`
      }
      width={480}
      onClose={onClose}
    >
      <p>
        The issue gets a new identifier in the team you pick. The old identifier still opens it. The state is
        matched by name and type; labels of the old team are matched by name; the cycle is left behind.
      </p>
      <div className={ui.field}>
        <label htmlFor={selectId}>Team</label>
        <select
          id={selectId}
          className={ui.select}
          value={team}
          data-autofocus
          onChange={(e) => setTeam(e.target.value)}
        >
          <option value="">Choose a team…</option>
          {options.map((t) => (
            <option key={t.id} value={t.key}>
              {t.name} ({t.key})
            </option>
          ))}
        </select>
      </div>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={detail.dialogFooter}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.primary}`}
          disabled={!team || pending}
          onClick={submit}
        >
          {pending ? 'Moving…' : 'Move'}
        </button>
      </div>
    </Dialog>
  );
}
