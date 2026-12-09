// Plain-date maths for the date picker (LAUN-353, docs/internal/decisions-T96-date-picker.md). A day is a
// `YYYY-MM-DD` string. Every step runs on UTC midnight, so a daylight-saving change in the browser zone can
// never skip or repeat a day. Nothing here reads the clock; the caller passes `today`.

const DAY_RE = /^(\d{4})-(\d{2})-(\d{2})$/;
const MS_DAY = 86_400_000;

/**
 * The days the picker moves between (decisions-T96 #11). A step never leaves this range, so the grid never
 * builds a year before 1 or after 9999. `parseDay` is wider (years 1 to 9999): a typed or stored day outside
 * the picker range stays valid, the calendar opens at the nearest end.
 */
export const MIN_DAY = '1900-01-01';
export const MAX_DAY = '2100-12-31';

// Compared as numbers: a string compare breaks for a five digit year ('10000-01-01' < '1900-01-01').
const dayKey = (d: Ymd) => d.y * 10_000 + d.m * 100 + d.d;

export function clampDay(day: string): string {
  const k = dayKey(lenient(day));
  return k < dayKey(lenient(MIN_DAY)) ? MIN_DAY : k > dayKey(lenient(MAX_DAY)) ? MAX_DAY : day;
}

// A tolerant reader for a day that may sit outside 1..9999 (a grid row near the edge): never null for a
// well-formed string. `parseDay` stays strict.
function lenient(day: string): Ymd {
  const m = /^(-?\d+)-(\d{2})-(\d{2})$/.exec(day);
  if (!m) return { y: 2000, m: 1, d: 1 };
  return { y: Number(m[1]), m: Number(m[2]), d: Number(m[3]) };
}

export interface Ymd {
  y: number;
  m: number; // 1..12
  d: number; // 1..31
}

/** The parts of a real calendar day, or null for a bad string or a day that does not exist (2026-02-30). */
export function parseDay(s: string | null | undefined): Ymd | null {
  const m = s ? DAY_RE.exec(s) : null;
  if (!m) return null;
  const y = Number(m[1]);
  const mo = Number(m[2]);
  const d = Number(m[3]);
  if (y < 1 || mo < 1 || mo > 12 || d < 1 || d > daysInMonth(y, mo)) return null;
  return { y, m: mo, d };
}

export function isLeapYear(y: number): boolean {
  return (y % 4 === 0 && y % 100 !== 0) || y % 400 === 0;
}

export function daysInMonth(y: number, m: number): number {
  return [31, isLeapYear(y) ? 29 : 28, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31][m - 1]!;
}

function utc(y: number, m: number, d: number): number {
  const t = new Date(0);
  t.setUTCFullYear(y, m - 1, d); // setUTCFullYear keeps years 0..99 as written
  t.setUTCHours(0, 0, 0, 0);
  return t.getTime();
}

export function formatYmd(y: number, m: number, d: number): string {
  return `${String(y).padStart(4, '0')}-${String(m).padStart(2, '0')}-${String(d).padStart(2, '0')}`;
}

function fromTime(t: number): string {
  const x = new Date(t);
  return formatYmd(x.getUTCFullYear(), x.getUTCMonth() + 1, x.getUTCDate());
}

// Unclamped steps for the grid, which shows a few days past a month edge.
function shiftDays(day: string, n: number): string {
  const p = lenient(day);
  return fromTime(utc(p.y, p.m, p.d) + n * MS_DAY);
}

/** The day `n` days after `day` (negative: before), kept inside MIN_DAY..MAX_DAY. */
export function addDays(day: string, n: number): string {
  return clampDay(shiftDays(day, n));
}

/** The same day `n` months on; a day that the target month lacks moves to its last day (31 Jan + 1 = 28/29 Feb). */
export function addMonths(day: string, n: number): string {
  const p = lenient(day);
  const idx = p.y * 12 + (p.m - 1) + n;
  const y = Math.floor(idx / 12);
  const m = (((idx % 12) + 12) % 12) + 1;
  return clampDay(formatYmd(y, m, Math.min(p.d, daysInMonth(y, m))));
}

/** 0 (Sunday) to 6 (Saturday). */
export function weekday(day: string): number {
  const p = lenient(day);
  return new Date(utc(p.y, p.m, p.d)).getUTCDay();
}

/** The first day of the week that holds `day`, for a week that starts on `first` (0 Sunday .. 6 Saturday). */
export function startOfWeek(day: string, first: number): string {
  return clampDay(shiftDays(day, -((weekday(day) - first + 7) % 7)));
}

export function endOfWeek(day: string, first: number): string {
  return clampDay(shiftDays(shiftDays(day, -((weekday(day) - first + 7) % 7)), 6));
}

export function startOfMonth(day: string): string {
  const p = lenient(day);
  return formatYmd(p.y, p.m, 1);
}

/** The weeks that cover the month of `day`: always six rows of seven days, so the panel keeps one height. */
export function monthGrid(day: string, first: number): string[][] {
  const first1 = startOfMonth(day);
  const start = shiftDays(first1, -((weekday(first1) - first + 7) % 7));
  return Array.from({ length: 6 }, (_, r) =>
    Array.from({ length: 7 }, (_, c) => shiftDays(start, r * 7 + c)),
  );
}

/** Today in the browser zone as a plain day. The one place the picker reads the clock. */
export function localToday(now: Date = new Date()): string {
  return formatYmd(now.getFullYear(), now.getMonth() + 1, now.getDate());
}

