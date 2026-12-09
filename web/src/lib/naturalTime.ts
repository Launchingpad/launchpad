// Natural-language times for snooze and reminders (LAUN-366, decisions-T138). Browser only: the text becomes the
// ISO time the server already takes (decisions-T86 #2). The zone is the person's `timeZone` preference
// (`auto` = the browser's zone) and the week start is their `firstDayOfWeek`. The clock is a parameter.

export interface NaturalOptions {
  /** `auto`, `UTC` or an IANA name (the account preference). */
  timeZone: string;
  /** 0 Sunday, 1 Monday, 6 Saturday. Only "next week" uses it. */
  firstDayOfWeek: number;
}

const zoneOf = (tz: string): string | undefined => (tz && tz !== 'auto' ? tz : undefined);

interface Wall {
  y: number;
  m: number; // 1-12
  d: number;
  h: number;
  min: number;
}

function formatterFor(tz: string | undefined): Intl.DateTimeFormat | null {
  try {
    return new Intl.DateTimeFormat('en-US', {
      timeZone: tz,
      hourCycle: 'h23',
      year: 'numeric',
      month: 'numeric',
      day: 'numeric',
      hour: 'numeric',
      minute: 'numeric',
      second: 'numeric',
    });
  } catch {
    return null; // an unknown zone name
  }
}

function wallOf(t: number, f: Intl.DateTimeFormat): Wall & { s: number } {
  const p: Record<string, number> = {};
  for (const part of f.formatToParts(new Date(t)))
    if (part.type !== 'literal') p[part.type] = Number(part.value);
  return { y: p.year!, m: p.month!, d: p.day!, h: p.hour! % 24, min: p.minute!, s: p.second! };
}

const offsetAt = (t: number, f: Intl.DateTimeFormat): number => {
  const w = wallOf(t, f);
  return Date.UTC(w.y, w.m - 1, w.d, w.h, w.min, w.s) - Math.floor(t / 1000) * 1000;
};

/**
 * The instant at which the clock of the zone shows this wall time. In a fall-back overlap (the hour happens twice)
 * the FIRST occurrence is taken; in a spring-forward gap (the hour does not exist) the time moves AHEAD by the
 * length of the gap (2:30 becomes 3:30). Both hold in every zone: the two offsets around the wall time are tried.
 */
function instantOf(w: Wall, f: Intl.DateTimeFormat): Date {
  const guess = Date.UTC(w.y, w.m - 1, w.d, w.h, w.min);
  const before = offsetAt(guess - 86_400_000, f);
  const after = offsetAt(guess + 86_400_000, f);
  const shows = (t: number) => {
    const x = wallOf(t, f);
    return x.y === w.y && x.m === w.m && x.d === w.d && x.h === w.h && x.min === w.min;
  };
  const valid = [guess - before, guess - after].filter(shows);
  if (valid.length > 0) return new Date(Math.min(...valid));
  return new Date(guess - before); // a gap: the offset before the change puts the time ahead
}

const DAYS: Record<string, number> = {
  sunday: 0,
  sun: 0,
  monday: 1,
  mon: 1,
  tuesday: 2,
  tue: 2,
  tues: 2,
  wednesday: 3,
  wed: 3,
  thursday: 4,
  thu: 4,
  thur: 4,
  thurs: 4,
  friday: 5,
  fri: 5,
  saturday: 6,
  sat: 6,
};

const UNITS: Record<string, number> = {
  m: 60_000,
  min: 60_000,
  mins: 60_000,
  minute: 60_000,
  minutes: 60_000,
  h: 3_600_000,
  hr: 3_600_000,
  hrs: 3_600_000,
  hour: 3_600_000,
  hours: 3_600_000,
  d: 86_400_000,
  day: 86_400_000,
  days: 86_400_000,
  w: 604_800_000,
  wk: 604_800_000,
  wks: 604_800_000,
  week: 604_800_000,
  weeks: 604_800_000,
};

