# Decisions T87: Pulse, a feed of project updates and a summary in the inbox (LAUN-296)

Status: built. Migration 0192. Reads T30 (project updates), T13 (notifications),
T20 (team access), T48 (reactions), T73 (project follow).

The orchestrator decided every open choice below (the owner was not asked).

## Feed

1. **No new table for the feed.** Pulse is computed from `project_updates`
   (T30). `GET /pulse?tab=for_me|popular|recent` (default `for_me`), keyset
   pages. An item is the update (author, health, body, reactions) plus
   `project {id, name}`. Read scope, `refuseAgents` (an agent token is `403`).
2. **Tabs.**
   - `recent`: every update of a project the caller sees, newest first.
   - `for_me`: updates of projects the caller LEADS or FOLLOWS (any follow row,
     T73), newest first. "Projects I am in" is NOT built: project members do not
     exist (LAUN-357). Own updates are in the feed (the person may want to see the post).
   - `popular`: updates created in the last 30 days with at least one reaction,
     most reactions first, then newest. Comments are not a signal: an update has
     no comments (T48 gives reactions only).
3. **Team access (T20 #36).** Only updates of projects the caller sees: a project
   with no team, or one of whose teams the caller sees. A hidden project is
   absent, never named. Every query carries a `-- scope:` tag; the route has a
   rule in `internal/api/teamrules.go` and a Test B sample.
4. **Initiative updates** join later (LAUN-272): not built.

## Settings

5. **Org default.** `orgs.pulse_default_cadence` (`never|weekdays|mondays`,
   default `never`: opt in, so nobody gets mail or inbox rows by surprise).
   `weekdays` is a daily summary Monday to Friday; `mondays` is a weekly one.
   An admin sets it with `PUT /pulse/default` (admin scope, `refuseAgents`,
   `s.idem`); it emits `org.updated` with `changes: ["pulseCadence"]`.
6. **Own settings.** Table `pulse_preferences` (`org_id`, `user_id`,
   `cadence` nullable: null follows the org default, `sidebar`
   `always|badge|never` default `always`, `seen_at`). A private per-user row: no
   event, a composite FK to `org_members` with `ON DELETE CASCADE`.
   `GET|PUT /me/pulse` (humans only; `refuseAgents`). A new table, not columns
   of `user_preferences`, so this change does not collide with LAUN-297.
7. **Sidebar.** `always`: the entry shows. `badge`: it shows only when the
   unseen count is above 0, with the count. `never`: it does not show (the page
   still works by URL). Unseen = updates of the `for_me` set by other people,
   created after `seen_at` (no row or null: the last 7 days). `POST /me/pulse/seen`
   (204) sets `seen_at = now()`; the Pulse page calls it on open. `GET /me/pulse`
   returns the unseen count.

## Summary job and delivery

8. **Job.** `Service.RunPulseJob(ctx, now)`: boot run, then hourly, with the
   clock injected (tests pass `now`). Due time: 08:00 wall clock in the org
   `time_zone` on Monday to Friday (a fixed hour; no setting; DST as T30 #1:
   `time.Date` picks the instant). Per org, one transaction under the org row
   lock: if the latest due time `D <= now` is after `orgs.pulse_last_due_at`,
   store `D` and emit `pulse.due`. The first run for an org (null) stores `D`
   and emits nothing (never for the past). Only the latest due time is handled
   after a long stop. A restart, a second instance or a repeated run emits once
   per `D`.
9. **Event `pulse.due`.** Entity type `org`, org scope, no actor, payload
   `dueAt`, `dailySince` (the previous weekday due time) and, on a Monday,
   `weeklySince` (7 days earlier by wall clock). Times only; no id of a person
   or a project. It is the last statement of the transaction.
10. **Consumer.** The notify consumer reads `pulse.due` (no write path imports
    `internal/notify`). For each active human member whose effective cadence
    (own override, else org default) is `weekdays` (every event, window from
    `dailySince`) or `mondays` (only an event with `weeklySince`), it counts the
    updates in the window from projects the person leads or follows with the
    `updates` choice on (T73), by other people, in projects the person sees. No
    updates: no notification. Else one row, kind `pulse_summary`, no issue and
    no project, `data` = counts and the window (`updates`, `projects`, `since`,
    `until`), dedupe key `pulse:<user>:<unix due>`: one summary per person per
    period, also on replay. Agents and deactivated users get nothing.
11. **Setting event `pulse_summary`** in `notification_settings`: email OFF,
    inbox on, push off by default (like `project_follow`); global level only, a
    team PUT naming it is `400`. A chat service never gets it (like T73 #11).
12. **Inbox.** The row says "Pulse: N project updates from M projects" and links
    to `/pulse`. It names no project and no text, so there is nothing to hide
    later (the count was made with the person's access at the due time).
13. **Email.** One mail per summary through the sender: a fixed sentence with the
    two counts and links (Pulse page, settings), the same unsubscribe token
    and headers, the settings read again at send time, the rate cap applies.
    Never a project name, update text or address.

## Web

15. Page `/:org/pulse` (tabs in the address, "Load more" paging, body as plain
    text, the reaction bar of T48). Opening it calls `POST /me/pulse/seen`. The
    sidebar entry follows `sidebar` (a `badge` entry also stays while the page is
    open; a refused read, as for an agent token, hides it). The settings are on
    Settings, Notifications, under "Pulse" (own cadence, sidebar, and for an
    admin the org default). The inbox row reads "N project updates today from M
    projects" and leads to Pulse. `project_update.created`, reactions and
    `org.updated` refresh the feed, the badge and the settings.
16. Team rules: `GET /pulse` is a list rule with a Test B sample; `GET|PUT
    /me/pulse` are own rules; `POST /me/pulse/seen` is a none rule (one
    timestamp of the caller, no team data); `PUT /pulse/default` is admin.

## Migration

14. Migration `0192` (first 0072, then 0137; develop's head was 0191 when
    !303 and !317 merged under their own numbers 0191 and 0177). It adds ONLY
    `pulse_summary` to `notifications_kind_check` and
    `notification_settings_event_check`, written from the LIVE constraint (a DO
    block that reads `pg_get_constraintdef` and rewrites it only when the word is
    missing), so every kind develop already carries stays (`reminder`,
    `project_follow`, `change_request`); this MR adds none of them.
    `notifications_one_target` is 0177's expression (a `reminder` names exactly
    one of issue, project, document; every other kind has no `document_id`) plus
    `OR (kind = 'pulse_summary' AND issue_id IS NULL AND project_id IS NULL AND
    document_id IS NULL)`. `notifications_kind_target` is 0177's and is kept (a
    `pulse_summary` has no project, and it is not a project kind, so the check
    holds). The down takes out only what the up added: `pulse_summary` from the
    two lists (from the live constraints) and the extra `one_target` branch, and
    deletes only `pulse_summary` rows. A LATER migration that rewrites these
    constraints MUST keep `reminder` and `pulse_summary`.
    `TestNotifications_EveryKindIsAccepted` inserts a row of every kind (a
    reminder with only a document, and a pulse_summary) and fails if one is
    refused.
15. **`notification_emails_one_target` is DROPPED, not rewritten.** The table has
    no `kind` column, so no CHECK can say "a target, unless the mail is for a
    pulse_summary". Integrity is weaker: a mail row with no target is now
    possible. It is made only by the consumer, from a `notifications` row whose
    own CHECK still decides the targets, and `notification_id` is a foreign key
    with a unique index. The down deletes the target-less rows and puts 0191's
    check back.

## Web

16. Page `/:org/pulse` (tabs in the address, "Load more" paging, body as plain
    text, the reaction bar of T48). Opening it calls `POST /me/pulse/seen`, and
    again each time the feed is read again, so an update that arrives while the
    page is open does not leave the badge on; the settings are read again after
    the mark (a deep link or an empty cache would otherwise keep the old count).
    An empty For me tab links to Recent. The sidebar entry follows `sidebar` (a
    `badge` entry also stays while the page is open; a refused read, as for an
    agent token, hides it). The settings are on Settings, Notifications, under
    "Pulse". The inbox row says "N project updates since the last summary from
    M projects" (a Monday summary covers the weekend; the weekly one says "this
    week") and leads to Pulse.
17. Team rules: `GET /pulse` is a list rule with a Test B sample; `GET|PUT
    /me/pulse` are own rules; `POST /me/pulse/seen` is a none rule; `PUT
    /pulse/default` is admin.

## Two sets of "follows" (decided: documented, not unified)

18. The For me tab shows updates of projects the person leads or follows with ANY
    follow row. The summary counts updates of projects the person leads or
    follows with the `updates` choice ON (T73), because that choice says "do not
    tell me of updates". The settings text says so. Popular counts reactions made
    in the last 30 days on updates made in the last 30 days.

## Known limits and not built

- Initiative updates (LAUN-272) and "projects I am in" (LAUN-357).
- The due hour (08:00) and the days are fixed.
- A change of org time zone can move one due time; the stored instant keeps it once.
- The summary counts only; it holds no update text.
- Access lost between the due time and the send: the counts were made with the
  person's access at the due time and the mail holds counts and links only, so it
  can state a count of projects the person can no longer see. Accepted (no name,
  no text). A later send-time recount is not built.
