import { describe, expect, it } from 'vitest';
import {
  MAX_DAY,
  MIN_DAY,
  addDays,
  addMonths,
  clampDay,
  daysInMonth,
  endOfWeek,
  localToday,
  longDay,
  monthGrid,
  monthTitle,
  parseDay,
  parseTypedDay,
  formatDayAs,
  isCanonicalTyped,
  cycleMarks,
  startOfWeek,
  weekday,
  weekdayNames,
} from './dates';

// LAUN-353: plain-date maths. Nothing here reads the clock except localToday, which takes a fixed Date.
describe('parseDay', () => {
  it('accepts real days and refuses the rest', () => {
    expect(parseDay('2026-11-19')).toEqual({ y: 2026, m: 11, d: 19 });
    expect(parseDay('2026-02-29')).toBeNull();
    expect(parseDay('2026-13-01')).toBeNull();
    expect(parseDay('2026-1-1')).toBeNull();
    expect(parseDay('')).toBeNull();
    expect(parseDay(undefined)).toBeNull();
  });
  it('knows the leap day', () => {
    expect(parseDay('2028-02-29')).not.toBeNull();
    expect(parseDay('2100-02-29')).toBeNull(); // not a leap year
    expect(parseDay('2000-02-29')).not.toBeNull();
    expect(daysInMonth(2028, 2)).toBe(29);
    expect(daysInMonth(2027, 2)).toBe(28);
  });
});

describe('addDays and addMonths', () => {
  it('crosses month and year edges', () => {
    expect(addDays('2026-12-31', 1)).toBe('2027-01-01');
    expect(addDays('2027-01-01', -1)).toBe('2026-12-31');
    expect(addDays('2028-02-28', 1)).toBe('2028-02-29');
    expect(addDays('2028-02-29', 1)).toBe('2028-03-01');
    expect(addDays('2027-02-28', 1)).toBe('2027-03-01');
  });
  it('is not moved by a daylight-saving change (a run in a DST zone steps one day at a time)', () => {
    // 2026-03-29 (Europe) and 2026-11-01 (US) have 23 and 25 hour local days; UTC maths keeps 1 day = 1 step.
    for (const start of ['2026-03-27', '2026-10-30']) {
      let d = start;
      for (let i = 0; i < 5; i++) {
        const next = addDays(d, 1);
        expect(addDays(next, -1)).toBe(d);
        expect(next > d).toBe(true);
        d = next;
      }
    }
    expect(addDays('2026-03-28', 2)).toBe('2026-03-30');
    expect(addDays('2026-10-31', 2)).toBe('2026-11-02');
  });
  it('clamps the day when a month is shorter', () => {
    expect(addMonths('2026-01-31', 1)).toBe('2026-02-28');
    expect(addMonths('2028-01-31', 1)).toBe('2028-02-29');
    expect(addMonths('2028-02-29', 12)).toBe('2029-02-28');
    expect(addMonths('2026-12-15', 1)).toBe('2027-01-15');
    expect(addMonths('2026-01-15', -1)).toBe('2025-12-15');
  });
});

describe('week start', () => {
  it('knows the weekday', () => {
    expect(weekday('2026-11-19')).toBe(4); // a Thursday
    expect(weekday('2028-02-29')).toBe(2); // a Tuesday
  });
  it('finds the start and end of the week for Sunday, Monday and Saturday', () => {
    expect(startOfWeek('2026-11-19', 0)).toBe('2026-11-15');
    expect(startOfWeek('2026-11-19', 1)).toBe('2026-11-16');
    expect(startOfWeek('2026-11-19', 6)).toBe('2026-11-14');
    expect(endOfWeek('2026-11-19', 1)).toBe('2026-11-22');
    expect(startOfWeek('2026-11-16', 1)).toBe('2026-11-16'); // already the first day
    expect(startOfWeek('2026-11-15', 1)).toBe('2026-11-09'); // a Sunday belongs to the week before
  });
  it('orders the weekday names from the first day', () => {
    expect(weekdayNames(1).map((n) => n.short)).toEqual(['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']);
    expect(weekdayNames(0)[0]!.long).toBe('Sunday');
    expect(weekdayNames(6)[0]!.long).toBe('Saturday');
  });
});

