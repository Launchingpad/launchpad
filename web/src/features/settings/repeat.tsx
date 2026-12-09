import type { RecurringIssue } from '../../api/types';
import ui from '../../styles/ui.module.css';
import rec from './recurring.module.css';

/** The repeat fields shared by the create dialog and the recurring issues dialog (LAUN-392, decisions-T125). */
export type Frequency = RecurringIssue['frequency'];
export type RepeatMode = Frequency | 'none';

export const UNIT: Record<Frequency, [string, string]> = {
  daily: ['day', 'days'],
  weekly: ['week', 'weeks'],
  monthly: ['month', 'months'],
};
/** The largest "every N" per frequency (LAUN-263, decisions-T103 #3): the server checks it too. */
export const MAX_INTERVAL: Record<Frequency, number> = { daily: 365, weekly: 52, monthly: 12 };
export const DEFAULT_RUN_TIME = '00:01';

/** ISO weekdays: 1 Monday to 7 Sunday, as the API sends them. */
export const ISO_WEEKDAYS: { n: number; short: string; long: string }[] = [
  { n: 1, short: 'Mon', long: 'Monday' },
  { n: 2, short: 'Tue', long: 'Tuesday' },
  { n: 3, short: 'Wed', long: 'Wednesday' },
  { n: 4, short: 'Thu', long: 'Thursday' },
  { n: 5, short: 'Fri', long: 'Friday' },
  { n: 6, short: 'Sat', long: 'Saturday' },
  { n: 7, short: 'Sun', long: 'Sunday' },
];

export type RepeatValue = {
  mode: RepeatMode;
  interval: number;
  /** ISO weekdays (weekly only); empty: the weekday of the start date. */
  weekdays: number[];
  /** "HH:MM" in the team's time zone. */
  runTime: string;
};

export const NO_REPEAT: RepeatValue = { mode: 'none', interval: 1, weekdays: [], runTime: DEFAULT_RUN_TIME };

/** True when the value describes a schedule that can be sent. */
export function repeatValid(v: RepeatValue): boolean {
  if (v.mode === 'none') return true;
  return (
    Number.isInteger(v.interval) &&
    v.interval >= 1 &&
    v.interval <= MAX_INTERVAL[v.mode] &&
    /^([01]\d|2[0-3]):[0-5]\d$/.test(v.runTime)
  );
}

/** The schedule fields of a create or update body. Defaults are left out, so the body stays small. */
export function repeatBody(v: RepeatValue & { mode: Frequency }) {
  return {
    frequency: v.mode,
    interval: v.interval,
    ...(v.mode === 'weekly' && v.weekdays.length ? { weekdays: [...v.weekdays].sort() } : {}),
    ...(v.runTime !== DEFAULT_RUN_TIME ? { runTime: v.runTime } : {}),
  };
}

/**
 * The fields of a repeat: "every N units", the weekdays of a weekly one and the time of day.
 * With `allowNone` the unit list starts with "Does not repeat" and hides the rest.
 */
export function RepeatFields({
  value,
  onChange,
  idPrefix,
  allowNone = false,
}: {
  value: RepeatValue;
  onChange: (v: RepeatValue) => void;
  idPrefix: string;
  allowNone?: boolean;
}) {
  const set = (p: Partial<RepeatValue>) => onChange({ ...value, ...p });
  const none = value.mode === 'none';
  const max = value.mode === 'none' ? 365 : MAX_INTERVAL[value.mode];
  return (
    <div className={rec.fields}>
      <div className={rec.row}>
        {!none && (
          <label htmlFor={`${idPrefix}-interval`}>
            Repeat every{' '}
            <input
              id={`${idPrefix}-interval`}
              className={ui.input}
              type="number"
              min={1}
              max={max}
              value={Number.isNaN(value.interval) ? '' : value.interval}
              style={{ width: 72 }}
              onChange={(e) => set({ interval: e.target.value === '' ? NaN : Number(e.target.value) })}
            />
          </label>
        )}
        <select
          id={`${idPrefix}-unit`}
          className={ui.select}
          value={value.mode}
          aria-label="Repeat unit"
          onChange={(e) => {
            const mode = e.target.value as RepeatMode;
            set({
              mode,
              interval: mode === 'none' ? 1 : Math.min(Math.max(value.interval || 1, 1), MAX_INTERVAL[mode]),
              weekdays: mode === 'weekly' ? value.weekdays : [],
            });
          }}
        >
          {allowNone && <option value="none">Does not repeat</option>}
          {(Object.keys(UNIT) as Frequency[]).map((f) => (
            <option key={f} value={f}>
              {UNIT[f][1]}
            </option>
          ))}
        </select>
      </div>
      {value.mode === 'weekly' && (
        <fieldset className={rec.days}>
          <legend>On these days (none: the weekday of the start date)</legend>
          {ISO_WEEKDAYS.map((d) => (
            <label key={d.n} className={rec.day}>
              <input
                type="checkbox"
                checked={value.weekdays.includes(d.n)}
                aria-label={d.long}
                onChange={(e) =>
                  set({
                    weekdays: e.target.checked
                      ? [...value.weekdays, d.n].sort()
                      : value.weekdays.filter((x) => x !== d.n),
                  })
                }
              />
              <span aria-hidden="true">{d.short}</span>
            </label>
          ))}
        </fieldset>
      )}
      {!none && (
        <div className={ui.field}>
          <label htmlFor={`${idPrefix}-time`}>Time of day (team time zone)</label>
          <input
            id={`${idPrefix}-time`}
            className={ui.input}
            type="time"
            value={value.runTime}
            required
            onChange={(e) => set({ runTime: e.target.value })}
          />
        </div>
      )}
    </div>
  );
}
