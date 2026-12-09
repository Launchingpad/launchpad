# T89 decisions (LAUN-321): audit log

An admin-visible record of security and admin actions: who did what, when, to
which object. Extends `decisions-T20-team-access.md` (#53 to #55, the change
feed), `decisions-T16-backups.md` (#27, `backup_change_log`),
`decisions-T10-agents.md`, `decisions-T11-web-tokens.md`,
`decisions-T12-signups-invites.md`, `decisions-T47-agent-edit-delete.md`,
`decisions-T54-remove-member.md` and `decisions-T46-move-server.md`.

**Changed by `decisions-T126-audit-followups.md` (LAUN-373):** #6 (most
after-commit actions now write in their transaction), #6a (the CLI commands and
the purge are audited; setup and restore write login rows), and "Not built" (a
page for the install log and a CSV export now exist).

Migration 0180 (first numbered 0076, then 0144; renumbered because develop passed it, and
0144 to 0179 are taken). The wire shapes are in
`server/api/openapi.yaml`.

Until now the "audit" was a log line (`audit: token created ...`) that rotates
away with the container logs. The log lines stay (operators grep them). This
record adds a durable, queryable copy that the org's admins can read in the app.

## What is audited

1. **An action is audited when it changes who can get in or what they can do,
   or changes install or org configuration that moves data out.** The fixed
   list (the action word is the stored value):
   - sign-in and sessions: `login.succeeded` (web or native; one row for each
     org the person belongs to), `session.revoked` (detail `self` or `other`),
     `session.revoked_others`;
   - tokens and agents: `token.created`, `token.revoked`, `agent.created`,
     `agent.updated`, `agent.deleted`;
   - people: `invite.created`, `invite.revoked`, `invite.accepted`,
     `signup.approved`, `signup.rejected`, `member.removed`, `member.left` (a person
     leaves an org, LAUN-399), `user.email_changed` (an applied login-email change,
     one row for each org of the person, never the address; LAUN-399);
   - from the change feed, no new write (see #4): `member.access_changed`,
     `org.updated`, `team.created`, `team.updated`, `team.deleted`,
     `chat_service.updated`, `push.updated`, `agent_guidance.updated`,
     `git_identity.removed`.
   Install level (org id NULL, platform admins read it): `platform_admin.added`,
   `platform_admin.removed`, `platform_settings.updated`, `move.export_started`,
   `move.restored`, and the rows of `backup_change_log` as `backup.<kind>`
   (#11).
2. **Not audited, on purpose.** Issue, comment, project, cycle, document and
   label work (that is the change feed and the activity, not security). A
   failed login or a wrong code: it is unauthenticated, so anyone could write
   rows, and a row would say whether an email exists (T12). The rate limits and
   logs cover it. A read of any kind. A member's own private rows (T13 #32:
   preferences, notification settings, push devices, personal webhooks, git
   handle). A token's use (it would write on every request). The webhooks.
3. **A new action needs a line in this list** and a test. A new audited action
   word is a constant in `internal/audit` and an entry in `orgActions` or
   `installActions` (the database CHECK is only a shape rule).

## Relation to the change feed

4. **No copy of what the feed already holds.** `events` already has an actor, a
   type, an entity and a time for the admin-visible changes listed in #1 (team,
   org, chat, push, guidance, git handle, team access). The audit read UNIONs
   those event types from `events` with the new table `audit_log`, which holds
   only the actions that emit no event today (sessions, tokens, agents, invites,
   sign-ups, member removal, install level). `events` is not changed, and no
   `Emit` site changes. The audit read takes from an event the type, the entity
   type and id, the actor and the time. It NEVER takes the payload (a payload can
   hold names or a field list).
5. **Why not an event for each new action.** The feed is readable by every
   member for most types and is replayed to chat, push and the consumer; a token
   or session is security data that must not enter that stream. The `admin`
   scope exists, but a feed row is also streamed and handed to consumers
   (T20 #61) and is never pruned. A separate table has its own reader, its own
   retention and its own tamper rule.
6. **Two ways to write a row.** The four most sensitive actions write their
   row INSIDE the action's transaction (`audit.Write` with the transaction's
   queries): `token.created`, `token.revoked`, `member.removed` (and `member.left`, `user.email_changed`, LAUN-399) and
   `session.revoked` (one row for each org of the person). If the row cannot be
   written, the action rolls back and the request fails (`500`): a token cannot
   be made or revoked, a member removed or a session revoked without its row. A
   test makes the table refuse rows and checks all four. Only the call that
   changed something writes (a repeated revoke writes nothing). The other
   actions write after the commit, next to the existing "audit:" log line
   (`audit.Record`, or the signup service for sign-up and invite actions, which
   have their own "changed" flags: a repeated approve, reject or invite revoke
   writes nothing). Honest limit of those: a crash between the commit and the
   insert loses the row; a failed insert is logged (a fixed word, no id) and
   never fails the request. `internal/audit` imports only `database`, `dbq` and
   `httpx`; `tracker` and `signup` import it, never `notify`
   (`TestNoWritePathImportsNotify` stays green).
