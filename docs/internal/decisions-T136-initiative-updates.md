# Decisions T136: initiative updates and health (LAUN-272)

Status: built (a slice). The project owner did not choose; the builder took
the option marked here for each point and each can be reversed in a follow-up.
This record extends `decisions-T99-initiatives.md` #31 and copies
`decisions-T30.md` and `decisions-T71-project-update-edit.md` where they fit.

Migration: `0213_initiative_updates`.

## The object

1. **Table.** `initiative_updates`: `id`, `org_id`, `initiative_id`,
   `author_id` (`ON DELETE SET NULL`), `health` (`on_track`, `at_risk`,
   `off_track`; CHECK), `body` (Markdown text, at most 50,000 characters;
   CHECK), `created_at`, `edited_at`, `edited_health_changed`. The foreign key
   `(org_id, initiative_id)` is composite and cascades: an initiative delete
   removes its updates. Index `(org_id, initiative_id, created_at DESC, id DESC)`.
   The table is in the move registry (`ModeCopy`). A member removal clears
   `author_id` by hand (`ClearInitiativeUpdateAuthorOfUser`), as for a project
   update.
2. **Routes** (all under `/initiatives/{initiative}`): `GET /updates` (read
   scope, keyset pages, newest first), `POST /updates` (write scope,
   `Idempotency-Key` after the scope check), `GET /updates/{update}` (read),
   `PATCH /updates/{update}` (write scope, the author only, `health` and/or
   `body`, a change that alters nothing writes and emits nothing, a real change
   sets `edited_at`), `DELETE /updates/{update}` (write scope, the author, or an
   org admin with an admin-scoped token; hard delete; `204`). Anyone else is
   `403 forbidden`. The same rules as T71 #1 and #2.
3. **Who may post.** Write scope, so any member or agent that sees the
   initiative may post (a status post is not a roadmap edit, so it is NOT admin
   scope as the T99 #14 writes are; the owner of an initiative may be a member
   or an agent). Every other initiative write stays admin.

## Health

4. **The initiative health is the health of the latest update**, read in the
   same statement as the initiative (a lateral join on `initiative_updates`,
   newest `created_at, id`): `Initiative.health` (`on_track`, `at_risk`,
   `off_track`, or null when none was posted) and `Initiative.healthUpdatedAt`.
   Nothing is stored on `initiatives`, so a delete or an edit of the latest
   update can never leave a stale value, and there is no trigger. A post, an
   edit or a delete of an update does NOT bump the initiative's `version` or
   `updated_at` (the version is for the initiative's own fields).
5. **Rollup of the projects' health.** `Initiative.rollup.projectHealth` =
   `{onTrack, atRisk, offTrack, none}`: the ACTIVE projects (state `started`;
   not archived) linked to the initiative, by the health of each project's
   latest project update; `none` is a project with no update (gray in
   Linear). It is computed in the same query as the T99 #20 rollup, so it covers
   ONLY the projects the caller sees (`projectScope` inside the statement):
   no count, name or health of a hidden project, and two callers with
   different access can read different numbers (as T99 #13).

## Access (T20)

6. **A hidden initiative is `404` on every update route**, including a read of
   one update id, a post, an edit and a delete (T99 #12: visible when it has no
   lead team or the caller sees it). The check is one query that also gives the
   lead team (`InitiativeVisibleTeam`), run first in each transaction. Another
   org's initiative is `404` in a path. A hidden or other-org initiative never
   appears in a body of these routes (they take none), so there is no `400` case.
7. **No oracle.** The update text never appears in a list or a rollup of
   another resource; the initiative carries the health WORD only.
8. **Events.** `initiative_update.created` (ids and the `health` word),
   `initiative_update.updated` (ids and `changes`: `health`, `body`),
   `initiative_update.deleted` (ids): entity type `initiative_update`, NEVER the
   body, scoped like the initiative (`initiativeEventScope`: its lead team, org
   when none), each the LAST statement of its transaction. The events have no
   backfill rule (they never existed before scoping; `neverPlaced`). Nothing
   notifies.

## Web

9. **Initiative page**: a Health row (pill with words, and since when), an
   "Active projects" row (`projectHealthSummary`), and an Updates section (post
   form with health and text, one Idempotency-Key per draft, newest first, edit
   for the author, delete for the author or an admin; none of the three on an
   archived initiative, see #9a). **Initiatives list**: a health pill column ("No update" when
   none). The body is shown as plain text (as the project page does today), not
   rendered Markdown. The web refetches the initiatives queries on the new events
   and on `project_update.*` (the rollup health changes).

9a. **Archived is read-only on the server too.** A post, an edit or a delete of
    an update on an archived initiative is `409 conflict` ("the initiative is
    archived: restore it first", the T80 #20 shape for an issue; no new code).
    Reads still work. The check runs inside the transaction, after the
    visibility check (a hidden initiative is `404` first). This is not a data
    trap: `DELETE /initiatives/{initiative}` is not blocked by the archive (only
    by attached documents, T135 #3), and it cascades the updates; a restore
    (`PATCH archived: false`) makes the updates writable again.
14. **Body text.** At most 50,000 characters and no NUL byte (`400
    validation_failed`; Postgres refuses NUL with 22021, which was a `500`). The
    check is one helper (`validateUpdateBody`) shared with project updates, which
    had the same flaw and are fixed the same way.

## Not built (on purpose)

10. **Reminders and notifications** (the T30 schedule job, `update_due`, an
    inbox or email row for the owner): not built. It needs a schedule column on
    the initiative, a job, a notify kind and a CHECK list change; that is a
    separate ticket (T13: humans only, owner only, inbox and email).
11. **Property changes on the Updates tab** (owner, target date, status): not
    built. The initiative has no activity log; `initiative.updated` carries
    field names only. A follow-up needs a history table.
12. **"Include project updates" option** on the initiative view: not built.
13. **Reactions** on an initiative update, **copy as Markdown / link**, hash
    links to one update, rendered Markdown, an Updates MCP tool (another
    ticket owns MCP changes), the Pulse feed (initiative updates are NOT in
    `GET /pulse`), search, export, the Linear importer: not built.
