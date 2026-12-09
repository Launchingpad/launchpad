# T86 decisions (LAUN-293): inbox snooze, reminders, delete read rows

This note is an addendum to T13 (notifications). It lists the judgment calls.
The wire shapes are in `server/api/openapi.yaml`. T13 rules still hold: a
notification is a private row of its recipient, no write path imports
`internal/notify`, agents get nothing (`refuseAgents`), and a notification
holds ids only.

Migration number: **0177** (first 0071, then 0136, renumbered above
`develop`'s head 0176). LAUN-277's `project_follows` (open MR, number 0135 on
its branch) adds the `project_follow` kind. Its CHECK lists have no `reminder`
kind. Whichever of the two merges second must carry the other's kinds in its
CHECK lists: check them in #17 again when either one merges.

## Snooze

1. **A column, not a table.** `notifications.snoozed_until timestamptz NULL`.
   A snoozed row is hidden until the time. It is hidden from the list (the
   default and `state=unread`), the unread count, the stream and `read-all`
   and `delete-read`. `GET /notifications?snoozed=true` lists the snoozed
   rows instead (a "show snoozed" option). `snoozed=true` and `archived=true`
   together is `400`.
2. **How to snooze.** `PATCH /notifications/{id}` takes `snoozedUntil`: an
   RFC 3339 time, or `null` to wake the row now. The time must be after now
   and at most 180 days ahead (else `400`). The server takes a time only.
   The quick choices ("later today", "tomorrow 9am", "next Monday") and the
   free text are the web's job: it turns them into a time in the browser's
   zone. Free text is not parsed on the server (no date-parsing library, no
   second source of truth for a zone).
3. **Archive wins.** Archiving a row clears its snooze at the same time. A row
   that is archived is never snoozed again until it is un-archived (a PATCH
   that names both `archived: true` and `snoozedUntil` is `400`).
4. **Return.** The job (see #11) returns a due row: `snoozed_until` becomes
   NULL, `read_at` becomes NULL (the unread mark), `created_at` becomes the job's
   `now` (so the row is at the top, and the keyset order needs no new column),
   and `inbox_seq` takes a new value (`SET inbox_seq = DEFAULT`, allowed on a
   `GENERATED ALWAYS` column), so the stream sends the row as a new one. The
   original time is gone on purpose: the row is news again. A due row that is
   archived (cannot happen through the API; a guard) only loses its snooze.
5. **Retention.** `PruneNotifications` never deletes a row that is snoozed (the
   cap in #2 is 180 days, the same as `AllRetention`, and the row would
   otherwise go before it returns).
6. **No email, no push on a return.** The row was delivered when it was made.

## Reminders

7. **Table `reminders`** (`id`, `org_id`, `user_id`, exactly one of `issue_id`,
   `project_id`, `document_id` (a CHECK), `remind_at`, `created_at`,
   `updated_at`). Composite `(org_id, x_id)` foreign keys, all `ON DELETE
   CASCADE`: the member who leaves, a deleted item and a deleted org take the
   reminder with them. Three partial unique indexes give ONE reminder per member
   and item. An index on `remind_at` serves the job. A reminder fires once and
   the row is deleted at delivery (so a fired reminder is not "set" any more;
   the person sets a new one). `document` is the only new target kind: an
   initiative does not exist yet ("later" in the ticket).
8. **Routes** (all own-rows, read or write scope, `refuseAgents`, no event):
   `GET /reminders` (the caller's pending reminders for items the caller can
   see; a hidden item is left out), `PUT /issues/{issue}/reminder`,
   `PUT /projects/{project}/reminder`, `PUT /documents/{document}/reminder`
   (body `{"remindAt": time}`; create or change; `Idempotency-Key` after the
   scope check; a hidden or other-org item is `404`, as a missing one), and
   `DELETE /reminders/{reminder}` (own row only; another user's, another org's
   or a missing id is `404`; `204`). The time must be after now and at most 366
   days ahead. At most 200 pending reminders per member and org (`400`), so
   `GET /reminders` has no cursor.
9. **Delivery.** A reminder makes ONE notification row: kind `reminder`, the
   target's id column, `actor_id` NULL, `data` `{reminderId, remindAt}` (ids
   and the time; no title, no text, no secret), `inbox` true, dedupe key
   `reminder:<reminder id>`. The reminder is deleted in the same transaction.
   A reminder ignores the notification settings and a mute: the person asked
   for it. The inbox row shows the item's title as it is now (a live join, as
   for the other kinds).
10. **Hidden at due time delivers nothing.** Just before delivery the job
    asks the T13 eligibility rule (`ListNotifyEligibleUsers`,
    `ListNotifyEligibleProjectUsers`, and for a document with no project
    `ListActiveHumanMembers`) whether the member is still active, human and
    sees the item's team or project. If not, the reminder is deleted and no row
    is made (the `access_removed` rule of T40 and T35). The inbox read paths
    also hide a `reminder` row whose item the member lost since.
    Document visibility is its project's rule; a document with no project is
    visible to every member.
