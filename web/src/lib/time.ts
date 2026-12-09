import { useSyncExternalStore } from 'react';

const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto', style: 'narrow' });

export function relativeTime(iso: string | null | undefined, now: number = Date.now()): string {
  if (!iso) return '';
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return '';
  const s = Math.round((t - now) / 1000);
  const abs = Math.abs(s);
  if (abs < 45) return 'now';
  if (abs < 3600) return rtf.format(Math.round(s / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(s / 3600), 'hour');
  if (abs < 86400 * 30) return rtf.format(Math.round(s / 86400), 'day');
  if (abs < 86400 * 365) return rtf.format(Math.round(s / (86400 * 30)), 'month');
  return rtf.format(Math.round(s / (86400 * 365)), 'year');
}

// LAUN-354 (docs/internal/decisions-T115-preferences-density-time.md): the person's date format, time format and
// time zone. A small store: `setDisplayFormats` (called by applyDateFormats in lib/prefs.ts) replaces the value
// and tells the subscribers, `useDisplayFormats` makes a component read it, so a view that is already mounted draws
// again when the preferences arrive or change. The defaults (`iso`, `auto`, `auto`) are exactly the old output.
export type DisplayFormats = { dateFormat: string; timeFormat: string; timeZone: string };
export const DEFAULT_FORMATS: DisplayFormats = { dateFormat: 'iso', timeFormat: 'auto', timeZone: 'auto' };
/** The localStorage key of the remembered formats (read here before the first paint, written by prefs.ts). */
export const FORMATS_KEY = 'launchpad-date-formats';

const DATE_VALUES = ['iso', 'dmy', 'mdy'];
const TIME_VALUES = ['auto', '12h', '24h'];

/** The remembered formats, each field checked; anything else is the browser's formats. */
function remembered(): DisplayFormats {
  try {
    const raw = localStorage.getItem(FORMATS_KEY);
    if (!raw) return DEFAULT_FORMATS;
    const j = JSON.parse(raw) as Partial<DisplayFormats> | null;
    if (!j || typeof j !== 'object') return DEFAULT_FORMATS;
    return {
      dateFormat:
        typeof j.dateFormat === 'string' && DATE_VALUES.includes(j.dateFormat) ? j.dateFormat : 'iso',
      timeFormat:
        typeof j.timeFormat === 'string' && TIME_VALUES.includes(j.timeFormat) ? j.timeFormat : 'auto',
      timeZone: typeof j.timeZone === 'string' && j.timeZone.length <= 64 ? j.timeZone : 'auto',
    };
  } catch {
    /* storage blocked or bad JSON: the browser's formats */
    return DEFAULT_FORMATS;
  }
}

let formats: DisplayFormats = remembered();
const listeners = new Set<() => void>();

export function setDisplayFormats(f: DisplayFormats): void {
  if (
    f.dateFormat === formats.dateFormat &&
    f.timeFormat === formats.timeFormat &&
    f.timeZone === formats.timeZone
  )
    return;
  formats = { ...f };
  cache.clear();
  for (const l of listeners) l();
}

const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => void listeners.delete(l);
};

/** Call in a component that shows a date: it draws again when the person's formats change. */
export function useDisplayFormats(): DisplayFormats {
  return useSyncExternalStore(
    subscribe,
    () => formats,
    () => DEFAULT_FORMATS,
  );
}

// One Intl.DateTimeFormat per option set, dropped when the formats change (building one is the slow part).
const cache = new Map<string, Intl.DateTimeFormat>();
function dtf(locale: string | undefined, opts: Intl.DateTimeFormatOptions): Intl.DateTimeFormat {
  const key = `${locale ?? ''}|${JSON.stringify(opts)}`;
  let f = cache.get(key);
  if (!f) {
    f = new Intl.DateTimeFormat(locale, opts);
    cache.set(key, f);
  }
  return f;
}

/** The zone, when it is one the browser knows; else undefined (the browser's own zone). Checked once per value. */
const zoneChecked = new Map<string, string | undefined>();
function zone(): string | undefined {
  const z = formats.timeZone;
  if (z === 'auto') return undefined;
  if (!zoneChecked.has(z)) {
    try {
      new Intl.DateTimeFormat('en', { timeZone: z });
      zoneChecked.set(z, z);
    } catch {
      zoneChecked.set(z, undefined);
    }
  }
  return zoneChecked.get(z);
}

// The date format is develop's `dateFormat` (decisions-T128): `iso` is the default and today's output (the browser's
// own date part); only `dmy` and `mdy` change how a timestamp's date reads. No second date setting.
const DATE_LOCALE: Record<string, string> = { dmy: 'en-GB', mdy: 'en-US' };

/** The date part in the chosen format; the browser's own for the default `iso`. */
function datePart(d: Date): string {
  const timeZone = zone();
  const loc = DATE_LOCALE[formats.dateFormat];
  if (!loc) return dtf(undefined, { timeZone, year: 'numeric', month: 'numeric', day: 'numeric' }).format(d);
  return dtf(loc, { year: 'numeric', month: '2-digit', day: '2-digit', timeZone }).format(d);
}

/** The time part in the chosen format; the browser's own when `auto`. */
function timePart(d: Date): string {
  const timeZone = zone();
  if (formats.timeFormat === '12h')
    return dtf('en-US', { hour: 'numeric', minute: '2-digit', hour12: true, timeZone }).format(d);
  if (formats.timeFormat === '24h')
    return dtf('en-GB', { hour: '2-digit', minute: '2-digit', hour12: false, timeZone }).format(d);
  return dtf(undefined, { hour: 'numeric', minute: 'numeric', second: 'numeric', timeZone }).format(d);
}

/** Date and time in one string. A plain space joins them: a comma is not right in every locale. */
const joined = (d: Date) => `${datePart(d)} ${timePart(d)}`;

const isAuto = () =>
  formats.dateFormat === 'iso' && formats.timeFormat === 'auto' && formats.timeZone === 'auto';

/** A date and time ("20/11/2026 14:05"), in the person's formats. */
export function fullDate(iso: string | null | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  return isAuto() ? d.toLocaleString() : joined(d);
}

/** A date and time for a settings table ("20 Nov 2026, 14:05"): the medium style when the formats are the defaults. */
export function mediumDate(iso: string | null | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  if (isAuto()) return d.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  return joined(d);
}

/** A calendar date for a card ("26 Oct 2026"), in the person's zone and, when chosen, format. */
export function shortDate(iso: string | null | undefined): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  if (DATE_LOCALE[formats.dateFormat]) return datePart(d);
  return dtf('en-GB', { day: 'numeric', month: 'short', year: 'numeric', timeZone: zone() }).format(d);
}
