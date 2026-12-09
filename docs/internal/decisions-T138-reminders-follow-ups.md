# T138 decisions (LAUN-366): reminders and snooze follow-ups

Web only. No server change, no migration, no event, no MCP tool. All T86 rules
stay: reminder routes are own rows, agents `403`, a hidden item is `404`, no event.

## Built

1. **Typed times (ticket item 1).** `web/src/lib/naturalTime.ts`
   (`parseNaturalTime(text, now, {timeZone, firstDayOfWeek})`) turns a phrase into
   a time. Words: `in 2 hours` / `in an hour` / `in 90 min` / `in 2 days` / `in 1 week`,
   `today`, `tonight` (20:00), `tomorrow`, a weekday (`monday`, `next monday`, `on fri`;
   always strictly after today), `next week` (the person's first day of the week),
   a bare clock time (today if ahead, else tomorrow). A clock is `9`, `9am`, `5:30pm`,
   `14:00`, `noon`, `midnight`; no clock means 9:00. A result that is not after
   `now` is refused. The server never sees the phrase: it gets the ISO value and
   keeps its limits (after now, 180 days for a snooze, 366 for a reminder).
2. **Zone.** The wall time is read in the `timeZone` account preference (`auto` is
   the browser's zone; an unknown name parses nothing). Relative phrases are plain
   durations. Wall times keep their hour across daylight saving changes. A time in a spring-forward gap moves ahead (NY 2:30 becomes 3:30); in a fall-back overlap the first occurrence is taken (tested in New York, London and Auckland).
   The clock is a parameter, so tests inject it.
3. **Where.** The "Pick a date and time" dialog of `TimeMenu` (used by the inbox
   snooze and by Remind me) has a "Type a time" box with a live preview. A typed
   phrase wins while it was the last box edited (editing the date box later makes the
   date box win); Enter in the box submits; the check runs again at the press of Set
   against that moment's clock; a `maxDays` prop (180 snooze, 366 reminder) shows
   "Too far ahead" and disables Set; English only.
6. **Cap message.** A 400 "at most 200 pending reminders" on Remind me shows "You have
   200 reminders; cancel one first." A document row reads the full document (no lighter
   read exists) with a 60 s stale time.
4. **Document control (item 3).** Remind me on the document page (`RemindMe` with
   `type="document"`).
5. **Pending list (item 3).** `/:org/reminders` and a sidebar entry: the caller's
   `GET /reminders` rows, soonest first, each with the item's title (read as the
   viewer, plain text), a link and Cancel. The list has no titles on the wire, so
   each row reads its own item; an item that fails to load shows "Not available".

## Not built

- (5) A refetch on other devices when a read row is snoozed: the stream sends no
  hint for that change (a read row is not in the unread count), so it needs a server
  signal. Left for a later ticket.
- (2) Email and push for reminders (T86 #13 stands).
- (4) Reminders on initiatives (a new target kind: server, migration, MCP).
