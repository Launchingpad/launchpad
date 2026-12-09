import { describe, expect, it } from 'vitest';
import { parseNaturalTime } from './naturalTime';

const UTC = { timeZone: 'UTC', firstDayOfWeek: 1 };
// Thursday 2026-12-03 10:00 UTC.
const now = new Date('2026-12-03T10:00:00Z');
const p = (s: string, o = UTC, n = now) => parseNaturalTime(s, n, o)?.toISOString() ?? null;

describe('parseNaturalTime', () => {
  it('reads relative times', () => {
    expect(p('in 2 hours')).toBe('2026-12-03T12:00:00.000Z');
    expect(p('in an hour')).toBe('2026-12-03T11:00:00.000Z');
    expect(p('in 90 min')).toBe('2026-12-03T11:30:00.000Z');
    expect(p('in 2 days')).toBe('2026-12-05T10:00:00.000Z');
    expect(p('in 0 hours')).toBeNull();
    expect(p('in 2 parsecs')).toBeNull();
  });
  it('reads tomorrow, today and tonight', () => {
    expect(p('tomorrow')).toBe('2026-12-04T09:00:00.000Z');
    expect(p('Tomorrow 9am')).toBe('2026-12-04T09:00:00.000Z');
    expect(p('tomorrow at 5:30pm')).toBe('2026-12-04T17:30:00.000Z');
    expect(p('tomorrow noon')).toBe('2026-12-04T12:00:00.000Z');
    expect(p('today 3pm')).toBe('2026-12-03T15:00:00.000Z');
    expect(p('today 8am')).toBeNull(); // in the past
    expect(p('tonight')).toBe('2026-12-03T20:00:00.000Z');
  });
  it('reads weekdays as strictly after today', () => {
    expect(p('next monday')).toBe('2026-12-07T09:00:00.000Z');
    expect(p('friday 14:00')).toBe('2026-12-04T14:00:00.000Z');
    expect(p('thursday')).toBe('2026-12-10T09:00:00.000Z');
    expect(p('on sat at 10am')).toBe('2026-12-05T10:00:00.000Z');
  });
  it('next week uses the first day of the week', () => {
    expect(p('next week')).toBe('2026-12-07T09:00:00.000Z');
    expect(p('next week', { ...UTC, firstDayOfWeek: 0 })).toBe('2026-12-06T09:00:00.000Z');
    expect(p('next week', { ...UTC, firstDayOfWeek: 6 })).toBe('2026-12-05T09:00:00.000Z');
  });
  it('a bare clock time is today when ahead, else tomorrow', () => {
    expect(p('5pm')).toBe('2026-12-03T17:00:00.000Z');
    expect(p('at 9am')).toBe('2026-12-04T09:00:00.000Z');
  });
  it('rejects nonsense', () => {
    for (const s of ['', '   ', 'soon', 'tomorrow 25:00', 'tomorrow 13pm', 'blursday'])
      expect(p(s)).toBeNull();
  });
  it('uses the zone of the preference for the wall time and the day', () => {
    const ny = { timeZone: 'America/New_York', firstDayOfWeek: 1 };
    // 2026-12-03 10:00Z is 05:00 in New York (EST, -5).
    expect(p('tomorrow 9am', ny)).toBe('2026-12-04T14:00:00.000Z');
    // 03:00Z on the 3rd is still the 2nd in New York: tomorrow is the 3rd.
    expect(p('tomorrow', ny, new Date('2026-12-03T03:00:00Z'))).toBe('2026-12-03T14:00:00.000Z');
    const tokyo = { timeZone: 'Asia/Tokyo', firstDayOfWeek: 1 };
    expect(p('tomorrow 9am', tokyo)).toBe('2026-12-04T00:00:00.000Z');
  });
  it('keeps the wall time across daylight saving', () => {
    const ny = { timeZone: 'America/New_York', firstDayOfWeek: 1 };
    // Saturday 2026-03-07 20:00 EST; Sunday 03-08 9:00 is EDT (-4).
    expect(p('tomorrow 9am', ny, new Date('2026-03-08T01:00:00Z'))).toBe('2026-03-08T13:00:00.000Z');
    // Fall back 2026-11-01: Saturday evening, tomorrow 9am is EST (-5).
    expect(p('tomorrow 9am', ny, new Date('2026-11-01T00:00:00Z'))).toBe('2026-11-01T14:00:00.000Z');
  });
  it('moves a time in a spring-forward gap ahead and takes the first of a fall-back overlap, in every zone', () => {
    const z = (timeZone: string) => ({ timeZone, firstDayOfWeek: 1 });
    // New York: 2026-03-08 02:00 -> 03:00. "tomorrow 2:30am" is 03:30 EDT = 07:30Z.
    expect(p('tomorrow 2:30am', z('America/New_York'), new Date('2026-03-08T01:00:00Z'))).toBe(
      '2026-03-08T07:30:00.000Z',
    );
    // New York: 2026-11-01 01:30 happens twice; the first is EDT = 05:30Z.
    expect(p('tomorrow 1:30am', z('America/New_York'), new Date('2026-11-01T00:00:00Z'))).toBe(
      '2026-11-01T05:30:00.000Z',
    );
    // London: 2026-03-29 01:00 -> 02:00. 01:30 is 02:30 BST = 01:30Z.
    expect(p('tomorrow 1:30am', z('Europe/London'), new Date('2026-03-28T12:00:00Z'))).toBe(
      '2026-03-29T01:30:00.000Z',
    );
    // London: 2026-10-25 01:30 happens twice; the first is BST = 00:30Z.
    expect(p('tomorrow 1:30am', z('Europe/London'), new Date('2026-10-24T12:00:00Z'))).toBe(
      '2026-10-25T00:30:00.000Z',
    );
    // Auckland: 2026-09-27 02:00 -> 03:00 (NZST +12 -> NZDT +13). 02:30 is 03:30 NZDT = 14:30Z on the 26th.
    expect(p('tomorrow 2:30am', z('Pacific/Auckland'), new Date('2026-09-26T04:00:00Z'))).toBe(
      '2026-09-26T14:30:00.000Z',
    );
    // Auckland: 2026-04-05 03:00 NZDT -> 02:00 NZST; 02:30 happens twice, the first is NZDT = 13:30Z on the 4th.
    expect(p('tomorrow 2:30am', z('Pacific/Auckland'), new Date('2026-04-04T04:00:00Z'))).toBe(
      '2026-04-04T13:30:00.000Z',
    );
  });
  it('an unknown zone is not understood, auto uses the browser zone', () => {
    expect(p('tomorrow', { timeZone: 'Nowhere/Land', firstDayOfWeek: 1 })).toBeNull();
    expect(p('tomorrow', { timeZone: 'auto', firstDayOfWeek: 1 })).not.toBeNull();
  });
});
