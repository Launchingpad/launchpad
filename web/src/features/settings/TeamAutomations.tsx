import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { useAutomationEstimate, useSetTeamAutomation } from '../../api/queries';
import type { Team } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import dialogStyles from './automations.module.css';

/** The fixed sets of the server (LAUN-257, decisions-T80 #2). */
export const CLOSE_DAYS = [30, 60, 90, 180] as const;
export const ARCHIVE_MONTHS = [1, 3, 6, 12] as const;
const DEFAULT_CLOSE: (typeof CLOSE_DAYS)[number] = 90;
const DEFAULT_ARCHIVE: (typeof ARCHIVE_MONTHS)[number] = 6;

/** What the Automations column shows for one team. */
export function automationSummary(team: Pick<Team, 'autoCloseDays' | 'autoArchiveMonths'>): string {
  const parts: string[] = [];
  if (team.autoCloseDays) parts.push(`Cancel after ${team.autoCloseDays} days`);
  if (team.autoArchiveMonths)
    parts.push(
      `Archive after ${team.autoArchiveMonths} ${team.autoArchiveMonths === 1 ? 'month' : 'months'}`,
    );
  return parts.length ? parts.join(', ') : 'Off';
}

export function automationErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 403) return 'You need admin access to change the automations.';
    if (err.status === 0) return 'Could not reach the server. Nothing changed. Try again.';
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
    if (err.status === 400) return 'The server refused that value. Pick one from the list.';
  }
  return 'Could not save the automations. Nothing changed. Try again.';
}

/**
 * The two automations of one team (LAUN-257). Both are off until an admin turns them on. Turning the
 * close automation on, or choosing fewer days, asks first: the job cancels every old Backlog and Todo
 * issue at its next run (within the hour).
 */