/** "9", "9am", "9:30 pm", "14:00", "noon", "midnight" -> [hour, minute]; null when it is not a time. */
function parseClock(s: string): [number, number] | null {
  if (s === 'noon') return [12, 0];
  if (s === 'midnight') return [0, 0];
  const m = /^(\d{1,2})(?::(\d{2}))?\s*(am|pm|a|p)?$/.exec(s);
  if (!m) return null;
  let h = Number(m[1]);
  const min = m[2] ? Number(m[2]) : 0;
  const ap = m[3]?.[0];
  if (min > 59) return null;
  if (ap) {
    if (h < 1 || h > 12) return null;
    h = (h % 12) + (ap === 'p' ? 12 : 0);
  } else if (h > 23) return null;
  return [h, min];
}

/**
 * Read a phrase such as "tomorrow 9am", "in 2 hours", "next monday", "friday at 5pm", "tonight", "next week".
 * Returns a time after `now`, or null when the phrase is not understood or is in the past.
 */
export function parseNaturalTime(text: string, now: Date, opts: NaturalOptions): Date | null {
  const s = text.trim().toLowerCase().replace(/\s+/g, ' ');
  if (!s) return null;

  // Relative: "in 2 hours", "in an hour", "in 90 min", "in 1 day".
  const rel = /^in (\d+|a|an) ?([a-z]+)$/.exec(s);
  if (rel) {
    const unit = UNITS[rel[2]!];
    const n = rel[1] === 'a' || rel[1] === 'an' ? 1 : Number(rel[1]);
    if (!unit || !(n > 0) || n > 3650) return null;
    return new Date(now.getTime() + n * unit);
  }

  const f = formatterFor(zoneOf(opts.timeZone));
  if (!f) return null;
  const today = wallOf(now.getTime(), f);
  const base = Date.UTC(today.y, today.m - 1, today.d);
  const todayDow = new Date(base).getUTCDay();
  const at = (addDays: number, clock: [number, number]): Date => {
    const dt = new Date(base + addDays * 86_400_000);
    return instantOf(
      { y: dt.getUTCFullYear(), m: dt.getUTCMonth() + 1, d: dt.getUTCDate(), h: clock[0], min: clock[1] },
      f,
    );
  };

  // Split a leading day word from an optional time: "tomorrow at 9am", "next monday 8:30".
  let m: RegExpExecArray | null;
  let day: number | null = null; // days from today
  let rest = '';
  let defaultClock: [number, number] = [9, 0];
  if ((m = /^(today|tonight|tomorrow|tmrw|tmr)(?: (?:at )?(.+))?$/.exec(s))) {
    day = m[1] === 'today' || m[1] === 'tonight' ? 0 : 1;
    if (m[1] === 'tonight') defaultClock = [20, 0];
    rest = m[2] ?? '';
  } else if ((m = /^(?:next |on )?([a-z]+)(?: (?:at )?(.+))?$/.exec(s)) && DAYS[m[1]!] !== undefined) {
    day = (DAYS[m[1]!]! - todayDow + 7) % 7 || 7; // strictly after today
    rest = m[2] ?? '';
  } else if ((m = /^next week(?: (?:at )?(.+))?$/.exec(s))) {
    day = (opts.firstDayOfWeek - todayDow + 7) % 7 || 7;
    rest = m[1] ?? '';
  } else if ((m = /^(?:at )?(.+)$/.exec(s)) && parseClock(m[1]!)) {
    // A bare clock time: today when still ahead, else tomorrow.
    const c = parseClock(m[1]!)!;
    const t = at(0, c);
    return t.getTime() > now.getTime() ? t : at(1, c);
  }
  if (day === null) return null;
  const clock = rest ? parseClock(rest) : defaultClock;
  if (!clock) return null;
  const t = at(day, clock);
  return t.getTime() > now.getTime() ? t : null;
}
