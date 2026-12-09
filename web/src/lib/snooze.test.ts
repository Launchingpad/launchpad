import { describe, expect, it } from 'vitest';
import { fromLocalInput, timeChoices, toLocalInput } from './snooze';

// Dates are built in the local zone, so the tests hold in any zone.
const at = (y: number, m: number, d: number, h = 0, min = 0) => new Date(y, m - 1, d, h, min);

describe('timeChoices', () => {
  it('later today is 3 hours ahead, tomorrow is 9:00 the next day', () => {
    const now = at(2026, 11, 19, 21, 30); // a Thursday
    // After 17:00 there is no "In 3 hours" (it would be after midnight).
    expect(timeChoices(now).map((c) => c.id)).toEqual(['tomorrow', 'monday']);
    expect(timeChoices(now)[0]!.at).toEqual(at(2026, 11, 20, 9, 0));
    const noon = at(2026, 11, 19, 12, 0);
    const [later, tomorrow] = timeChoices(noon);
    expect(later!.label).toBe('In 3 hours');
    expect(later!.at.getTime() - noon.getTime()).toBe(3 * 3600_000);
    expect(tomorrow!.at).toEqual(at(2026, 11, 20, 9, 0));
    expect(timeChoices(at(2026, 11, 19, 16, 59))[0]!.id).toBe('later');
    expect(timeChoices(at(2026, 11, 19, 17, 0))[0]!.id).toBe('tomorrow');
  });

  it('tomorrow and Monday stay at 9:00 across daylight saving changes', () => {
    const was = process.env.TZ;
    process.env.TZ = 'America/New_York'; // changes: 2026-03-08 (forward) and 2026-11-01 (back)
    try {
      for (const now of [at(2026, 3, 7, 20), at(2026, 3, 8, 12), at(2026, 10, 31, 20), at(2026, 11, 1, 12)]) {
        for (const c of timeChoices(now).filter((x) => x.id !== 'later')) {
          expect(c.at.getHours()).toBe(9);
          expect(c.at.getMinutes()).toBe(0);
          expect(c.at.getTime()).toBeGreaterThan(now.getTime());
        }
      }
      const fwd = timeChoices(at(2026, 3, 7, 20))[0]!.at; // the night the clock goes forward
      expect([fwd.getMonth(), fwd.getDate()]).toEqual([2, 8]);
      const back = timeChoices(at(2026, 10, 31, 20))[0]!.at;
      expect([back.getMonth(), back.getDate()]).toEqual([10, 1]);
    } finally {
      if (was === undefined) delete process.env.TZ;
      else process.env.TZ = was;
    }
  });

  it('next Monday is always after today, at 9:00', () => {
    const monday = (now: Date) => timeChoices(now)[2]!.at;
    expect(monday(at(2026, 11, 19, 10))).toEqual(at(2026, 11, 23, 9)); // Thursday
    expect(monday(at(2026, 11, 22, 10))).toEqual(at(2026, 11, 23, 9)); // Sunday
    expect(monday(at(2026, 11, 23, 10))).toEqual(at(2026, 11, 30, 9)); // Monday: the next one
    expect(monday(at(2026, 11, 28, 10))).toEqual(at(2026, 11, 30, 9)); // Saturday
  });

  it('crosses a month end', () => {
    expect(timeChoices(at(2026, 12, 31, 8))[1]!.at).toEqual(at(2027, 1, 1, 9));
  });
});

describe('local input values', () => {
  it('round-trips a date-time box value', () => {
    const d = at(2026, 11, 20, 9, 5);
    expect(toLocalInput(d)).toBe('2026-11-20T09:05');
    expect(fromLocalInput('2026-11-20T09:05', at(2026, 11, 19))).toBe(d.toISOString());
  });

  it('refuses an empty value, a bad value and a time that is not after now', () => {
    const now = at(2026, 11, 20, 9, 5);
    expect(fromLocalInput('', now)).toBeNull();
    expect(fromLocalInput('nope', now)).toBeNull();
    expect(fromLocalInput('2026-11-20T09:05', now)).toBeNull();
    expect(fromLocalInput('2026-11-20T09:06', now)).not.toBeNull();
  });
});