/** "Thursday, 19 November 2026" for a screen reader; the month and weekday names come from Intl. */
export function longDay(day: string, locale = 'en-GB'): string {
  const p = parseDay(day);
  if (!p) return day; // a grid cell past year 9999 or before year 1: the plain text, never a throw
  return new Intl.DateTimeFormat(locale, {
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    year: 'numeric',
    timeZone: 'UTC',
  }).format(utc(p.y, p.m, p.d));
}

export function monthTitle(day: string, locale = 'en-GB'): string {
  const p = parseDay(day);
  if (!p) return day.slice(0, 7);
  return new Intl.DateTimeFormat(locale, { month: 'long', year: 'numeric', timeZone: 'UTC' }).format(
    utc(p.y, p.m, p.d),
  );
}

/** Weekday names in the person's order: `short` for the header, `long` for its accessible name. */
export function weekdayNames(first: number, locale = 'en-GB'): { short: string; long: string }[] {
  // 2023-01-01 was a Sunday.
  const short = new Intl.DateTimeFormat(locale, { weekday: 'short', timeZone: 'UTC' });
  const long = new Intl.DateTimeFormat(locale, { weekday: 'long', timeZone: 'UTC' });
  return Array.from({ length: 7 }, (_, i) => {
    const t = utc(2023, 1, 1 + ((first + i) % 7));
    return { short: short.format(t), long: long.format(t) };
  });
}

export type DateFormat = 'iso' | 'dmy' | 'mdy';

/** The placeholder and hint of a date field in this format (LAUN-376, decisions-T128 #2). */
export const DATE_PLACEHOLDER: Record<DateFormat, string> = {
  iso: 'YYYY-MM-DD',
  dmy: 'DD/MM/YYYY',
  mdy: 'MM/DD/YYYY',
};

/** A day as the person reads it in a field: `2026-11-19`, `19/11/2026` or `11/19/2026`. Not a day: the text back. */
export function formatDayAs(day: string, fmt: DateFormat = 'iso'): string {
  const p = parseDay(day);
  if (!p || fmt === 'iso') return day;
  const dd = String(p.d).padStart(2, '0');
  const mm = String(p.m).padStart(2, '0');
  const yy = String(p.y).padStart(4, '0');
  return fmt === 'dmy' ? `${dd}/${mm}/${yy}` : `${mm}/${dd}/${yy}`;
}

/**
 * Typed text to a day (decisions-T96 #12, decisions-T128 #3). `YYYY-MM-DD`, `YYYY/M/D`, `YYYY.M.D` and `YYYY-M-D`
 * are read in every format (a four digit year first is never ambiguous). In `iso` the eight digit `YYYYMMDD` also
 * works; in `dmy` and `mdy` the person's own order works, with `/`, `-` or `.`, a single digit month or day
 * allowed, and eight digits (`DDMMYYYY` or `MMDDYYYY`). Returns the normalised `YYYY-MM-DD`, or null for anything
 * else and for a day that does not exist. This reads what a person types; a stored value still goes through
 * `parseDay`.
 */
export function parseTypedDay(text: string, fmt: DateFormat = 'iso'): string | null {
  const t = text.trim();
  let y: number;
  let mo: number;
  let d: number;
  const iso =
    /^(\d{4})[-/.](\d{1,2})[-/.](\d{1,2})$/.exec(t) ??
    (fmt === 'iso' ? /^(\d{4})(\d{2})(\d{2})$/.exec(t) : null);
  if (iso) {
    [y, mo, d] = [Number(iso[1]), Number(iso[2]), Number(iso[3])];
  } else if (fmt !== 'iso') {
    const m = /^(\d{1,2})[-/.](\d{1,2})[-/.](\d{4})$/.exec(t) ?? /^(\d{2})(\d{2})(\d{4})$/.exec(t);
    // A year below 1000 is not a day-first date.
    if (!m || Number(m[3]) < 1000) return null;
    // Eight digits that are also a real compact ISO day (20121105) stay ISO: refused here, never read day first.
    if (/^\d{8}$/.test(t) && parseDay(`${t.slice(0, 4)}-${t.slice(4, 6)}-${t.slice(6)}`)) return null;
    const [a, b] = [Number(m[1]), Number(m[2])];
    [y, mo, d] = fmt === 'dmy' ? [Number(m[3]), b, a] : [Number(m[3]), a, b];
  } else return null;
  const day = formatYmd(y, mo, d);
  return parseDay(day) ? day : null;
}

/** True when `text` is already the exact form of its day in this format, so a field may commit while typing. */
export function isCanonicalTyped(text: string, fmt: DateFormat = 'iso'): boolean {
  const t = text.trim();
  const day = parseTypedDay(t, fmt);
  return !!day && (t === formatDayAs(day, fmt) || t === day || (fmt === 'iso' && /^\d{8}$/.test(t)));
}

/** Cycle first and last days for a grid (decisions-T128 #5): day to a label such as "Cycle 4 starts". */
export function cycleMarks(
  cycles: readonly { name: string; first: string; last: string }[],
): Record<string, string> {
  const out: Record<string, string> = {};
  const add = (day: string, text: string) => {
    out[day] = out[day] ? `${out[day]}; ${text}` : text;
  };
  for (const c of cycles) {
    add(c.first, `${c.name} starts`);
    add(c.last, `${c.name} ends`);
  }
  return out;
}