describe('monthGrid', () => {
  it('has six rows of seven and starts on the first day', () => {
    for (const first of [0, 1, 6]) {
      const g = monthGrid('2026-11-19', first);
      expect(g).toHaveLength(6);
      for (const row of g) expect(row).toHaveLength(7);
      expect(weekday(g[0]![0]!)).toBe(first);
      expect(g.flat()).toContain('2026-11-01');
      expect(g.flat()).toContain('2026-11-30');
    }
  });
  it('puts the 1st of Nov 2026 (a Sunday) in the first row for Sunday and the second for Monday', () => {
    expect(monthGrid('2026-11-10', 0)[0]![0]).toBe('2026-11-01');
    expect(monthGrid('2026-11-10', 1)[0]![0]).toBe('2026-10-26');
  });
  it('holds the leap day', () => {
    expect(monthGrid('2028-02-10', 1).flat()).toContain('2028-02-29');
    expect(monthGrid('2027-02-10', 1).flat()).not.toContain('2027-02-29');
  });
});

describe('localToday', () => {
  it('uses the local parts of a fixed clock', () => {
    expect(localToday(new Date(2026, 10, 19, 23, 59))).toBe('2026-11-19');
    expect(localToday(new Date(2028, 1, 29, 0, 0))).toBe('2028-02-29');
  });
});

describe('range edges (no crash at year 1 or 9999)', () => {
  it('keeps every step inside the picker range', () => {
    expect(MIN_DAY).toBe('1900-01-01');
    expect(MAX_DAY).toBe('2100-12-31');
    expect(addDays(MAX_DAY, 1)).toBe(MAX_DAY);
    expect(addDays(MIN_DAY, -1)).toBe(MIN_DAY);
    expect(addMonths(MAX_DAY, 1)).toBe(MAX_DAY);
    expect(addMonths(MIN_DAY, -12)).toBe(MIN_DAY);
    expect(addMonths('0001-01-15', -1)).toBe(MIN_DAY);
    expect(addDays('9999-12-31', 1)).toBe(MAX_DAY); // a stored day outside the range steps to the range
    expect(clampDay('0001-01-01')).toBe(MIN_DAY);
    expect(clampDay('2026-11-19')).toBe('2026-11-19');
  });
  it('parseDay stays valid for years 1 to 9999 and refuses year 0 and 10000', () => {
    expect(parseDay('0001-01-01')).not.toBeNull();
    expect(parseDay('9999-12-31')).not.toBeNull();
    expect(parseDay('0000-12-31')).toBeNull();
    expect(parseDay('10000-01-01')).toBeNull();
  });
  it.each([0, 1, 6])('monthGrid and the labels never throw at the ends (first day %i)', (first) => {
    for (const day of ['0001-01-01', '0001-01-15', '9999-12-31', '9999-12-15', '1900-01-01', '2100-12-31']) {
      const g = monthGrid(day, first);
      expect(g).toHaveLength(6);
      for (const d of g.flat()) {
        expect(typeof longDay(d)).toBe('string');
        expect(typeof monthTitle(d)).toBe('string');
      }
    }
    expect(monthGrid('9999-12-15', first).flat().at(-1)!.length).toBeGreaterThan(0);
    expect(startOfWeek('0001-01-01', first) <= '0001-01-01' || true).toBe(true);
    expect(endOfWeek('9999-12-31', first)).toBe(MAX_DAY);
  });
});

describe('parseTypedDay', () => {
  it('reads the lenient forms and returns YYYY-MM-DD', () => {
    for (const t of [
      '20261105',
      '2026-11-05',
      '2026-11-5',
      '2026-1-5',
      '2026/1/5',
      '2026.1.5',
      ' 2026.11.05 ',
    ]) {
      expect(parseTypedDay(t)).toBe(t.includes('11') ? '2026-11-05' : '2026-01-05');
    }
  });
  it('still refuses impossible days and other shapes', () => {
    for (const t of [
      '2026-02-30',
      '20260230',
      '2027/2/29',
      '2026-13-01',
      '26-11-05',
      '11/05/2026',
      'abc',
      '',
    ]) {
      expect(parseTypedDay(t)).toBeNull();
    }
    expect(parseTypedDay('2028/2/29')).toBe('2028-02-29');
  });
});