11. **Job.** `notify.Service.DeliverDue(ctx, now)`: boot run, then every minute
    (`RunDueJob`, the clock is injected). Each reminder is its own transaction:
    `SELECT ... FOR UPDATE SKIP LOCKED` one due row, check, insert, delete.
    **Poison guard:** a reminder that fails does not stop the run. The job logs a
    count, adds the id to a skip list for this run, adds 1 to `reminders.attempts`
    and goes on. A reminder with 5 failed attempts is parked: the claim query
    skips it (the row stays, and the person can still change or cancel it).
    Several instances and a restart never deliver twice. The snooze return is
    two statements (a set of rows). After a delivery the job sends the NOTIFY
    wake-up for the org, so open streams react at once (a miss costs only the
    poll delay). The job logs counts only. The job lives in `internal/notify`
    (it makes notification rows, as the consumer does); `tracker` and the other
    write packages import nothing of it.
12. **No change-feed event.** A reminder and a snooze are per-user private
    rows: no `events.Emit` (T13, AGENTS.md). The web refetches after its own
    write; the stream and the count cover the other tabs.
13. **Email: not built.** The ticket says "optionally email". The outbox row
    needs a document column, a mail text, a rate-cap decision and a setting; the
    inbox row is the contract of this ticket. A later ticket can add `email`
    to the reminder. Push (T35) is not built for the same reason.

## Delete read rows

14. `POST /notifications/delete-read` takes `{"before": time}` (required, as
    `read-all`: a retry deletes the same rows). It hard-deletes the caller's
    rows that are read (`read_at` set), made at or before `before`, not
    snoozed, and visible to the caller (archived ones too), and answers
    `{"deleted": n}`. No event; the outbox rows go by `CASCADE`. It is beside
    archive in the web, behind a confirm step (it cannot be undone).

## Shapes and scope

15. **`InboxNotification`** gets `snoozedUntil` (nullable) and `document`
    (`{id, title}`, set only for a document reminder). `kind` gets `reminder`.
    The inbox queries now read `document_id`; every read and write query carries
    the document predicate (a document with a hidden project is hidden).
16. **Team access.** Reminder `PUT` routes are path rules (`issue`, `project`,
    `document`, a hidden item is `404`); the other routes are own rules.
    `-- scope:` tags: the reminder queries that run after the handler resolved
    the item with the caller's access are `resolved`; the list and the job
    queries are `team` or `system` as their predicates say.
17. **CHECK lists carry every kind.** `notifications_kind_check` is rewritten
    and holds the FULL list of every lower-numbered open migration: `assigned`,
    `state_change`, `comment`, `mention`, `new_issue`, `project_update_due`
    (0029), `change_request` (0059, LAUN-311), `project_follow` (0063,
    LAUN-277) and `reminder` (this one). I read the CHECK lists of every open
    branch with a migration: only 0059 and 0063 touch `notifications`. The
    branches named in the task for LAUN-295, LAUN-303 and LAUN-290 are not on
    `origin` yet, and LAUN-261 (0054) changes no notification table. If one of
    them lands first with a kind, add it to the list before this merges.
    `notifications_kind_target` and `notifications_one_target` (0063 shape) are
    rewritten to allow a `reminder` with exactly one of the three target ids.
    `notification_settings_event_check` and `notification_emails_one_target`
    are NOT touched: a reminder has no setting and no email row.
    The `down` deletes the `reminder` rows, then restores the lists as they are
    after 0063.
18. **Move (T46).** `reminders` is `ModeCopy` in `internal/move/registry.go`;
    `notifications` copies its new columns as it is.

## Web

19. The inbox row has a Snooze menu (quick choices and a date-time box), a
    "Snoozed" view toggle, and a "Delete read" action beside archive. The issue
    and project pages have a Remind me control (set, change, cancel). The web app
    has no document page, so document reminders are API-only for now (amended by T134: the document page exists, T122, and the inbox row links to it). "In 3
    hours" is offered only before 17:00; tomorrow and Monday are 9:00 in the
    browser's zone (a test covers the daylight saving changes).
    A `reminder` row reads "Reminder" and links to its item. The inbox files
    are also changed by the open T82 MR (LAUN-294): the changes here are small
    and additive, and the one that merges second resolves the conflict.

## Known limits

- The 200 cap (#8) counts reminders on items the member lost access to and can no
  longer see (`GET /reminders` leaves them out), so a member can hit the cap with
  fewer visible rows.
- Two devices: when device A snoozes a row that was already read, the unread
  count does not change, and the stream sends nothing for a snooze. Device B shows
  the row until its list is refetched (a mark-unread, a count change, an access
  event, a reconnect or a page load). Snoozing an unread row changes the count, and
  the web then refetches the list (`InboxStream.setCount`).
- A reminder parked after 5 failed attempts stays in the table, unseen by the job.

## Merge order of the CHECK lists

0177 rewrites `notifications_kind_check`, `notifications_kind_target` and
`notifications_one_target`. LAUN-296 (0192, branch `claude/laun-296-*`) rewrites
the same CHECKs. The rule: **whichever merges second carries the union** of the
kinds and of the `one_target` clause (`reminder` with exactly one of `issue_id`,
`project_id`, `document_id`, and `document_id` NULL for every other kind). A test
(`TestNotificationKinds_AllInsertable`) inserts a row of every kind after `up`, so a
migration that drops one fails.

## Not built

Email and push for reminders; a document reminder control in the web (no
document page); a page that lists all pending reminders; natural-language
dates (the web has quick choices and a date-time box only); reminders on
initiatives; a single-row delete; MCP tools (agents get nothing). The poison
guard is built (#11).
