// Quick times for snooze and reminders (LAUN-293, decisions-T86 #2). The server takes a time only; the choices
// and the date box live here, in the browser's zone. Free text such as "tomorrow 9am" is read by
// `naturalTime.ts` (LAUN-366), in the person's time zone preference.

export interface TimeChoice {
  id: 'later' | 'tomorrow' | 'monday';
  label: string;
  at: Date;
}

function atNine(d: Date, addDays: number): Date {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() + addDays, 9, 0, 0, 0);
}

/** Later today (3 hours; only before 17:00, so it stays the same day), tomorrow 9:00, next Monday 9:00 (strictly after today). */
export function timeChoices(now: Date): TimeChoice[] {
  const toMonday = (8 - now.getDay()) % 7 || 7; // Sunday 0 -> 1, Monday 1 -> 7, Saturday 6 -> 2
  return [
    ...(now.getHours() < 17
      ? [{ id: 'later' as const, label: 'In 3 hours', at: new Date(now.getTime() + 3 * 3600_000) }]
      : []),
    { id: 'tomorrow', label: 'Tomorrow, 9:00', at: atNine(now, 1) },
    { id: 'monday', label: 'Next Monday, 9:00', at: atNine(now, toMonday) },
  ];
}

const pad = (n: number) => String(n).padStart(2, '0');

/** The value of an `<input type="datetime-local">` for a date, in the browser's zone. */
export function toLocalInput(d: Date): string {
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** The time of a datetime-local value as an ISO string, or null when it is empty, invalid or not after `now`. */
export function fromLocalInput(v: string, now: Date): string | null {
  if (!v) return null;
  const d = new Date(v);
  if (Number.isNaN(d.getTime()) || d.getTime() <= now.getTime()) return null;
  return d.toISOString();
}
