import { useState } from 'react';
import { ApiError } from '../../api/errors';
import { useMembers, useSetTriageSettings, useTriageSettings } from '../../api/queries';
import type { Team, TriageSettings } from '../../api/types';
import { Dialog } from '../../ui/Dialog';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';
import dialogStyles from './automations.module.css';

type Mode = TriageSettings['mode'];
type Rotation = TriageSettings['rotation'];

/** What the Triage column shows for one team (LAUN-283). */
export function triageSummary(team: Pick<Team, 'triageEnabled' | 'triageRequirePriority'>): string {
  if (!team.triageEnabled) return 'Off';
  return team.triageRequirePriority ? 'On, priority required' : 'On';
}

export function triageErrorText(err: unknown): string {
  if (err instanceof ApiError) {
    if (err.status === 403) return 'You need admin access to change Triage.';
    if (err.status === 0) return 'Could not reach the server. Nothing changed. Try again.';
    if (err.status === 400) return err.message || 'The server refused that value.';
  }
  return 'Could not save the Triage settings. Nothing changed. Try again.';
}

/**
 * The Triage settings of one team (LAUN-283, decisions-T106): the switch, the required priority, and who
 * is on duty for a new Triage issue (notify them, or assign it to them), with an optional rotation.
 */
export function TeamTriageDialog({ team, onClose }: { team: Team; onClose: () => void }) {
  const current = useTriageSettings(team.key);
  const members = useMembers();
  const save = useSetTriageSettings(team.key);
  return (
    <Dialog title={`Triage for ${team.key}`} width={560} onClose={onClose}>
      {current.data && members.data ? (
        <TriageForm
          settings={current.data}
          members={members.data.map((m) => ({ id: m.id, name: m.name || m.username, username: m.username }))}
          save={save}
          onClose={onClose}
        />
      ) : current.isError || members.isError ? (
        <div role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          <p>Could not load the Triage settings.</p>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            onClick={() => {
              void current.refetch();
              void members.refetch();
            }}
          >
            Retry
          </button>
        </div>
      ) : (
        <p role="status" className={ui.hint}>
          Loading
        </p>
      )}
    </Dialog>
  );
}

function TriageForm({
  settings,
  members,
  save,
  onClose,
}: {
  settings: TriageSettings;
  members: { id: string; name: string; username: string }[];
  save: ReturnType<typeof useSetTriageSettings>;
  onClose: () => void;
}) {
  const [enabled, setEnabled] = useState(settings.enabled);
  const [requirePriority, setRequirePriority] = useState(settings.requirePriority);
  const [mode, setMode] = useState<Mode>(settings.mode);
  const [rotation, setRotation] = useState<Rotation>(settings.rotation);
  const [duty, setDuty] = useState<string[]>(settings.duty.map((d) => d.userId));
  const [adding, setAdding] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [announce, setAnnounce] = useState('');
  const eligible = new Map(settings.duty.map((d) => [d.userId, d.eligible]));
  const nameOf = (id: string) => members.find((m) => m.id === id)?.name ?? 'Unknown member';
  const changed =
    enabled !== settings.enabled ||
    requirePriority !== settings.requirePriority ||
    mode !== settings.mode ||
    rotation !== settings.rotation ||
    duty.join() !== settings.duty.map((d) => d.userId).join();

  function move(i: number, d: -1 | 1) {
    const next = [...duty];
    [next[i], next[i + d]] = [next[i + d]!, next[i]!];
    setDuty(next);
    setAnnounce(`${nameOf(duty[i]!)} is now number ${i + d + 1} of ${duty.length}`);
  }

  function apply() {
    setError(null);
    save.mutate(
      { enabled, requirePriority, mode, rotation, duty },
      { onSuccess: onClose, onError: (e) => setError(triageErrorText(e)) },
    );
  }

  return (
    <form
      className={dialogStyles.form}
      onSubmit={(e) => {
        e.preventDefault();
        apply();
      }}
    >
      <fieldset disabled={save.isPending} className={dialogStyles.fields}>
        <p>
          <label>
            <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} /> Use
            Triage
          </label>
        </p>
        <p className={ui.hint}>
          Off hides the Triage state in the pickers and stops new issues from entering it. Issues already in
          Triage stay.
        </p>
        <p>
          <label>
            <input
              type="checkbox"
              checked={requirePriority}
              onChange={(e) => setRequirePriority(e.target.checked)}
            />{' '}
            Require a priority before an issue leaves Triage
          </label>
        </p>
        <p>
          <label>
            When an issue enters Triage{' '}
            <select
              className={ui.select}
              value={mode}
              aria-label="Triage responsibility"
              onChange={(e) => setMode(e.target.value as Mode)}
            >
              <option value="none">do nothing</option>
              <option value="notify">notify the people on duty</option>
              <option value="assign">assign it to the person on duty</option>
            </select>
          </label>
        </p>
        <p>
          <label>
            Rotation{' '}
            <select
              className={ui.select}
              value={rotation}
              aria-label="Triage rotation"
              onChange={(e) => setRotation(e.target.value as Rotation)}
            >
              <option value="none">none (everyone listed; assign picks the first)</option>
              <option value="day">one person each day (UTC)</option>
              <option value="week">one person each week (Monday, UTC)</option>
            </select>
          </label>
        </p>
        <p className={ui.hint}>
          People get a notification only when they follow the rules of their own notification settings. An
          agent can be on duty and be assigned; it gets no notification.
        </p>
        <h3>People on duty</h3>
        {duty.length === 0 && <p className={ui.hint}>Nobody is on duty.</p>}
        <ol>
          {duty.map((id, i) => (
            <li key={id}>
              {nameOf(id)}
              {eligible.get(id) === false && (
                <em> (not eligible: inactive or cannot see this team; skipped)</em>
              )}{' '}
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                disabled={i === 0}
                onClick={() => move(i, -1)}
                aria-label={`Move ${nameOf(id)} up`}
              >
                Up
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                disabled={i === duty.length - 1}
                onClick={() => move(i, 1)}
                aria-label={`Move ${nameOf(id)} down`}
              >
                Down
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                onClick={() => setDuty(duty.filter((d) => d !== id))}
                aria-label={`Remove ${nameOf(id)}`}
              >
                Remove
              </button>
            </li>
          ))}
        </ol>
        <p>
          <select
            className={ui.select}
            value={adding}
            aria-label="Add a person on duty"
            onChange={(e) => setAdding(e.target.value)}
          >
            <option value="">Add a person</option>
            {members
              .filter((m) => !duty.includes(m.id))
              .map((m) => (
                <option key={m.id} value={m.id}>
                  {m.name}
                </option>
              ))}
          </select>{' '}
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost}`}
            disabled={!adding}
            onClick={() => {
              setDuty([...duty, adding]);
              setAdding('');
            }}
          >
            Add
          </button>
        </p>
        <p role="status" className="sr-only">
          {announce}
        </p>
        {settings.onDuty.length > 0 && (
          <p className={ui.hint}>On duty now: {settings.onDuty.map(nameOf).join(', ')}.</p>
        )}
      </fieldset>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.actions}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
          Cancel
        </button>
        <button
          type="submit"
          className={`${ui.btn} ${ui.primary}`}
          disabled={!changed || save.isPending}
          data-autofocus
        >
          Save
        </button>
      </div>
    </form>
  );
}
