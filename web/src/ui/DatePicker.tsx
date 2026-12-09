import { useCallback, useEffect, useRef, useState, type KeyboardEvent, type Ref } from 'react';
import { useMyPrefs } from '../api/queries';
import {
  addDays,
  addMonths,
  endOfWeek,
  localToday,
  longDay,
  monthGrid,
  monthTitle,
  clampDay,
  DATE_PLACEHOLDER,
  formatDayAs,
  isCanonicalTyped,
  parseDay,
  parseTypedDay,
  startOfWeek,
  weekdayNames,
} from '../lib/dates';
import ui from '../styles/ui.module.css';
import { Floating } from './Floating';
import styles from './datePicker.module.css';

/**
 * The calendar grid (LAUN-353, docs/internal/decisions-T96-date-picker.md). The week starts on the person's
 * first day (`first`, the preference of LAUN-297). A day is a `YYYY-MM-DD` string. Keys: arrows move a day or a
 * week, Home and End the start and end of the week, PageUp and PageDown a month (Shift: a year), Enter or
 * Space picks. One cell is in the tab order (roving), so Tab leaves the grid.
 */
export function DateGrid({
  value,
  onPick,
  first,
  today,
  min,
  autoFocus,
  name,
  marks,
}: {
  value: string;
  onPick: (day: string) => void;
  first: number;
  today: string;
  min?: string;
  autoFocus?: boolean;
  name: string;
  /** Days to mark (a team cycle's first and last day): day to a label. The label joins the cell's name. */
  marks?: Record<string, string>;
}) {
  const start = clampDay(parseDay(value) ? value : today);
  const [focus, setFocus] = useState(start);
  const grid = useRef<HTMLDivElement>(null);
  const moved = useRef(!!autoFocus);
  const weeks = monthGrid(focus, first);
  const month = focus.slice(0, 7);
  const names = weekdayNames(first);
  const titleId = `dp-title-${name.replace(/\W+/g, '-').toLowerCase()}`;

  useEffect(() => {
    if (!moved.current) return;
    grid.current?.querySelector<HTMLElement>('[tabindex="0"]')?.focus();
  }, [focus]);

  const go = useCallback((day: string) => {
    moved.current = true;
    setFocus(day);
  }, []);

  const disabled = (day: string) => !!min && parseDay(min) !== null && day < min;
  const pick = (day: string) => {
    if (parseDay(day) && !disabled(day)) onPick(day);
  };

  const onKey = (e: KeyboardEvent<HTMLButtonElement>, day: string) => {
    const step = (d: string) => {
      e.preventDefault();
      e.stopPropagation();
      go(d);
    };
    switch (e.key) {
      case 'ArrowLeft':
        return step(addDays(day, -1));
      case 'ArrowRight':
        return step(addDays(day, 1));
      case 'ArrowUp':
        return step(addDays(day, -7));
      case 'ArrowDown':
        return step(addDays(day, 7));
      case 'Home':
        return step(startOfWeek(day, first));
      case 'End':
        return step(endOfWeek(day, first));
      case 'PageUp':
        return step(addMonths(day, e.shiftKey ? -12 : -1));
      case 'PageDown':
        return step(addMonths(day, e.shiftKey ? 12 : 1));
      case 'Enter':
      case ' ':
        e.preventDefault();
        e.stopPropagation();
        return pick(day);
    }
  };

  return (
    <div className={styles.grid} data-date-grid>
      <div className={styles.head}>
        <button
          type="button"
          className={styles.nav}
          aria-label="Previous month"
          onClick={() => go(addMonths(focus, -1))}
        >
          ‹
        </button>
        <div className={styles.title} id={titleId} aria-live="polite">
          {monthTitle(focus)}
        </div>
        <button
          type="button"
          className={styles.nav}
          aria-label="Next month"
          onClick={() => go(addMonths(focus, 1))}
        >
          ›
        </button>
      </div>
      <div ref={grid} role="grid" aria-labelledby={titleId}>
        <div role="row" className={styles.row}>
          {names.map((n) => (
            <div key={n.long} role="columnheader" className={styles.dow} aria-label={n.long}>
              {n.short}
            </div>
          ))}
        </div>
        {weeks.map((w) => (
          <div role="row" className={styles.row} key={w[0]}>
            {w.map((day) => {
              const inMonth = day.startsWith(month);
              const cls = [
                styles.day,
                inMonth ? '' : styles.outside,
                day === today ? styles.today : '',
                marks?.[day] ? styles.marked : '',
              ]
                .filter(Boolean)
                .join(' ');
              return (
                <button
                  key={day}
                  type="button"
                  role="gridcell"
                  className={cls}
                  tabIndex={day === focus ? 0 : -1}
                  aria-label={marks?.[day] ? `${longDay(day)}, ${marks[day]}` : longDay(day)}
                  title={marks?.[day]}
                  data-mark={marks?.[day] ? '' : undefined}
                  aria-selected={day === value}
                  aria-current={day === today ? 'date' : undefined}
                  aria-disabled={disabled(day) || undefined}
                  data-day={day}
                  onClick={() => pick(day)}
                  onKeyDown={(e) => onKey(e, day)}
                >
                  {Number(day.slice(8))}
                </button>
              );
            })}
          </div>
        ))}
      </div>
      <div className={styles.foot}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => pick(today)}>
          Today
        </button>
      </div>
    </div>
  );
}

