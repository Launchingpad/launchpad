# T56 decisions (LAUN-324): org data export

A member can download a readable copy of the issues, issue comments, projects
and cycles they may see, as JSON or as a zip of CSV files. This is not the move
bundle (T46: the whole install, encrypted, for another server) and not a backup
(T16). The wire shape is in `server/api/openapi.yaml` (`exportOrgData`).

1. **One route.** `GET /orgs/{org}/export?format=json|csv&team=<key|id>`. Read
   scope, any human member. An agent token is `403 forbidden`
   (`refuseAgentsWith`), as for the other per-person features. Another org is
   `404`. An unknown query parameter or format is `400 validation_failed`.
2. **Team access (T20).** The rule is `list` with the Ref `team`
   (`teamRules.go`, the Test B samples `GET /export` and `GET /export team`).
   Every query carries `teamScope` or `projectScope`: an issue, a comment (by its
   issue), a cycle or a project of a hidden team is absent. A reference from a
   visible row to a hidden one (an issue's parent, project, milestone, or a team
   label; a project's team keys) is left out of the row: the column is empty.
   An org admin, and a member with access to all teams, get everything. A hidden
   `team` filter is `400` in the same words as an unknown one (T20 #14).
3. **Scope of the file.** Org-wide; `team` narrows issues, comments and cycles to
   that team and projects to those that have it (an org-level project, with no
   team, is not in a team export).
4. **Content.** `issues` (archived ones included, with `archivedAt`), `comments`
   (on issues only; a document comment is not exported), `projects`, `cycles`.
   The exact columns are pinned by `TestExport_NoEmailsOrExtraFields`; a new
   column is a new decision. People are **usernames only**. Never exported:
   email, attachments and their keys or URLs, tokens, sealed values, webhooks,
   git connections, reactions, relations, activity, documents, notification
   data. Times are RFC 3339 UTC; JSON holds `null` for an empty value, CSV an
   empty cell; lists (`labels`, project `teams`) are arrays in JSON and joined by
   `; ` in CSV.
5. **Formats.** `json`: one document `{org, exportedAt, issues, comments,
   projects, cycles}`. `csv`: one zip (`archive/zip`, streamed, deflate) with
   `issues.csv`, `comments.csv`, `projects.csv`, `cycles.csv`, a header row each.
6. **CSV formula injection.** In CSV a text cell gets a leading apostrophe
   (`csvSafe`) when its first character is a tab or CR, or its first
   non-whitespace character is `=`, `+`, `-`, `@` or `|` (a DDE command). JSON is not
   changed. The apostrophe is the price of a spreadsheet that never runs a cell;
   it is tested (`TestExport_CSVFormulaInjection`).
7. **Synchronous stream, no job, no migration.** One read-only
   `REPEATABLE READ` transaction gives one snapshot; each entity is read in
   keyset pages of 500 rows by `id` (a total order; never insertion order),
   written through a 64 KiB buffer. The server holds one page, never the set.
   Limits:
   - **200,000 rows per entity.** Counted first, before the first byte; the count
     is `SELECT count(*) FROM (SELECT 1 ... LIMIT cap+1)`, so each of the four
     scans reads at most 200,001 rows. Over the cap is `413 payload_too_large`;
     narrow with `team`.
   - **15 minutes** for the whole export (the context ends the query), and
     `SET LOCAL statement_timeout = 120s` and
     `idle_in_transaction_session_timeout = 120s` on the snapshot, so a stalled
     client cannot keep it open.
   - **Concurrency: 3 exports at once on the server, 1 for each user.** Another
     is `429 rate_limited` (with `Retry-After`; the existing code, no new one).
     The slot is taken before the snapshot opens and released by a `defer`, so
     every way out frees it, a panic included.
   - **Rolling write deadline: 60 s for each write** (`exportWriter`, the
     server's own write deadline is lifted for this route). A client that stops
     reading is cut off; no write starts after the 15 minute context has ended.
   A failure before the first byte leaves the connection alone: the buffer is
   dropped and the answer is a plain `500 internal_error` (fixed text, no file
   headers). A failure after bytes are out aborts the connection
   (`http.ErrAbortHandler`), so a short file is never taken for a whole one.
8. **A read.** No event, no audit row, no `Idempotency-Key` (a GET), no log of
   row content. `Cache-Control: no-store`, `Content-Disposition: attachment`.
9. **Web.** Settings, Organisation, "Export data": a format and team picker and
   a plain link (the session cookie signs the GET; no token in the page).
   Visible to every member, as the route is.
10. **No MCP tool.** The export is for people (as T32 has no delete tool).