6a. **Choices on what is not audited, said once.**
   - The CLI actions `server mint-token` and `server grant-platform-admin` need
     host access and are logged, not audited (the row would have no actor).
   - `DELETE /signups/unconfirmed` (the purge) is not audited: the only useful
     detail is a count, and a count is not allowed in a row.
   - `login.succeeded` is written only by `POST /auth/otp/verify`. A session
     started by first-run setup, by an invite accept (`invite.accepted` is the
     row there) or by a restore (`move.restored`) has no login row.
   - `invite.accepted` names the joining user as the actor, also for an
     existing user who joins.
   - `team.updated` is every team setting change (name, cycles, automations,
     git workflow ...). It is noisy by design: the audit shows THAT a team
     changed, never what.

## What a row holds

7. **Ids and fixed words only.** `audit_log` columns: `id` (uuidv7), `org_id`
   (NULL = install level), `action` (a word from #1), `actor_id` (a user id, no
   foreign key so the row outlives the user), `via` (`session`, `pat`, `native`
   or `system`), `subject_type` (a fixed word: `user`, `token`, `session`,
   `invite`, `signup`, `team`, `org` ...), `subject_id` (a uuid) and `detail` (one
   fixed word such as `self`, `other`, `web`, `native`, `admin_scope`, or NULL).
   Database CHECKs: `action`, `via`, `subject_type` and `detail` match
   `^[a-z][a-z0-9_.]{0,47}$`, so free text cannot be stored by any code path. No
   name, email, username, token name, host, URL, scope list, count or secret.
   The reader joins the actor's current name and username from `users` (the
   person, not a value from the action); a deleted user shows no name.
8. **No IP, no User-Agent, no secret.** The insert has no argument for either.
   `via` is the token kind, never a token or its id. A test greps the Go and SQL
   of this change and checks the stored columns after each audited action.

## Who can read