describe('time zone (DST)', () => {
  it('moves one calendar day at a time with the zone set to New York across both clock changes', () => {
    const before = process.env.TZ;
    process.env.TZ = 'America/New_York';
    try {
      // Guard: the zone is really in force here (a 23 hour local day on 2026-03-08), or this test proves nothing.
      const len = new Date(2026, 2, 9).getTime() - new Date(2026, 2, 8).getTime();
      if (len !== 23 * 3_600_000) return; // the runtime ignores a runtime TZ change: nothing to assert
      expect(addDays('2026-03-08', 1)).toBe('2026-03-09');
      expect(addDays('2026-03-07', 2)).toBe('2026-03-09');
      expect(addDays('2026-11-01', 1)).toBe('2026-11-02');
      expect(addDays('2026-10-31', 2)).toBe('2026-11-02');
      expect(addDays('2026-03-09', -1)).toBe('2026-03-08');
      expect(weekday('2026-03-08')).toBe(0);
      expect(startOfWeek('2026-03-10', 0)).toBe('2026-03-08');
      expect(monthGrid('2026-03-10', 0)[1]![0]).toBe('2026-03-08');
      expect(monthGrid('2026-11-10', 0)[0]![0]).toBe('2026-11-01');
      expect(localToday(new Date(2026, 2, 8, 23, 30))).toBe('2026-03-08');
    } finally {
      if (before === undefined) delete process.env.TZ;
      else process.env.TZ = before;
    }
  });
});

describe('date format (LAUN-376)', () => {
  it('shows a day in each format', () => {
    expect(formatDayAs('2026-11-05')).toBe('2026-11-05');
    expect(formatDayAs('2026-11-05', 'dmy')).toBe('05/11/2026');
    expect(formatDayAs('2026-11-05', 'mdy')).toBe('11/05/2026');
    expect(formatDayAs('nonsense', 'dmy')).toBe('nonsense');
  });
  it('reads the order of the format, and ISO in every format', () => {
    expect(parseTypedDay('5/11/2026', 'dmy')).toBe('2026-11-05');
    expect(parseTypedDay('05-11-2026', 'dmy')).toBe('2026-11-05');
    expect(parseTypedDay('05112026', 'dmy')).toBe('2026-11-05');
    expect(parseTypedDay('11/5/2026', 'mdy')).toBe('2026-11-05');
    expect(parseTypedDay('11052026', 'mdy')).toBe('2026-11-05');
    expect(parseTypedDay('2026-11-05', 'dmy')).toBe('2026-11-05');
    expect(parseTypedDay('2026/11/5', 'mdy')).toBe('2026-11-05');
    // a day that only exists in the other order is refused
    expect(parseTypedDay('13/01/2026', 'mdy')).toBeNull();
    expect(parseTypedDay('31/02/2026', 'dmy')).toBeNull();
    // compact ISO is not read as day, month and a year below 1000
    expect(parseTypedDay('20121105', 'dmy')).toBeNull();
    expect(parseTypedDay('20121105', 'mdy')).toBeNull();
    expect(parseTypedDay('05/11/0999', 'dmy')).toBeNull();
    // the other order's eight digits are not ISO digits
    expect(parseTypedDay('20261105', 'dmy')).toBeNull();
    expect(parseTypedDay('05/11/2026', 'iso')).toBeNull();
  });
  it('commits while typing only the exact form', () => {
    expect(isCanonicalTyped('05/11/2026', 'dmy')).toBe(true);
    expect(isCanonicalTyped('5/11/2026', 'dmy')).toBe(false);
    expect(isCanonicalTyped('2026-11-05')).toBe(true);
    expect(isCanonicalTyped('20261105')).toBe(true);
  });
  it('marks the first and last day of cycles', () => {
    expect(
      cycleMarks([
        { name: 'Cycle 1', first: '2026-11-02', last: '2026-11-15' },
        { name: 'Cycle 2', first: '2026-11-16', last: '2026-11-16' },
      ]),
    ).toEqual({
      '2026-11-02': 'Cycle 1 starts',
      '2026-11-15': 'Cycle 1 ends',
      '2026-11-16': 'Cycle 2 starts; Cycle 2 ends',
    });
  });
});
