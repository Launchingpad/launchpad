import { useState, type ReactNode } from 'react';
import { useMyPrefs } from '../api/queries';
import { parseNaturalTime } from '../lib/naturalTime';
import { fromLocalInput, timeChoices, toLocalInput } from '../lib/snooze';
import { fullDate } from '../lib/time';
import { DateTimeField } from './DatePicker';
import { Dialog } from './Dialog';
import { Menu, type MenuItem } from './Menu';
import ui from '../styles/ui.module.css';
import styles from './timeMenu.module.css';

/**
 * Pick a time for a snooze or a reminder (LAUN-293): three quick choices and a date-time box in a dialog.
 * `onPick` gets an ISO time. The server checks the limits (after now, at most 180 or 366 days).
 */
export function TimeMenu({
  label,
  trigger,
  triggerClassName,
  dialogTitle,
  onPick,
  align,
  hideChevron = true,
  extra,
  maxDays,
}: {
  label: string;
  trigger: ReactNode;
  triggerClassName?: string;
  dialogTitle: string;
  onPick: (iso: string) => void;
  align?: 'left' | 'right';
  hideChevron?: boolean;
  /** More rows after the choices (a reminder's Cancel). */
  extra?: MenuItem[];
  /** The furthest the server takes: 180 days for a snooze, 366 for a reminder (decisions-T86 #2, #8). */
  maxDays?: number;
}) {
  const [dialog, setDialog] = useState(false);
  const now = new Date();
  const items: MenuItem[] = [
    ...timeChoices(now).map((c) => ({
      label: c.label,
      detail: fullDate(c.at.toISOString()),
      onSelect: () => onPick(c.at.toISOString()),
    })),
    { label: 'Pick a date and time…', onSelect: () => setDialog(true) },
    ...(extra ?? []),
  ];
  return (
    <>
      <Menu
        label={label}
        trigger={trigger}
        triggerClassName={triggerClassName}
        items={items}
        align={align}
        hideChevron={hideChevron}
        wrapClassName={styles.wrap}
      />
      {dialog && (
        <PickTimeDialog
          title={dialogTitle}
          maxDays={maxDays}
          onClose={() => setDialog(false)}
          onPick={(iso) => {
            setDialog(false);
            onPick(iso);
          }}
        />
      )}
    </>
  );
}

type Why = 'bad' | 'past' | 'far';

function PickTimeDialog({
  title,
  maxDays,
  onClose,
  onPick,
}: {
  title: string;
  maxDays?: number;
  onClose: () => void;
  onPick: (iso: string) => void;
}) {
  const [opened] = useState(() => new Date());
  const [value, setValue] = useState(() =>
    toLocalInput(timeChoices(opened).find((c) => c.id === 'tomorrow')!.at),
  );
  const prefs = useMyPrefs();
  // LAUN-366: the input edited last wins (a typed phrase such as "tomorrow 9am", read in the person's zone, or
  // the date box), so nothing the person typed is ignored.
  const [typed, setTyped] = useState('');
  const [source, setSource] = useState<'date' | 'typed'>('date');
  // The check is run again at the press of Set, against the clock of that moment.
  const [late, setLate] = useState<Why | null>(null);
  const resolve = (now: Date): { iso: string } | { why: Why } => {
    let t: Date | null;
    if (source === 'typed') {
      t = parseNaturalTime(typed, now, { timeZone: prefs.timeZone, firstDayOfWeek: prefs.firstDayOfWeek });
      if (!t) {
        // A phrase that parses only in the future fails as "not understood"; a past clock time is "past".
        return { why: 'bad' };
      }
    } else {
      const iso = fromLocalInput(value, now);
      if (!iso) return { why: 'past' };
      t = new Date(iso);
    }
    if (t.getTime() <= now.getTime()) return { why: 'past' };
    if (maxDays !== undefined && t.getTime() - now.getTime() > maxDays * 86_400_000) return { why: 'far' };
    return { iso: t.toISOString() };
  };
  const r = resolve(opened);
  const iso = 'iso' in r ? r.iso : null;
  const why: Why | null = late ?? ('why' in r ? r.why : null);
  const submit = () => {
    const now = new Date();
    const out = resolve(now);
    if ('iso' in out) onPick(out.iso);
    else setLate(out.why);
  };
  const message = (w: Why) =>
    w === 'bad'
      ? 'Not understood. Try "tomorrow 9am".'
      : w === 'far'
        ? `Too far ahead (max ${maxDays} days).`
        : 'Pick a time in the future.';
  const typedOn = source === 'typed' && typed.trim() !== '';
  return (
    <Dialog
      title={title}
      onClose={onClose}
      width={360}
      footer={
        <>
          <button type="button" className={ui.btn} onClick={onClose}>
            Cancel
          </button>
          <button
            type="button"
            className={`${ui.btn} ${ui.primary}`}
            disabled={!iso || late !== null}
            onClick={submit}
          >
            Set
          </button>
        </>
      }
    >
      {/* The date box is first, so it keeps the initial focus. */}
      <div className={ui.field}>
        <label htmlFor="time-menu-at">Date and time</label>
        <DateTimeField
          id="time-menu-at"
          name="Reminder"
          className={ui.input}
          popover
          value={value}
          min={toLocalInput(opened).slice(0, 10)}
          onChange={(v) => {
            setValue(v);
            setSource('date');
            setLate(null);
          }}
        />
      </div>
      <div className={ui.field}>
        <label htmlFor="time-menu-text">Or type a time</label>
        <input
          id="time-menu-text"
          className={ui.input}
          placeholder="tomorrow 9am, in 2 hours, next monday"
          value={typed}
          onChange={(e) => {
            setTyped(e.target.value);
            setSource(e.target.value.trim() ? 'typed' : 'date');
            setLate(null);
          }}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !e.nativeEvent.isComposing && iso && late === null) {
              e.preventDefault();
              submit();
            }
          }}
          aria-describedby="time-menu-preview"
          autoComplete="off"
        />
      </div>
      <p id="time-menu-preview" className={ui.hint} role="status">
        {why !== null && (typedOn || source === 'date') ? message(why) : iso && typedOn ? fullDate(iso) : ''}
      </p>
    </Dialog>
  );
}
