# T129 decisions (LAUN-379): follow-ups of the email digest and quiet hours

An addendum to `decisions-T97-email-digest-quiet-hours.md`. Migration 0186
(first written as 0127, renumbered after develop reached 0184). This change is stacked on the branch of
LAUN-295 (`claude/laun-295-notification-email-digest-and-quiet-hour`), because
`develop` has no digest code. It must merge after LAUN-295.

## Built: a second quiet window (item 4 of the ticket)

1. **Two windows, not seven.** T97 #4 reserved "a second pair". Migration 0186
   adds `quiet2_start`, `quiet2_end`, `quiet2_days` to
   `notification_user_settings`, the same shape and checks as the first
   window. "Different times per day" is two windows with different weekday
   sets (weeknights and the weekend). A general per-day table was not chosen:
   it needs a new table and a bigger page for a rare need.
2. **Overlap and touch.** A window belongs to the day it starts on (T97 #4).
   When two windows hold `now`, the end is the later one. When the end of one
   window falls inside the other (or touches it), the quiet time runs to the end
   of the whole run (a bounded loop), so a held row is not woken only to be
   held again.
3. **The second needs the first.** `quietHours2` without `quietHours` is
   `400 validation_failed` (and a database CHECK). Removing `quietHours`
   (null) removes the second window too. `quietHours2: null` removes only the
   second.
4. **Wire.** `GET` and `PUT /me/notification-settings` get `quietHours2` (same
   `NotificationQuietHours` shape; absent leaves it, null removes it). No new
   route, so `router.go` and `teamrules.go` do not change. Any change to it
   releases held rows like the other schedule fields (T97 #6). No event.
5. **Everything that asks "is it quiet" uses `QuietEnds`** (mail, push,
   personal webhooks), so both windows apply to all three with no further
   change. Chat services are still not held (T97 #22).
6. **Web.** Under Quiet hours: a switch "Add a second window" with its own
   times and days. Default when switched on: Friday and Saturday nights,
   23:00 to 09:00. A "What's new" entry.

## Not built, and why

- **(1) Snoozed rows, reminder mail.** Needs the snooze columns of LAUN-293
  (migration 0071, open MR). Nothing to read on this base.
- **(2) `pulse_summary` and `project_follow` routing.** Needs the kinds of
  LAUN-296 and LAUN-277 (open MRs; both also add a `project_follows` table with
  different migration numbers 0063 and 0095, so they cannot be merged together
  yet). T97 #26 already holds these kinds by quiet hours and sends them as a
  single mail; the follow-up is to add `project_follow` to `digestKind` and the
  digest builder once that kind exists.
- **(3) Default time zone from the personal preference.** Needs LAUN-297
  (open MR).
- **(5) Per-team or per-event digest choice** and **(6) digest for chat
  services.** Not done in this change: each is a new product decision (a
  setting per team or event on top of T13 #25 levels; a batching sender for
  shared channels that T97 #22 left unheld on purpose). They should be their
  own tickets.