export function TeamAutomationsDialog({ team, onClose }: { team: Team; onClose: () => void }) {
  const save = useSetTeamAutomation();
  const [closeOn, setCloseOn] = useState(team.autoCloseDays != null);
  const [closeDays, setCloseDays] = useState<(typeof CLOSE_DAYS)[number]>(
    team.autoCloseDays ?? DEFAULT_CLOSE,
  );
  const [archiveOn, setArchiveOn] = useState(team.autoArchiveMonths != null);
  const [archiveMonths, setArchiveMonths] = useState<(typeof ARCHIVE_MONTHS)[number]>(
    team.autoArchiveMonths ?? DEFAULT_ARCHIVE,
  );
  const [confirming, setConfirming] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const nextClose = closeOn ? closeDays : null;
  const nextArchive = archiveOn ? archiveMonths : null;
  const changed = nextClose !== team.autoCloseDays || nextArchive !== team.autoArchiveMonths;
  // The warning step: the close setting becomes stricter than it was (off to on, or fewer days).
  const stricter = nextClose !== null && (team.autoCloseDays === null || nextClose < team.autoCloseDays);
  // The archive setting becomes stricter too (off to on, or fewer months): more issues leave the lists.
  const archStricter =
    nextArchive !== null && (team.autoArchiveMonths === null || nextArchive < team.autoArchiveMonths);
  const warn = stricter || archStricter;
  // Fixed when the warning opens: a cutoff that moved on every render would never settle.
  const [{ closeCutoff, archCutoff }, setCutoffs] = useState<{
    closeCutoff: string | null;
    archCutoff: string | null;
  }>({
    closeCutoff: null,
    archCutoff: null,
  });
  function openWarning() {
    const now = new Date();
    const back = new Date(now);
    back.setMonth(back.getMonth() - archiveMonths);
    setCutoffs({
      closeCutoff: stricter ? new Date(now.getTime() - closeDays * 86_400_000).toISOString() : null,
      archCutoff: archStricter ? back.toISOString() : null,
    });
    setConfirming(true);
  }
  const closeEst = useAutomationEstimate(team.key, 'backlog,unstarted', closeCutoff, confirming && stricter);
  const archEst = useAutomationEstimate(
    team.key,
    'completed,canceled',
    archCutoff,
    confirming && archStricter,
  );
  const estText = (e: { data?: { count: number; more: boolean }; isPending: boolean; isError: boolean }) =>
    e.isPending
      ? 'counting'
      : e.isError || !e.data
        ? 'the count is not available'
        : `${e.data.more ? '250 or more' : `up to ${e.data.count}`} issues match`;

  function apply() {
    setError(null);
    save.mutate(
      { team: team.key, autoCloseDays: nextClose, autoArchiveMonths: nextArchive },
      { onSuccess: onClose, onError: (e) => setError(automationErrorText(e)) },
    );
  }

  function submit() {
    if (warn && !confirming) openWarning();
    else apply();
  }

  return (
    <Dialog title={`Automations for ${team.key}`} width={520} onClose={onClose}>
      <form
        className={dialogStyles.form}
        onSubmit={(e) => {
          e.preventDefault();
          submit();
        }}
      >
        <fieldset disabled={save.isPending || confirming} className={dialogStyles.fields}>
          <p>
            <label>
              <input type="checkbox" checked={closeOn} onChange={(e) => setCloseOn(e.target.checked)} />{' '}
              Cancel stale issues
            </label>
          </p>
          <p className={ui.hint}>
            An issue in a Backlog or Todo state with no change and no comment for this long is canceled: it
            moves to the first Canceled state of the team. An issue with an open sub-issue or an open merge
            request stays. Triage and started issues stay.
          </p>
          <label>
            Cancel after{' '}
            <select
              className={ui.select}
              value={closeDays}
              disabled={!closeOn}
              aria-label="Cancel after days"
              onChange={(e) => setCloseDays(Number(e.target.value) as (typeof CLOSE_DAYS)[number])}
            >
              {CLOSE_DAYS.map((d) => (
                <option key={d} value={d}>
                  {d} days
                </option>
              ))}
            </select>
          </label>
          <p>
            <label>
              <input type="checkbox" checked={archiveOn} onChange={(e) => setArchiveOn(e.target.checked)} />{' '}
              Archive closed issues
            </label>
          </p>
          <p className={ui.hint}>
            A completed or canceled issue goes to the team archive this long after it closed. An issue with an
            open sub-issue stays. Archived issues leave the lists; the archive page shows them and can restore
            them.
          </p>
          <label>
            Archive after{' '}
            <select
              className={ui.select}
              value={archiveMonths}
              disabled={!archiveOn}
              aria-label="Archive after months"
              onChange={(e) => setArchiveMonths(Number(e.target.value) as (typeof ARCHIVE_MONTHS)[number])}
            >
              {ARCHIVE_MONTHS.map((m) => (
                <option key={m} value={m}>
                  {m} {m === 1 ? 'month' : 'months'}
                </option>
              ))}
            </select>
          </label>
        </fieldset>
        {confirming && (
          <div role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {stricter && (
              <p>
                Cancel after {closeDays} days: the job cancels Backlog and Todo issues of {team.key} with no
                activity for {closeDays} days, up to 200 issues per hour until none are left. Each one is a
                SYSTEM move to Canceled in the issue history. Nobody is notified. To undo one, reopen it by
                hand. {estText(closeEst)} (an over-estimate: a comment or an activity row also keeps an issue
                open).
              </p>
            )}
            {archStricter && (
              <p>
                Archive after {archiveMonths} {archiveMonths === 1 ? 'month' : 'months'}: the job archives
                completed and canceled issues of {team.key} that closed that long ago, up to 200 per hour.
                They leave the lists and the project and cycle counts; the Archive page shows them and can
                restore them. {estText(archEst)} (an over-estimate).
              </p>
            )}
          </div>
        )}
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
        <div className={styles.actions}>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() => (confirming ? setConfirming(false) : onClose())}
          >
            {confirming ? 'Back' : 'Cancel'}
          </button>
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            disabled={!changed || save.isPending}
            data-autofocus
          >
            {confirming ? 'Confirm and save' : 'Save'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