export interface DateFieldProps {
  id: string;
  /** What the field is, for the calendar button and the grid ("Due date"). */
  name: string;
  value: string;
  onChange: (day: string) => void;
  /** The text field's own accessible name when no <label for> names it. */
  'aria-label'?: string;
  className?: string;
  disabled?: boolean;
  readOnly?: boolean;
  min?: string;
  /** Days to mark on the calendar (decisions-T128 #5). */
  marks?: Record<string, string>;
  /** Open the calendar as a floating panel (for a field that is not already in one); default: inline below. */
  popover?: boolean;
  inputRef?: Ref<HTMLInputElement>;
  /** The clock; tests pass a fixed day. */
  today?: string;
  onKeyDown?: (e: KeyboardEvent<HTMLInputElement>) => void;
  'data-autofocus'?: boolean | string;
}

/**
 * A date text field with a calendar (LAUN-353). The value is a `YYYY-MM-DD` string, as the native date input
 * gave. `onChange` fires with a real day or with '' only: half-typed text stays in the field, and leaving it
 * puts the last good value back. The calendar starts its week on the person's first day.
 */
export function DateField({
  id,
  name,
  value,
  onChange,
  className,
  disabled,
  readOnly,
  min,
  marks,
  popover,
  inputRef,
  today,
  onKeyDown,
  ...rest
}: DateFieldProps) {
  const prefs = useMyPrefs();
  const first = prefs.firstDayOfWeek;
  const fmt = prefs.dateFormat;
  const shown = value ? formatDayAs(value, fmt) : '';
  const [draft, setDraft] = useState(shown);
  const [prev, setPrev] = useState(shown);
  if (shown !== prev) {
    setPrev(shown);
    setDraft(shown);
  }
  // What the field holds as a day: the typed text read in the person's format, else the stored value.
  const draftDay = parseTypedDay(draft, fmt);
  const [open, setOpen] = useState(false);
  const wrap = useRef<HTMLDivElement>(null);
  const [anchor, setAnchor] = useState<HTMLButtonElement | null>(null);
  const toggle = useRef<HTMLButtonElement | null>(null);
  const setToggle = useCallback((el: HTMLButtonElement | null) => {
    toggle.current = el;
    setAnchor(el);
  }, []);
  const invalid = draft !== '' && !draftDay;
  const locked = !!disabled || !!readOnly;

  const type = (v: string) => {
    setDraft(v);
    if (v.trim() === '') onChange('');
    else if (isCanonicalTyped(v, fmt)) onChange(parseTypedDay(v, fmt)!);
  };
  // The other forms (2026-1-5, 2026/1/5, 2026.1.5, 5/1/2026) commit on leaving the field or on Enter, so the
  // text does not jump while it is typed (decisions-T96 #12). The text then shows the person's format.
  const commitTyped = () => {
    const day = parseTypedDay(draft, fmt);
    if (day) {
      onChange(day);
      setDraft(formatDayAs(day, fmt));
    } else setDraft(shown);
  };

  // An outside press closes the inline calendar, as Floating does for a panel.
  useEffect(() => {
    if (!open || popover) return;
    const onDown = (e: MouseEvent) => {
      if (!wrap.current?.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown, true);
    return () => document.removeEventListener('mousedown', onDown, true);
  }, [open, popover]);
  const pick = (day: string) => {
    onChange(day);
    setDraft(formatDayAs(day, fmt));
    setOpen(false);
    toggle.current?.focus();
  };
  const grid = (
    <DateGrid
      value={draftDay ?? value}
      first={first}
      marks={marks}
      today={today ?? localToday()}
      min={min}
      name={name}
      autoFocus
      onPick={pick}
    />
  );

  return (
    <div ref={wrap} data-date-field>
      <div className={styles.field}>
        <input
          {...rest}
          ref={inputRef}
          id={id}
          type="text"
          inputMode="text"
          autoComplete="off"
          placeholder={DATE_PLACEHOLDER[fmt]}
          className={className}
          value={draft}
          disabled={disabled}
          readOnly={readOnly}
          aria-invalid={invalid || undefined}
          onChange={(e) => type(e.target.value)}
          onBlur={commitTyped}
          onKeyDown={(e) => {
            if (e.key === 'Enter' && !locked) commitTyped();
            onKeyDown?.(e);
            if (e.key === 'Escape' && open) {
              // Only the calendar closes; the dialog under it stays.
              e.stopPropagation();
              e.preventDefault();
              setOpen(false);
            } else if (!e.defaultPrevented && e.key === 'ArrowDown' && !locked) {
              e.preventDefault();
              setOpen(true);
            }
          }}
        />
        <button
          ref={setToggle}
          type="button"
          className={`${ui.btn} ${ui.ghost} ${styles.toggle}`}
          aria-label={`Calendar for ${name}`}
          aria-haspopup="true"
          aria-expanded={open}
          disabled={locked}
          onMouseDown={(e) => {
            if (open) e.preventDefault();
          }}
          onClick={() => setOpen(!open)}
          onKeyDown={(e) => {
            if (open && e.key === 'Escape') {
              e.stopPropagation();
              setOpen(false);
            }
          }}
        >
          <svg
            width="14"
            height="14"
            viewBox="0 0 16 16"
            fill="none"
            stroke="currentColor"
            strokeWidth="1.5"
            aria-hidden
          >
            <rect x="2" y="3" width="12" height="11" rx="2" />
            <path d="M2 6.5h12M5.5 1.5v3M10.5 1.5v3" />
          </svg>
        </button>
      </div>
      {open &&
        (popover && anchor ? (
          <Floating
            anchor={anchor}
            label={name}
            width={260}
            onClose={(restore) => {
              if (restore) toggle.current?.focus();
              setOpen(false);
            }}
          >
            {grid}
          </Floating>
        ) : (
          <div
            className={styles.inline}
            role="group"
            aria-label={`${name} calendar`}
            onKeyDown={(e) => {
              if (e.key === 'Escape') {
                e.stopPropagation();
                e.preventDefault();
                setOpen(false);
                toggle.current?.focus();
              }
            }}
          >
            {grid}
          </div>
        ))}
    </div>
  );
}

export interface DateTimeFieldProps extends Omit<DateFieldProps, 'value' | 'onChange'> {
  /** `YYYY-MM-DDTHH:mm` (what a `datetime-local` input held), or the empty string. */
  value: string;
  onChange: (value: string) => void;
  /** The time a newly picked day gets when none is set yet (24 hour `HH:mm`). */
  defaultTime?: string;
}

/**
 * The date-time variant (LAUN-376, decisions-T128 #4): the date field of the picker plus a time field. The value
 * is `YYYY-MM-DDTHH:mm`, as `datetime-local` gave, so a caller that turns it into an instant does not change.
 * `onChange` fires with a full value or with '' (the day was cleared). The time is a native `type="time"` input:
 * the phone and the browser show their own time picker and keep the person's 12 or 24 hour habit.
 */
export function DateTimeField({ value, onChange, defaultTime = '09:00', ...rest }: DateTimeFieldProps) {
  const [day, time] = value ? value.split('T') : ['', ''];
  const [kept, setKept] = useState(time || '');
  const t = time || kept || defaultTime;
  return (
    <div className={styles.dtfield}>
      <DateField {...rest} value={day ?? ''} onChange={(d) => onChange(d ? `${d}T${t}` : '')} />
      <input
        type="time"
        className={`${rest.className ?? ''} ${styles.time}`}
        aria-label={`${rest.name} time`}
        value={day ? t : ''}
        disabled={rest.disabled || rest.readOnly || !day}
        onChange={(e) => {
          setKept(e.target.value);
          if (day && e.target.value) onChange(`${day}T${e.target.value}`);
        }}
      />
    </div>
  );
}
