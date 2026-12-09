import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { useSetCycleMeasure, useSetCyclePlanning, useSetTeamCycles } from '../../api/queries';
import type { Team } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import dialogStyles from './cyclesDialog.module.css';
import { SettingsToggle } from './SettingsParts';
import { CycleOptionsDialog } from './TeamCycleOptions';

const ESTIMATES = [1, 2, 3, 5, 8];
const LATE_HOURS = [6, 12, 24, 48, 72];
const WEEKDAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];

/** The words for a failed switch. The server is the judge; the text says what to do next. */
export function cyclesErrorText(err: unknown, enabling: boolean): string {
  const what = enabling ? 'turn on' : 'turn off';
  if (err instanceof ApiError) {
    // LAUN-10: the server refuses to turn cycles on while an import session is open and not finished.
    if (err.code === 'import_in_progress')
      return 'An import is running. Finish it or close it in Settings, Import from Linear, then turn cycles on.';
    if (err.status === 403) return `You need admin access to ${what} cycles.`;
    if (err.status === 0)
      return `Could not reach the server. The cycles switch is back as it was. Try again.`;
    if (err.status === 429) return 'Too many requests. Wait a moment and try again.';
  }
  return `Could not ${what} cycles. The switch is back as it was. Try again.`;
}

/**
 * The Cycles switch of one team (LAUN-3). An admin gets a switch; a member gets the state as text.
 * Turning on asks first (decisions-T3 #35). Turning off does not ask: nothing is deleted.
 */
export function TeamCyclesControl({
  team,
  canEdit,
  options = false,
  onError,
}: {
  team: Team;
  canEdit: boolean;
  /** Show the Options button (LAUN-268): the teams page does, the import step does not. */
  options?: boolean;
  onError: (message: string | null) => void;
}) {
  const set = useSetTeamCycles();
  const measure = useSetCycleMeasure();
  const planning = useSetCyclePlanning();
  const [confirming, setConfirming] = useState(false);
  const [editing, setEditing] = useState(false);
  const on = team.cyclesEnabled;

  function apply(enabled: boolean) {
    onError(null);
    set.mutate(
      { team: team.key, enabled },
      { onError: (e) => onError(`${team.key}: ${cyclesErrorText(e, enabled)}`) },
    );
  }

  function save(body: Omit<Parameters<typeof planning.mutate>[0], 'team'>) {
    // Not disabled while saving (a disabled control drops keyboard focus): a change made now is ignored.
    if (planning.isPending) return;
    onError(null);
    planning.mutate(
      { team: team.key, ...body },
      { onError: () => onError(`${team.key}: Could not save the cycle planning setting. Try again.`) },
    );
  }

  if (!canEdit) return <span>{on ? 'On' : 'Off'}</span>;
  return (
    <>
      <span className={styles.switchCell}>
        <SettingsToggle
          checked={on}
          label={`Cycles for ${team.key}`}
          disabled={set.isPending}
          onChange={(next) => (next ? setConfirming(true) : apply(false))}
        />
        <span aria-hidden="true">{on ? 'On' : 'Off'}</span>
        {on && (
          <label className={ui.hint}>
            Graph unit{' '}
            <select
              className={ui.select}
              aria-label={`Cycle graph unit for ${team.key}`}
              value={team.cycleMeasure}
              disabled={measure.isPending}
              onChange={(e) =>
                measure.mutate(
                  { team: team.key, cycleMeasure: e.target.value as Team['cycleMeasure'] },
                  { onError: () => onError(`${team.key}: Could not save the graph unit. Try again.`) },
                )
              }
            >
              <option value="issues">By issues</option>
              <option value="points">By points</option>
            </select>
          </label>
        )}
        {on && canEdit && (
          <span className={ui.hint}>Points fall back to issues while a cycle has no estimates.</span>
        )}
        {on && (
          <fieldset className={styles.planning} aria-busy={planning.isPending}>
            <legend className={ui.hint}>Cycle planning for {team.key}</legend>
            <label className={ui.hint}>
              Estimate for unestimated issues{' '}
              <select
                className={ui.select}
                aria-label={`Default estimate for ${team.key}`}
                value={team.defaultEstimate === null ? '' : String(team.defaultEstimate)}
                onChange={(e) =>
                  save({ defaultEstimate: e.target.value === '' ? null : Number(e.target.value) })
                }
              >
                <option value="">None (0 points)</option>
                {[
                  ...new Set([
                    ...ESTIMATES,
                    ...(team.defaultEstimate === null ? [] : [team.defaultEstimate]),
                  ]),
                ]
                  .sort((a, b) => a - b)
                  .map((n) => (
                    <option key={n} value={n}>
                      {n} {n === 1 ? 'point' : 'points'}
                    </option>
                  ))}
              </select>
            </label>
            <label className={ui.hint}>
              Count late completions{' '}
              <select
                className={ui.select}
                aria-label={`Late completions for ${team.key}`}
                value={String(team.cycleLateHours)}
                onChange={(e) => save({ cycleLateHours: Number(e.target.value) })}
              >
                <option value="0">Off</option>
                {[...new Set([...LATE_HOURS, team.cycleLateHours].filter((h) => h > 0))]
                  .sort((a, b) => a - b)
                  .map((h) => (
                    <option key={h} value={h}>
                      Within {h} hours of the end
                    </option>
                  ))}
              </select>
            </label>
            <span className={ui.hint} role="group" aria-label={`Weekend days for ${team.key}`}>
              Weekend:{' '}
              {WEEKDAYS.map((name, day) => (
                <label key={name} className={styles.dayPick}>
                  <input
                    type="checkbox"
                    aria-label={`${name} is a weekend day for ${team.key}`}
                    checked={team.cycleWeekendDays.includes(day)}
                    // The server keeps one working day: the last box stays unticked.
                    disabled={!team.cycleWeekendDays.includes(day) && team.cycleWeekendDays.length >= 6}
                    onChange={(e) => {
                      const next = e.target.checked
                        ? [...team.cycleWeekendDays, day]
                        : team.cycleWeekendDays.filter((d) => d !== day);
                      save({ cycleWeekendDays: next.sort((a, b) => a - b) });
                    }}
                  />{' '}
                  {name.slice(0, 3)}
                </label>
              ))}
            </span>
          </fieldset>
        )}
        {options && (
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            aria-label={`Cycle options for ${team.key}`}
            onClick={() => setEditing(true)}
          >
            Options
          </button>
        )}
      </span>
      {editing && <CycleOptionsDialog team={team} onClose={() => setEditing(false)} />}
      {confirming && (
        <Dialog title={`Turn on cycles for ${team.key}?`} width={460} onClose={() => setConfirming(false)}>
          <div className={dialogStyles.dialogBody}>
            <p>Import your cycles from Linear first.</p>
            <p>
              If you turn cycles on before the import, the cycle job makes a cycle 1. It then clashes with the
              cycle numbers from Linear.
            </p>
            <p className={ui.hint}>
              The job makes the current cycle and the next cycle at once. It then runs every hour.
            </p>
            <div className={styles.actions}>
              <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setConfirming(false)}>
                Cancel
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.primary}`}
                data-autofocus
                onClick={() => {
                  setConfirming(false);
                  apply(true);
                }}
              >
                Turn on
              </button>
            </div>
          </div>
        </Dialog>
      )}
    </>
  );
}
