import { useState, type FormEvent } from 'react';
import { ApiError } from '../../api/errors';
import { useRenameTeam, useTeamStates } from '../../api/queries';
import type { Team } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import { touchClass } from './OrganisationPage';
import orgStyles from './organisation.module.css';

const NAME_RULE = 'Enter 1 to 200 characters.';
const CHILDREN_WARNING =
  'Moving a parent to Done also marks ALL its open sub-issues Done. Use Canceled to drop work you did not do.';

/** A fixed sentence for a failed rename. No server text reaches the screen. */
export function renameErrorText(err: unknown): string {
  if (!(err instanceof ApiError)) return 'Something went wrong. Try again.';
  switch (err.status) {
    case 0:
      return 'Could not reach the server. Check your connection and try again.';
    case 400:
      return NAME_RULE;
    case 403:
      return 'You need admin access to rename a team.';
    case 404:
      return 'The server cannot find this team. Reload the page and try again.';
    case 429:
      return 'Too many requests. Wait a moment and try again.';
    default:
      return 'Could not rename the team. Try again.';
  }
}

/** Rename one team (LAUN-99). The key is fixed. The sidebar and the page titles read the same teams query. */
export function RenameTeamDialog({ team, onClose }: { team: Team; onClose: () => void }) {
  const rename = useRenameTeam();
  const [name, setName] = useState(team.name);
  const [error, setError] = useState<string | null>(null);
  const states = useTeamStates(team.key);
  const [stateId, setStateId] = useState<string | null>(null);
  const activeStates = states.data ?? [];
  const chosenState = stateId ?? team.defaultStateId ?? '';
  // LAUN-259: sub-issue automation, two switches (decisions-T74).
  const [closeParent, setCloseParent] = useState(team.autoCloseParent);
  const [closeChildren, setCloseChildren] = useState(team.autoCloseChildren);
  const [confirming, setConfirming] = useState(false);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (rename.isPending) return;
    const n = name.trim();
    if (n.length < 1 || [...n].length > 200) {
      setError(NAME_RULE);
      document.getElementById('team-rename-name')?.focus();
      return;
    }
    const stateChanged = stateId !== null && stateId !== team.defaultStateId;
    const parentChanged = closeParent !== team.autoCloseParent;
    const childrenChanged = closeChildren !== team.autoCloseChildren;
    if (n === team.name && !stateChanged && !parentChanged && !childrenChanged) return onClose();
    // Turning the sub-issue close ON needs a second step (decisions-T74 #11).
    if (childrenChanged && closeChildren && !confirming) {
      setConfirming(true);
      return;
    }
    try {
      await rename.mutateAsync({
        team: team.key,
        ...(n !== team.name ? { name: n } : {}),
        ...(stateChanged ? { defaultStateId: stateId } : {}),
        ...(parentChanged ? { autoCloseParent: closeParent } : {}),
        ...(childrenChanged ? { autoCloseChildren: closeChildren } : {}),
      });
      onClose();
    } catch (err) {
      setError(renameErrorText(err));
    }
  }

  return (
    <Dialog className={touchClass} title={`Rename team ${team.key}`} width={460} onClose={onClose}>
      <form onSubmit={(e) => void submit(e)} noValidate aria-label={`Rename team ${team.key}`}>
        <div className={ui.field}>
          <label htmlFor="team-rename-name">Team name</label>
          <input
            id="team-rename-name"
            className={ui.input}
            value={name}
            onChange={(e) => setName(e.target.value)}
            aria-invalid={!!error}
            aria-describedby={error ? 'team-rename-error team-rename-hint' : 'team-rename-hint'}
            autoComplete="off"
            data-autofocus
          />
          <span id="team-rename-hint" className={orgStyles.hint}>
            The key {team.key} is fixed. It stays in every issue id.
          </span>
          {error && (
            <span id="team-rename-error" role="alert" className={orgStyles.fieldError}>
              {error}
            </span>
          )}
        </div>
        <div className={ui.field}>
          <label htmlFor="team-default-status">Default status</label>
          <select
            id="team-default-status"
            className={ui.input}
            value={chosenState}
            disabled={states.isLoading}
            onChange={(e) => setStateId(e.target.value)}
          >
            {!activeStates.some((s) => s.id === chosenState) && <option value="">Not set</option>}
            {activeStates.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
          <span className={orgStyles.hint}>New issues start here when no status is chosen.</span>
        </div>
        <fieldset className={ui.field}>
          <legend>Sub-issues</legend>
          <label>
            <input type="checkbox" checked={closeParent} onChange={(e) => setCloseParent(e.target.checked)} />{' '}
            Close the parent when all sub-issues are done
          </label>
          <span className={orgStyles.hint}>
            The parent moves to Done when every sub-issue of this team is Done or Canceled and at least one is
            Done. Sub-issues of other teams and archived ones are not counted.
          </span>
          <label>
            <input
              type="checkbox"
              checked={closeChildren}
              onChange={(e) => setCloseChildren(e.target.checked)}
            />{' '}
            Close open sub-issues when the parent is done or canceled
          </label>
          <span className={orgStyles.hint}>
            {CHILDREN_WARNING} Only issues of this team move. A move is made by the system and shows in the
            history.
          </span>
        </fieldset>
        {confirming && (
          <p role="alert" className={orgStyles.fieldError}>
            {CHILDREN_WARNING} Press Confirm to turn this on.
          </p>
        )}
        <div className={styles.actions}>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={confirming ? () => setConfirming(false) : onClose}
          >
            {confirming ? 'Back' : 'Cancel'}
          </button>
          <button
            type="submit"
            className={`${ui.btn} ${ui.primary}`}
            aria-disabled={rename.isPending || undefined}
          >
            {rename.isPending ? 'Saving' : confirming ? 'Confirm' : 'Save'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
