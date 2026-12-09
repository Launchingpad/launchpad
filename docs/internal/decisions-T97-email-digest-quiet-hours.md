# T97 decisions (LAUN-295): email digest and quiet hours

An addendum to `decisions-T13-notifications.md` (#2 and #41 reserved the room:
`delivery`, `digest_hour`, `time_zone`, `batch_id`, a "not before" check in
the sender). This note lists every call. Migration 0185 (first written as
0082, renumbered after develop reached 0184). The wire shapes are in `server/api/openapi.yaml`.

Nothing here weakens a T13 rule: the inbox row is made as before, the
one-click unsubscribe works as before, agents get nothing, and the sender
logs counts and fixed words only.

## Settings

1. **Three delivery modes.** `immediate` (today), `hourly`, `daily`. The
   column `notification_user_settings.delivery` (already `NOT NULL DEFAULT
   'immediate'`) gets its CHECK widened. The setting is per person and org
   (the row's key), like `emailEnabled`. It changes EMAIL only: push, personal
   webhooks and chat services are not batched.
2. **Time zone.** `notification_user_settings.time_zone`, an IANA name
   (`Europe/London`), validated with `time.LoadLocation` (the tzdata package is
   linked, so a slim image validates too). It is REQUIRED (`400
   validation_failed`) when the mode is not `immediate` or a quiet window is
   set; the database CHECK says the same. There is no silent UTC fallback: a
   digest at "8 o'clock" in the wrong zone is worse than a refusal. The web
   page fills it from the browser. Interaction with LAUN-297 (T65, not
   merged): that ticket keeps display preferences on `user_preferences`
   (install-wide) and has no time zone. If a later ticket adds a personal
   zone there, it can become the default here; this ticket does not depend on
   it.
3. **Digest hour.** `digest_hour` 0 to 23, local hour, required for `daily`,
   kept (and ignored) for the other modes so switching back loses nothing.
4. **Quiet hours.** Three columns: `quiet_start` and `quiet_end` (minutes after
   local midnight, 0 to 1439, both set or both NULL, never equal) and
   `quiet_days` (bitmask, bit 0 = Sunday ... bit 6 = Saturday, 1 to 127,
   default 127). "Per day of week" is the set of days the window STARTS on: the
   window `22:00` to `07:00` on Friday runs Friday 22:00 to Saturday 07:00. An
   end that is not after the start crosses midnight. Same times for every
   chosen day (one window per day of week would be seven pairs; the common ask
   is one window and a set of days, and a second pair can be added later with
   no break). The API shape is `quietHours: {start: "22:00", end: "07:00",
   days: [0..6]}` or `null`.
5. **Where the settings are.** `GET` and `PUT /me/notification-settings` get
   `delivery`, `digestHour`, `timeZone` and `quietHours` (no new route, so no
   `router.go`, `teamrules.go` or scope change: the route keeps `write`,
   `refuseAgents`, `s.idem`). An absent field is left, `null` resets (mode
   `immediate`, no hour, no zone, no window). The merged result is validated as
   a whole (mode and hour and zone together). No event (a per-person private
   row, T13 #2).
6. **A change releases held rows.** A PUT that touches any of the four makes
   the person's held rows due again at once (a future `next_attempt_at` of
   rows with no attempt moves to now, for mail, push and personal webhooks).
   `hold_until` STAYS on a released mail row: it is the mark "this row was
   held", so in immediate mode the released rows go out as ONE digest and not
   one mail per issue under the 30 an hour cap (#10). In hourly or daily mode
   the slot decides again with the new setting. A hold is written with a guard
   on the hold the sender read (`hold_until IS NOT DISTINCT FROM` the old
   value), so a hold from a decision made just before a PUT never overwrites a
   release. (The claim also holds the row locks of the rows it read, and the
   release waits for them; the guard is the second line.)

## When mail goes out (the sender)

7. **The decision is a pure function of the settings, the clock and the row's
   creation time.** `Schedule.Decide(now, createdAt, held)` answers
   `immediate`, `digest` or `hold until T`. It is recomputed on every pass
   from the rows as they are now (like the preference re-check, T13 #21), so a
   change of setting needs no migration of pending rows. All times come from
   the injected clock; tests use a table of zones, DST days and midnight
   windows.
8. **Slots.** `hourly`: the start of each LOCAL hour. `daily`: `digest_hour:00`
   local. A row made before the latest slot that has passed is due; a row made
   after it waits for the next slot. Slots are built with `time.Date` on the
   local calendar day, so a day with a skipped hour (spring forward) sends at
   the next valid time and a repeated hour (fall back) sends once. Half-hour
   zones work because hourly follows the local clock.
9. **Quiet wins over a slot.** In a quiet window every row is held until the
   window ends, whatever the mode. A digest that falls inside a window goes
   when it ends. Rows already `sending` are not recalled.
10. **Rows made held go out as one digest.** A person in `immediate` mode whose
    rows were held by quiet hours gets ONE digest mail when the window ends,
    not one mail per issue (the 30 mail per hour cap would drop the rest). The
    same holds for rows released by a settings change (#6). Changes are
    collapsed (#14a). Ordinary immediate mail (not held) is unchanged: quiet window of 2
    minutes, groups per issue.
11. **Holding is `next_attempt_at` plus `hold_until`.** The list query already
    reads only `next_attempt_at <= now`, so a held row costs nothing per pass
    (it cannot crowd out the 1000 rows of the other people). `hold_until`
    (migration 0185) exists only for the expiry: a row expires 24 hours after
    the LATER of its creation and its hold end (T13 #20 said 24 hours after
    creation, which would drop every daily digest row). A retry after a failed
    send is due by the T13 schedule as before.
12. **Mail not ready.** Unchanged (T13 #21): the pass returns before the claim,
    nothing is held or attempted, rows expire at 24 hours.
13. **Never twice.** The claim sets `sending` and the batch id in one
    transaction under the sender lock (`devops:notify-send`); the result is
    recorded in one statement for all rows of the mail. A crash between the
    SMTP accept and the record can send one digest twice (at-least-once, as
    T13 #19); both copies carry the same `Message-ID` (the batch id). A digest keeps the
    batch id only when EVERY row has the same one (a pure retry of the same
    mail); if rows joined since a failed attempt it is a different mail and gets
    a new batch id and `Message-ID`. The tests run a pass twice, and two
    senders at once, and count one mail.
14a. **Collapse.** The changes of ONE kind on ONE issue (or one project
    reminder) are one item with a count: "10 new comments", "You were mentioned
    3 times", "Assigned to you 2 times", "State changed 3 times: Todo to Done"
    (first state to last). The subject and "N more" count changes (rows), not
    items.
14. **Size.** One digest takes at most 200 due rows and lists at most 50
    items AFTER the collapse. The cut is by section priority ("Needs your
    attention" first, then "Conversations", then "Updates"), so a lower section
    never pushes a mention or an assignment into the "And N more updates" line;
    the rest of the 200 are marked sent and counted in that one line. Rows beyond 200 stay due and form the
    next digest (the rate cap bounds the count).
15. **Empty digests are never sent.** After the per-row checks (below) nothing
    left: no mail, rows are skipped with their reasons.
16. **Per-row checks at send time** (the same as T13 #21 and T20 #63): the
    recipient is active, a human, a member, proven, with an address; the issue
    or project exists and is not archived; the recipient still sees its team
    or project (`access_removed`); the email preference still resolves `on`
    (`disabled`). New: an inbox row that is read or archived is skipped with
    reason `read` (the person already saw it); an email-only row is never
    "read". The `read` check applies to digest rows, and to rows held by quiet
    hours (they all go out as a digest, #10); ordinary immediate mail is
    unchanged. `read` is a new value of the skip reason CHECK.
17. **Rate cap.** A digest is ONE mail for the cap (T13 #23): at most 24 hourly
    digests a day sit under 30 an hour. Over the cap: `rate_cap`, and the
    "not emailed" line is reported in the next mail as before.

## What a digest holds (privacy)

18. **Same data class as the immediate mail, no more.** Per item: the
    identifier, the issue title (cut at 100), the actor's display name, the
    state names of a state change, a fixed sentence per kind and a link; for a
    project reminder the project name. NEVER a comment or description
    excerpt, even when `includeExcerpt` is on (a digest of many items is a
    bigger leak than one mail; the setting still applies to immediate mail).
    No address, no token, no body in any log, row or event. No tracking pixel.
19. **Grouped by urgency**, three sections in a fixed order: "Needs your
    attention" (mention, assigned, project update due), "Conversations"
    (comment), "Updates" (state change, new issue, any kind added later).
    Items in a section are oldest first. The subject is fixed: `Your Launchpad
    digest: N updates` (N = the listed and counted items; singular for 1).
    Text and HTML are built like the project reminder (plain, escaped, one
    template of strings), pinned by golden files.
20. **Unsubscribe.** The link says "Stop these kinds of email" and the footer
    says it turns off email only for the kinds listed; the settings page lists
    the events whose email is now off (a line under Email delivery). One token per digest mail; its `targets` are the distinct
    `{event, teamId}` of the included items (the level rule of T13 #25: `team`
    when the value came from a team row, else `global`). The link and
    `List-Unsubscribe` headers are as before and turn email off for exactly
    those events. They do NOT change the mode or the quiet hours (a person
    changes those on the settings page). The footer links to the settings
    page and says why the mail is a digest.

26. **Kinds the digest does not render.** The digest path takes only the kinds
    it renders (assigned, mention, comment, state_change, new_issue,
    project_update_due), chosen by KIND, not by which id is set. Any other kind
    (for example LAUN-296 `pulse_summary` with no issue and no project, or
    LAUN-277 `project_follow`) is held by quiet hours like every row, and
    otherwise takes the single-mail path: hourly and daily mode never hold or
    digest it, and a quiet-held one goes out single after the window. This
    ticket never skips such a row as `disabled` in the digest path. What 296
    and 277 must do: render their own single mail in `sendGroup` (a group with
    no issue and no project, or both a project and an issue, is theirs), and, if
    they want their kind in the digest, add it to `digestKind` and to the digest
    builder with a section.
27. **Bad zone.** The sender loads each person's zone once per pass. A stored
    zone that does not load decides as "send now" (fail open) and is counted
    in the sender log as `bad_zone` (a number, no name).

## Push, personal webhooks, chat, the inbox

21. **Quiet hours also hold push and personal webhooks.** The sender checks the
    window just before the send (after the checks that skip, such as `read`)
    and defers the row to the window end: `next_attempt_at` moves, the row
    stays `pending`, no attempt is counted. The 24 hour TTL of those rows is
    unchanged: a push held longer than that is dropped, which is right for a
    wake. Digest mode does NOT affect them (a push is a wake, a webhook is
    immediate by design).
22. **Chat services (T36) are not held.** They are a shared team channel, not a
    person's attention.
23. **The inbox always keeps the row.** The consumer is not changed. Quiet
    hours and digests change delivery, never what the inbox shows.

## Interaction with other work

24. **LAUN-293 (T86, snooze and reminders, not merged).** Snooze moves an
    inbox row back to the top later and sends no mail (T86 #6, #13). A
    snoozed row is unread, so a digest could still list it; a follow-up can
    skip snoozed rows once that column exists. Reminders make no outbox row,
    so no digest holds them. This ticket does not read or write 293's columns.
25. **LAUN-297 (T65).** See #2. This ticket edits no `user_preferences`
    column.
26. **Other open tickets** that add notification kinds fall into the last
    digest section and show a generic fixed line until they get their own.

## Web

27. Settings > Notifications gets a "Delivery" section: mode, hour (daily),
    time zone (a text field with the browser zone as the suggestion and a
    list of common zones), and a "Quiet hours" section: on/off, start, end,
    days. Saves on change with the page's error handling. The section shows a
    note when `mail.available` is false (as the master switch does). A
    "What's new" entry announces it. Every control uses the existing tokens
    (all three themes).

## Not built

- A second window per day, or a window that differs per day.
- Digest for chat services, push or personal webhooks.
- A per-team digest mode.
- The personal time zone as the default (waits for T65 to merge).
- An MCP tool for these settings (the settings tools do not exist).
