import { useState, type FormEvent } from 'react';
import { ApiError } from '../../api/errors';
import { useSetTeamCycleOptions, type CycleOptionsPatch } from '../../api/queries';
import type { Team } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import orgStyles from './organisation.module.css';
import { touchClass } from './OrganisationPage';
import { SettingsToggle } from './SettingsParts';

const COOLDOWN_RULE = 'Enter a whole number from 0 to 28.';
const UPCOMING_RULE = 'Enter a whole number from 1 to 6.';

/** A fixed sentence for a failed save. No server text reaches the screen. */
export function cycleOptionsErrorText(err: unknown): string {
  if (!(err instanceof ApiError)) return 'Something went wrong. Try again.';
  switch (err.status) {
    case 0:
      return 'Could not reach the server. Check your connection and try again.';
    case 400:
      return 'The server did not accept these values. Check the numbers and try again.';
    case 403:
      return 'You need admin access to change the cycle options.';
    case 404:
      return 'The server cannot find this team. Reload the page and try again.';
    case 429:
      return 'Too many requests. Wait a moment and try again.';
    default:
      return 'Could not save the cycle options. Try again.';
  }
}

function whole(text: string, min: number, max: number): number | null {
  if (!/^\d{1,3}$/.test(text.trim())) return null;
  const n = Number(text);
  return n >= min && n <= max ? n : null;
}

/** The schedule options of one team's cycles (LAUN-268, decisions-T70). Admins only; the server judges. */
export function CycleOptionsDialog({ team, onClose }: { team: Team; onClose: () => void }) {
  const save = useSetTeamCycleOptions();
  const [cooldown, setCooldown] = useState(String(team.cycleCooldownDays));
  const [upcoming, setUpcoming] = useState(String(team.cycleUpcomingCount));
  const [autoAdd, setAutoAdd] = useState(team.cycleAutoAdd);
  const [rollover, setRollover] = useState(team.cycleRollover);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (save.isPending) return;
    const cd = whole(cooldown, 0, 28);
    const up = whole(upcoming, 1, 6);
    if (cd === null) {
      setError(COOLDOWN_RULE);
      document.getElementById('cycle-cooldown')?.focus();
      return;
    }
    if (up === null) {
      setError(UPCOMING_RULE);
      document.getElementById('cycle-upcoming')?.focus();
      return;
    }
    const body: CycleOptionsPatch = {
      ...(cd !== team.cycleCooldownDays ? { cycleCooldownDays: cd } : {}),
      ...(up !== team.cycleUpcomingCount ? { cycleUpcomingCount: up } : {}),
      ...(autoAdd !== team.cycleAutoAdd ? { cycleAutoAdd: autoAdd } : {}),
      ...(rollover !== team.cycleRollover ? { cycleRollover: rollover } : {}),
    };
    if (Object.keys(body).length === 0) return onClose();
    try {
      await save.mutateAsync({ team: team.key, ...body });
      onClose();
    } catch (err) {
      setError(cycleOptionsErrorText(err));
    }
  }

  return (
    <Dialog className={touchClass} title={`Cycle options for ${team.key}`} width={480} onClose={onClose}>
      <form onSubmit={(e) => void submit(e)} noValidate aria-label={`Cycle options for ${team.key}`}>
        <div className={ui.field}>
          <label htmlFor="cycle-cooldown">Cooldown (days)</label>
          <input
            id="cycle-cooldown"
            className={ui.input}
            inputMode="numeric"
            value={cooldown}
            onChange={(e) => setCooldown(e.target.value)}
            aria-describedby="cycle-cooldown-hint"
            autoComplete="off"
            data-autofocus
          />
          <span id="cycle-cooldown-hint" className={orgStyles.hint}>
            Days with no cycle between the end of one cycle and the start of the next. 0 means none. It
            applies to cycles made after the change. With a cooldown the start day moves from cycle to cycle:
            the next cycle starts that many days after the last one ends, and weekends are not skipped.
          </span>
        </div>
        <div className={ui.field}>
          <label htmlFor="cycle-upcoming">Upcoming cycles</label>
          <input
            id="cycle-upcoming"
            className={ui.input}
            inputMode="numeric"
            value={upcoming}
            onChange={(e) => setUpcoming(e.target.value)}
            aria-describedby="cycle-upcoming-hint"
            autoComplete="off"
          />
          <span id="cycle-upcoming-hint" className={orgStyles.hint}>
            How many cycles that have not started the job keeps ready. Lowering it deletes nothing.
          </span>
        </div>
        <div className={ui.field}>
          <span className={styles.switchCell}>
            <SettingsToggle
              checked={autoAdd}
              label="Add started and completed issues to the current cycle"
              onChange={setAutoAdd}
            />
            <span aria-hidden="true">Add started and completed issues to the current cycle</span>
          </span>
          <span className={orgStyles.hint}>
            An issue with no cycle joins the current cycle when it moves to a started or completed status from
            another kind of status.
          </span>
        </div>
        <div className={ui.field}>
          <span className={styles.switchCell}>
            <SettingsToggle checked={rollover} label="Roll open issues over" onChange={setRollover} />
            <span aria-hidden="true">Roll open issues over</span>
          </span>
          <span className={orgStyles.hint}>Open issues move to the next cycle when a cycle ends.</span>
        </div>
        {error && (
          <span role="alert" className={orgStyles.fieldError}>
            {error}
          </span>
        )}
        <div className={styles.actions}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
            Cancel
          </button>
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={save.isPending}>
            Save
          </button>
        </div>
      </form>
    </Dialog>
  );
}
