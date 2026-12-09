# T126 decisions (LAUN-373): audit log follow-ups

Follows `decisions-T89-audit-log.md` (LAUN-321). This change stacks on the
open merge request of LAUN-321 (branch
`claude/laun-321-audit-log-admin-visible-record-of-securi`); it merges after it.
No migration, and no migration number is claimed (LAUN-399 adds none either): the table CHECKs of 0180 are
a shape rule, so a new action word, `via` word or detail word needs none.

**OWNER NOTE.** Two sentences of T89 #6a changed: "logged, not audited" for the
CLI actions (now audited, no actor, `via` `cli`, #2) and "a count is not allowed
in a row" for the purge (now a size word `few` or `many`, #4). The rule behind
them holds: a row is ids and fixed words only, with no IP, no User-Agent, no
secret and no free text.

The rules of T89 hold: a row is ids and fixed words, no IP, no User-Agent, no
secret, no free text. Nothing here weakens one. The three choices that bend a
sentence of T89 (#6a: "logged, not audited", "a count is not allowed in a row")
are said in #2 and #4 and keep the rule behind the sentence.

## Choices

1. **More rows in the action's transaction (T89 #6, extended).** These now write
   with `audit.Write` on the action's own queries, so a failed row rolls the
   action back (`500`) and a repeat writes nothing: `agent.created`,
   `agent.updated` (only when the name or state changed), `agent.deleted`, `session.revoked_others` (only when it revoked at least one),
   `invite.created`, `invite.revoked`, `invite.accepted`, `signup.approved`,
   `signup.rejected` (only when the status or the block changed),
   `platform_admin.added` (only the call that granted), `platform_admin.removed`,
   `platform_settings.updated`, and `move.restored`. Still after the commit, by
   design: `login.succeeded` (the login service has no audit dependency and the
   session is already made when the row is written; a failed row is logged and
   never blocks a login) and `move.export_started` (the ticket is memory only,
   there is no transaction). `TestAudit_MovedActionsAreAtomic` makes the table
   refuse rows and checks each moved action.
2. **CLI actions: no actor, `via = cli` (T89 #6a changed).** `server mint-token`
   writes `token.created` in the org, `server grant-platform-admin` writes
   `platform_admin.added` at install level. `actor_id` is NULL and `via` is
   `cli`: the operator has host access and no account, and nothing about the
   operator is stored (no host user name, no machine name, no IP; the process
   has no User-Agent). The subject is the token id or the user id. The pages
   say "An operator on the server". A repeated grant writes nothing. The log
   lines stay. Why a row is worth it: a token minted by the host was the one
   way to get access that left no durable trace.
3. **A page for the install log.** Settings, Platform, "Platform audit log"
   (`/:org/settings/platform-audit-log`), platform admins only (the page shows
   `NoAccess` and calls nothing for anyone else; the route is the server's
   `RequirePlatformAdmin`). Filters: username, action (the install words),
   dates. No retention form: install rows keep 365 days. A person is shown as
   "A person" and a backup destination as "A backup destination", because the
   page has no member list of other orgs; the server still sends ids only. The
   action filter has a "Backup changes" choice: the value `backup.` alone means
   every backup change (the kinds are open-ended, so the page lists no kind).
4. **The purge of unconfirmed sign-ups writes `signup.purged` (T89 #6a
   changed).** One row, only when at least one request was deleted, in the
   purge's transaction. The count is not stored. `detail` is a size word:
   `few` (1 to 9) or `many` (10 or more), the same kind of fixed bucket word as
   the retention row. Subject is the org.
5. **CSV export.** `GET /orgs/{org}/audit-log/export` (admin scope, humans only,
   agents `403`, another org `404`, no `Idempotency-Key`: it is a read). The
   same filters as the list (`cursor` and `limit` are ignored), newest first, at
   most 10000 rows (`X-Audit-Truncated: true` when more matched). Columns: time,
   action, actor_id, actor_username, via, subject_type, subject_id, detail.
   Nothing the list does not already give an admin. A cell that starts with a
   formula character gets a leading quote (`csvSafe`, shared with the data
   export). `Content-Disposition: attachment`, `Cache-Control: private,
   no-store`, `nosniff`. The page fetches it with the same filters (a fetch, so
   a refusal or a network error shows as a message and not as a saved file),
   saves the answer as `audit-log.csv` and says "Newest 10,000 rows" next to the
   button. The server builds the page by page, up to 10000 small rows (ids and
   fixed words, a few MB at most), not a stream: the bound is the cap. No CSV for the install log (the page
   is enough; it is small).
6. **Login rows for setup and restore (T89 #6a changed).** First-run setup
   writes one `login.succeeded` (via `session`, detail `web`) in the setup
   transaction, before the final event. A restore writes one for each org of the
   restored admin, and the install row `move.restored`, in the import
   transaction.
7. **Login-email change and org leave (LAUN-399, built).** LAUN-298 (T88) is
   merged, so both rows exist, each written with `audit.Write` in the action's
   own transaction (a failed row rolls the action back, `500`).
   `member.left`: one org row, in `LeaveOrg`; actor and subject are the person,
   `via` the caller's token kind, no `detail`. It REPLACES the interim row
   `member.removed` with `detail = self` that T88 wrote (a leave is its own
   word; `member.removed` stays for an admin's removal). `user.email_changed`:
   written in `applyTx`, so once per APPLIED change (never for the request, the
   code, the approval alone, a cancel or a clash), as one row for each org the
   person belongs to (`WriteForUserOrgs`, a user-level action shown in the log of
   every org of the person, like `session.revoked`); actor and subject are the
   person, `detail = changed`; `via` is the token kind of the session that typed
   the code, or `system` when the old-address link finished the change (the link
   is no login credential). Neither row holds an address, old or new, an IP, a
   User-Agent, a code or a token. No migration: the table CHECKs are a shape rule
   on the action word. The web page has two new labels.
8. **Repeats test.** `TestAudit_SignupApproveRejectRepeats`: a repeated approve
   or reject writes one row; adding the block to a rejected request is a change
   and writes a second row.

## Open choices, decided on recommendation

(a) No migration. (b) `via = cli` rather than a new column. (c) A size word for
the purge, not a number. (d) CSV for the org log only. (e) The install page is
a separate route, not a tab, so a platform admin who is not an org admin
reaches it like the other Platform pages.

## Not built

A mail or webhook on an audit row. A signed log. A CSV of the
install log. Login rows inside the login transaction.
