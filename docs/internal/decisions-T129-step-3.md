# T129 step 3 decisions (LAUN-402): digest and quiet hours, follow-ups of follow-ups

An addendum to `decisions-T97-email-digest-quiet-hours.md` and `decisions-T129.md`.
Migration 0211. LAUN-293 (snooze), LAUN-277 (project follows), LAUN-296 (pulse)
and LAUN-297 (preferences) are on `develop` now, so the items T129 left open
for them are built here, except the two that need a product decision.

## Built

1. **Snoozed rows (T97 #24).** A digest (and a quiet-held row, which also goes
   out as a digest) skips an inbox row whose `snoozed_until` is in the future.
   Skip reason `snoozed` (new value of the `notification_emails_skip_reason_check`
   list; migration 0211 keeps every earlier word, `read` included). The row is
   not mailed later: when the snooze ends the inbox row comes back on top (T86),
   and a mail made days ago would be stale. An email-only row is never snoozed.
   Reminder mail: reminders make no outbox row (T86 #13), so there is nothing
   to hold; that part of the ticket needs no code.
2. **`project_follow` in the digest (T97 #26).** `digestKind` includes it. The
   digest path checks the project (exists, not archived, still visible) and, for
   a follow of an issue event, the issue (exists, not archived, team still
   visible): `access_removed` or `disabled` as for the other kinds. The email
   switch resolves with the global level (a project follow has no team level,
   T73). The item shows the project name, the issue IDENTIFIER when there is
   one, and the fixed sentence of the single mail (`followSentence`): never an
   issue title or text. Section "Updates". Rows of the same project, issue and
   `what` fold into one item with a count ("3 updates"). The unsubscribe token
   target is `{project_follow}`, as in the single mail.
3. **Time zone default (T97 #2).** A schedule with no stored zone reads the
   person's `user_preferences.time_zone` (T115) when it is an IANA name; `auto`
   (the browser's zone, which the server never sees) gives none. A stored zone
   always wins. The sender, push, personal webhooks and the settings save use
   one helper (`withPreferredZone`). The save asks for a zone only when neither
   the request, the stored value nor the preference gives one. Nothing is
   copied into the schedule row, so a later change of the preference moves the
   digest hour with it. If the preference later becomes `auto`, the schedule has
   no zone and the sender decides "send now" (fail open, like a bad zone).
   Migration 0211 drops `notification_user_settings_zone_needed_check`; the down
   migration fills a missing zone from the preference (or `UTC`) before it adds
   the check again. The web already sends the device zone with the first save
   and needs no change.
   **`auto` is refused while a schedule relies on the preference.** `PUT
   /me/preferences` with `timeZone: "auto"` is `400 validation_failed` (fixed
   words, no values) while any of the person's notification schedules has a
   digest or a quiet window and NO stored zone (`HasZonelessSchedule`). Reason:
   with no zone the sender fails open and quiet hours would stop without notice.
   Refusing was chosen over freezing the zone into the row because it changes no
   stored data and keeps "follow my preference" true. Another named zone is
   allowed. A changed named zone does not re-release rows already held (they
   keep their old `next_attempt_at`) until the person saves the notification
   schedule; held rows are short-lived (24 hour TTL), so this was documented
   and not fixed.
4. **The single-mail path does not skip snoozed rows.** Only the digest path
   does. Hourly and daily mode and quiet holds make every digest kind a digest
   row; the kinds that take the single-mail path (`pulse_summary`, kinds the
   digest does not render) are mailed as before. This is intended: snooze is an
   inbox feature (T86) and those rows are rare.

## Not built, and why

- **`pulse_summary` routing.** Unchanged from T97 #26: it is held by quiet hours
  and sent as its own single mail (a weekly summary is not a per-item line).
  A digest section for it needs a product decision.
- **A per-team or per-event digest choice** and **a digest for chat services.**
  Product decisions (T129, "Not built"); they stay their own tickets.