9. **Org admins only.** `GET /orgs/{org}/audit-log` and the retention routes are
   admin scope (a human org admin or an admin token; agent tokens get `403`,
   `refuseAgents`). A member who is not an admin gets `403 forbidden`. Another
   org's id in the path is `404 not_found`; every query filters by `org_id`. An
   org admin sees every team (T20 #2), so no hidden-team row can leak; the
   rows name a team by id only, and a member who cannot read the log reads
   nothing. `teamrules.go`: `adminRule`; every query carries `-- scope: admin`.
10. **Install-level rows** are read at `GET /platform/audit-log` by platform
    admins (`auth.RequirePlatformAdmin`, as the other `/platform` routes). An
    org admin never reads them; a platform admin reads them there, not in an
    org log. They hold no org data.
11. **`backup_change_log` is not copied.** T16 #27 is the record of backup
    changes and keeps its own mail notices and 730-day prune. The platform read
    shows its rows as `backup.<kind>` (kind, destination id, actor, time; never
    the destination name or detail), so the page has one list.

## Read API

12. **`GET /orgs/{org}/audit-log`.** Query: `actor` (a user id, or the username of a member of the org; an unknown name is the same `400`, a removed member no longer resolves by name; the install log takes any username),
    `action` (one word from #1; an unknown word is `400 validation_failed`),
    `from` and `to` (RFC 3339, `from` inclusive, `to` exclusive), `limit`
    (1 to 200, default 50) and `cursor`. Newest first, ordered by `(created_at,
    key)` descending: the key is a string made from the row's id (a feed row
    uses its `seq`, because `uuidv7` is not monotonic inside a millisecond, so
    the order is NOT by id alone). The cursor is opaque. The answer is
    `{items, nextCursor}`; an item is `{id, action, actorId, actorUsername,
    actorName, via, subjectType, subjectId, detail, at}`. Read only. A response
    is `Cache-Control: private, no-store`.
13. **No write route.** No route updates or deletes an audit row, and the
    handler package has no such function. The database refuses it too (#14).

## Tamper resistance and retention

14. **Append-only in the database.** A trigger on `audit_log` raises on every
    UPDATE and TRUNCATE, and on DELETE unless the transaction set
    `launchpad.audit_prune = on` (`set_config(..., true)`, only the retention
    job) or the delete is the cascade of an org delete. `org_id` is
    `REFERENCES orgs ON DELETE CASCADE`; the cascade runs inside the foreign key's
    own trigger, so the guard sees `pg_trigger_depth() > 1` and lets it pass. No
    route deletes an org; the cascade keeps a manual `DELETE FROM orgs` (the
    deploy smoke cleanup) working even when the run wrote audit rows (a test
    deletes an org with rows; a plain `DELETE FROM audit_log` is still refused).
    The other choice, dropping the foreign key and pruning orphans, was rejected:
    it leaves rows of a deleted org behind. Honest limits: an operator with
    database access can drop the trigger, delete an org (and with it its rows) or
    change the row's table. The offsite backups (T16) and the log lines keep older
    copies; the log is evidence against a stolen app session, not against the
    host.
15. **Retention is a per-org setting, and a SHORTER value waits.** Table
    `audit_settings` (`org_id` primary key, `retention_days`, `pending_days`,
    `pending_effective_at`): 30 to 3650, default 365 when no row exists. `GET`
    and `PUT /orgs/{org}/audit-log/settings` (admin scope; the PUT has no
    `Idempotency-Key`). A HIGHER value applies at once. A LOWER value is stored as
    pending and takes effect 7 days later (`LowerDelay`); the read and the prune
    keep the value in force until then (the prune query computes the effective
    value from the clock, so no job has to promote it). Setting the value in force
    cancels a pending change. A new lowering replaces the pending one and restarts
    its 7 days. Why: a stolen admin session could set 30 days and have the hourly
    job delete the older rows before anybody looks; with the delay the change is
    visible (the page says "will change to N days on <date>", and the row below)
    and a person can undo it. The web form asks to confirm a lower value. The
    change is itself an audit row, in the same transaction
    (`audit.retention_changed`); `detail` is a fixed bucket word, never a number:
    `<lowered|raised|kept>_d<from>_to_d<to>`, each bucket the least of 30, 90, 180,
    365, 730 or 3650 that is not below the value (for example
    `lowered_d365_to_d30`). A PUT of the value in force, with nothing pending,
    changes nothing and writes no row. No "keep forever": the table would grow
    with no bound (cost, #17). Install-level rows keep a fixed 365 days. Remaining
    limit: after the 7 days the shorter time does apply, and someone with
    database access can delete rows at once; the backups and log lines hold the
    older evidence.
16. **The job.** `RunAuditPrune` runs at boot and then each `CycleJobInterval`
    (the git event prune pattern), with the injected clock. It deletes
    `audit_log` rows older than `now - retention in force` for each org (one
    query for an org, one for the install rows, so each uses the index) in batches of
    5000 (one short transaction per batch, `launchpad.audit_prune` set locally).
    The read ALSO cuts off at the retention date, for the rows taken from
    `events` (the feed is never pruned: it is the product's history). A row
    that is past the cutoff but not yet deleted is not shown.
17. **Cost.** One insert for each audited action (a few a day for an org);
    `login.succeeded` is one insert for each org of the person. Index
    `(org_id, created_at DESC, id DESC)`. At 100 audited actions a day and 365
    days the table is about 40k rows for each org. The read is one indexed query
    per source, bounded by `limit`.

## Move and other choices

18. **Move.** `audit_log` is `ModeCopy` with `Where: org_id IS NOT NULL` (the
    org's admin evidence travels with the org; the install-level rows belong to
    the old host and stay). `audit_settings` is `ModeCopy`. Import writes one
    install-level row `move.restored`. Export writes `move.export_started`
    when the ticket is made.
19. **Open choices, decided on recommendation.** (a) The UNION over `events` and
    the table, not one table with a copy of each event. (b) Four actions insert inside
    the transaction, the rest after the commit (#6). (c) The org log has no install rows. (d) No
    failed-login rows. (e) No CSV export (the data export of T56 is separate).
    (f) A web page at Settings, Audit log, with the three filters and retention.
    (g) `member.access_changed` stays admin-scope in the feed and shows here
    by type only; the member, the teams and the counts are not shown. (h) A
    lowered retention waits 7 days (#15). (i) The page names the object (a
    person or a team) in the browser, from the members and teams lists it
    already loads; the server sends ids only, and a person or team that is gone
    shows "A deleted or unknown person/team". (j) A feed row whose actor is null
    shows "A removed member": removing a member clears `events.actor_id` (T54
    #5), so the feed cannot say who it was; an audit row keeps the actor id and
    shows "A deleted account" only when the user is gone. (k) A cursor is parsed
    strictly (`<microseconds>|<key>`, key of a known shape, time between 2000
    and 9000) and anything else is `400`.

## Not built

A webhook or mail on an audit row. A signed or hash-chained log. Rows for failed
sign-in and for token use. A CSV download. A per-event filter by object. A
page for the install log. An audit row for the `DELETE /signups/unconfirmed`
purge and for the CLI commands (#6a).
