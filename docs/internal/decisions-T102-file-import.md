# T102 decisions (LAUN-320): CSV and Jira file import

Launchpad imported from Linear only (T4, T4b, T17 #36 to #45). This ticket adds
an import from a FILE the admin uploads: a generic CSV, a Jira CSV export and a
Jira JSON export. Where the ticket left a gap, the build chose the smallest safe
option. Each choice is listed so a later ticket can change it on purpose.

## Scope

1. **Built: CSV, Jira CSV and Jira JSON, all from an uploaded file.** The ticket
   asks for "a Jira import from a Jira CSV or JSON export", read only, no key.
   That needs no outside service: Jira data arrives as a file the admin made in
   Jira. **No Jira API call is made, no Jira key or URL is accepted or stored.**
   Jira XML is not built (the "RSS/XML" view is a legacy export; the CSV and JSON
   cover the same fields). Atlassian wiki markup in descriptions is stored as
   text, not converted. A live Jira connection (OAuth, API token) would be an
   outside service and a new credential: it is NOT built; it needs its own
   decision (follow-up ticket).
2. **One new importer, not a change to the Linear one.** `internal/fileimport`
   parses and normalises a file (no database, no tracker import). The write path
   is `tracker.Service.ImportFileIssues`. The Linear importer, its session
   tables and its routes are untouched (T4, T17 stand).
3. **No migration.** The memory of an import is `import_mappings` (T4 #12), with
   `source` set to a name the admin gives (`csv`, `jira`, any `[a-z0-9_-]{1,32}`
   except `linear`, so `ResolveImportedIssueID`, which reads `source = 'linear'`,
   never sees these rows) and `entity_type = 'issue'`. Migration 0087 is NOT used.
4. **Stateless, one route.** `POST /import/file` (org admin; multipart: part
   `options` (JSON, first, at most 64 KiB) then part `file`). `options.mode` is
   `dry_run`, `import` or `verify`. The Linear import is a session and a job
   because an export is big and slow; a file is capped small (#6), so the three
   modes are plain requests, each uploading the file again. A dry run is the
   real run's transaction rolled back, so its counts equal a real run's (T4 #15).
5. **Admin only, humans only.** The admin scope, and `refuseAgents` (an agent
   token is `403` even with admin scope). The route sits in `teamrules.go` as
   `adminRule()`. No `Idempotency-Key`: the body is a file, and a re-run is made
   safe by the external id (#11), not by a stored response. The route takes the
   per-org import advisory lock (`ImportLockOrg`), so it never runs beside the
   Linear import or a second file import of the same org.

## Untrusted upload rules

6. **Caps.** File 10 MiB (`http.MaxBytesReader`, answered `413`), 5,000 data rows,
   200 columns, 64 KiB per cell for CSV (a longer cell is a row error), 50 labels
   per row. The file is parsed as a stream; only the rows are held. NO archive
   format is accepted (no zip, no gzip), so there is no zip bomb and no archive
   path to sanitise. The file name is never read or stored.
7. **Encoding.** UTF-8, with or without a BOM (the BOM is dropped). A UTF-16 BOM,
   invalid UTF-8 or a NUL byte is `400 validation_failed` with a fixed text
   ("save the file as UTF-8"); the importer never guesses a code page.
8. **CSV injection.** A cell that starts with `=`, `+`, `-` or `@` is data. It is
   stored as typed (text only) and the importer executes and rewrites nothing;
   the web renders issue text as markdown, never as a spreadsheet. (A formula
   risk exists only when someone later exports to a spreadsheet; that export is
   another feature.) A test imports such cells and reads them back unchanged.
9. **Nothing from the file is logged.** Not a cell, a title or an email. Row
   errors in the response name a line number and a fixed reason.

## Mapping

10. **Columns to fields.** A CSV maps by header, case-insensitive, with an
    optional `columns` table in the options (`{"title": "Summary"}`). Fields:
    `externalId`, `title` (required), `description`, `state`, `assignee`,
    `labels`, `priority`, `parent`, `dueDate`, `estimate`. The auto-mapping
    knows these header names: `id`, `key`, `issue key`, `issue id`, `external
    id`, `title`, `summary`, `description`, `status`, `state`, `assignee`,
    `labels`, `label`, `priority`, `parent`, `parent id`, `parent key`, `due
    date`, `estimate`, `story points`. A header name given twice (Jira writes one
    `Labels` column per label) is read as a list: every column of that name is
    joined. A comma inside one label cell also splits it, in every preset.
    For any other field with two columns the first non-empty cell wins. A
    comma, semicolon or tab separator is found from the header line. `preset` is `csv` or `jira`; `jira` selects the Jira header names
    (`Issue key` as the external id, `Parent` or `Parent id`, `Custom field
    (Story point estimate)`, `Due date` in Jira's `d/MMM/yy h:mm a` form).
    The response lists the columns it used and the ones it ignored.
11. **External id and idempotent re-run.** With an `externalId` column (for Jira
    the issue key) every row is remembered in `import_mappings`. A re-run finds
    the mapping, finds the issue still exists, and SKIPS the row: **a re-run
    never overwrites** (unlike the Linear import, T4 #13: Launchpad is the
    source of truth after a file import, so edits made here are never lost). A
    mapping whose issue was deleted is written again with a new issue. Within
    the file, a repeated external id is a row error (the first row wins). With no
    external id column there is no memory; every row creates, and the dry run
    says so (`idempotent: false`).
12. **Numbers come from the team counter.** Imported issues take the next number
    of the team (`NextIssueNumber`), never a number from the file (a Jira key's
    number is the external id only). So the counter only grows, and the
    LAUN-256 alias rule (a number held by an `issue_aliases` row is never held
    by a live issue; the trigger `issues_check_alias_free` refuses it) cannot be
    hit: a counter-allocated number is above every number an alias holds.
    `ImportRaiseIssueCounter` is not used; no explicit number is accepted.
13. **State.** The `state` text is matched to a state of the target team by name,
    case-insensitive (archived states are skipped). Else a built-in alias table
    gives a state TYPE (to do, open, new, backlog; in progress, doing, in
    review; done, closed, resolved, complete(d); canceled, cancelled, won't do,
    rejected, duplicate) and the first state of that type is used. Else an
    explicit `stateMap` entry in the options (`{"On Hold": "Backlog"}`) wins over
    both (order: stateMap, name, alias table). A value that matches nothing
    uses the team's default state and is counted as `unmatched` with the
    distinct values listed (at most 50) so the admin can add a `stateMap`.
    `started_at`, `completed_at` and `canceled_at` follow the state type, as for
    an issue made through the API. A state-change row with `source = 'import'`
    (T4 #22) is written for the first state, so the burn-up sees the start.
14. **Priority.** `0` to `4`, or a name: urgent, highest, critical, blocker = 1;
    high, major = 2; medium, normal = 3; low, minor, lowest, trivial = 4; none,
    empty = 0. Anything else is 0 and counted.
15. **Assignee.** Matched to an existing member by email, then by username
    (case-insensitive); an optional `userMap` (`{"Jane D": "jane"}`) is checked
    first. **No login, no user and no mail is ever created, and nothing is
    sent.** An unmatched value leaves the issue unassigned; the response has the
    count and the distinct values (at most 50; the admin needs them to fix the
    map; they are not stored or logged). Deactivated users do not match.
16. **Labels.** Matched by name to an org label or a label of the team (the
    team's wins, T21). A missing label is made as an org label only when
    `createLabels` is true (default false: the issue goes without it and the
    name is counted). A new label gets a fixed neutral colour. A name over 100
    characters cannot match a label: it is counted in `missingLabels` and is
    never created.
17. **Parent.** The `parent` value is an external id: first the file's own rows,
    then earlier mappings of the same `source`. Unresolved parents are counted
    and dropped. A self parent or a cycle inside the file drops the edges that
    close the cycle. A parent is set in a second pass inside the transaction,
    under the org parent lock the tracker uses. Only issues made by this run get
    a parent from the file; a skipped (existing) issue keeps its own.
18. **Title and text.** A title is trimmed and cut to 500 characters (counted); an
    empty title is a row error and the row is skipped. A description over the
    tracker's limit is cut (counted). Control characters other than newline and
    tab are removed from text fields.
19. **Team.** The target team (`team`, key or id) is required and is resolved
    with the caller's access (T20: a hidden team is `404`; org admins see all).
    One file imports into one team. Projects, cycles, milestones, comments,
    attachments, relations and issue history are not imported (follow-ups).
20. **Created and updated times** are not taken from the file: issues get the
    import time, and a Done issue gets `completed_at` = the import time (the same
    rule as an issue made through the API). **The source key stays visible:** an
    issue made from a row with an external id ends its description with one line,
    `Imported from <source> <id>`, on create only (a skipped row is never
    touched). The description is cut to leave room for the line. (A Jira date format varies by site language; reading it wrongly
    would write wrong history. The external id keeps the link back to Jira.)

## Writes, events, verify

21. **One transaction for the whole file** (at most 5,000 rows), behind the org
    advisory lock, all or nothing; `dry_run` rolls it back. Same reasoning as T4
    #15 and #16; the cap keeps it short.
22. **No events and no notifications.** As the Linear import (T4 #14): no
    `events.Emit`, so the change feed is not flooded and the notify consumer
    sees nothing (no assignee mail, no chat post, no push). A client that is open
    reloads. `tracker` still imports no `notify`.
23. **Verify.** Two different checks share the word. (a) The `verify` object in
    the answer of `dry_run` and `import` is a read-back inside the transaction,
    before the commit: every issue the run made must exist and every mapping it
    wrote must point at an existing issue; a difference rolls everything back
    (`409 conflict`, nothing written). It is a real check of the writes, not of the
    file. (b) `mode: verify` is read only: it takes the file and checks that every
    external id (of a row with a title) maps to an existing issue, and lists the
    lines that do not.
24. **Response.** Counts only plus the line-numbered row errors (at most 50) and
    the distinct unmatched values; never the file content. It is the same shape
    for all modes, with `dryRun` and `committed` flags.

## Not built (follow-up tickets)

- Jira live connection (API token, OAuth): an outside service.
- Jira XML export, Jira attachments, comments, links, sprints, versions, issue
  history; a CSV comments or relations file.
- `cmd/importer` subcommand for files (the web route is the supported path; the
  subcommand needs a database identity for the creator).
- Reading created and updated dates; importing into several teams from one file;
  a saved mapping profile; a progress bar for large files.

## Build notes (what the build chose where this note left room)

25. **The four reviewed query opt-outs** (`FileImportListMappings`,
    `FileImportUpsertMapping`, `FileImportListMembers`, `FileImportCountIssues`) are in
    `testdata/scope_optouts.golden`. All four are org filtered and sit behind an
    admin only route (an admin sees every team, T20), so a team scope tag would
    add nothing.
26. **The route is in `teamrules.go` as `adminRule()`** and in `openapi.yaml` as
    `importFile`. The multipart body is described once (a second body type would
    break the apps' client generator, LAUN-346). The web page sends the real
    parts with its own `bodySerializer`.
27. **The size answer wins.** A file cut off by the 10 MiB cap would parse as a
    malformed CSV; the handler answers `413 payload_too_large` first.
28. **A body reference to a team the caller cannot see, or of another org, is
    `400 validation_failed`** ("unknown team", naming nothing else). An admin sees
    every team, so the hidden-team case is reached only through a non-admin, who
    gets `403` at the route.
29. **Verify mode** looks at the rows with a title and an external id only (the
    import skips a row with no title, so it never made one).
30. **Alias rule (LAUN-256, `issues_check_alias_free`).** Read on the unmerged
    branch `claude/laun-256-*` (migration 0080): an alias row holds (team, number)
    of an issue that moved out, and the trigger refuses a live issue on the same
    number. This importer takes every number from `NextIssueNumber`, which only
    grows, and an alias number is always below the counter, so the trigger
    cannot fire. If the Linear importer's explicit numbers meet an alias, that is
    that importer's concern (it is not changed here). No code in this ticket
    depends on the 0080 table, so the merge order does not matter.
31. **Web page**: Settings, Import from a file (`/settings/import-file`, admin).
    Import turns on only after a preview of the same file and settings.

## Review round 1 (LAUN-320)

32. **Behind nginx only this path takes more than 2 MiB.** `deploy/nginx/default.conf.template`
    (shared by `deploy/docker-compose.yml`, the root compose file and, through
    `gen-one-click.sh` (removed in LAUN-437; the image carries the file), the CapRover app) has a regex location
    `^/api/v1/orgs/[^/]+/import/file$` with `client_max_body_size 11m` and
    `proxy_request_buffering off`; `deploy/test-move-nginx.sh` proves 10 MiB passes,
    12 MiB is 413 and a sibling path stays at 2 MiB.
33. **Lock order is the parent lock, then the rank lock, then the counter row**
    (decisions-T14 #10; `UpdateIssue` takes the parent lock first). The import
    takes the parent lock first when any row has a parent. A test runs imports with
    parents beside re-parenting PATCHes that move the issue between columns.
34. **Every text field is cleaned** (`Row.Sanitize`: control characters, including NUL,
    are removed) in both parsers and again in the writer, so a NUL escaped in
    Jira JSON never reaches Postgres. An external id over 200 characters is a
    row error.
35. **The CSV reader refuses a record with more than 200 delimiters outside
    quotes** (`recGuard`), so a 10 MiB line of commas does not allocate its fields.
36. **Lock wait.** The import transaction sets `lock_timeout = 10s`; a timeout is
    `503 overloaded` (the existing code) with nothing written. About 3.5 s for
    5,000 rows; the server's write timeout is 60 s. Without an ID column a dropped
    response must be checked before a retry (every retry makes every row again);
    the page and the docs say so.
37. **An alternate id** (Jira's numeric issue id, kept only as an alias for the
    parent column) is skipped and counted (`altIdsSkipped`) when another row's
    external id, another row's alias or an earlier mapping already holds it.
38. **A member with no access to the team can still be assigned.** The admin picks
    the team; the importer matches the assignee to a member only. Same as an admin
    assigning an issue by hand through the API (the assignee gets no notice).
    Tested.
39. **Exactly two multipart parts.** A second file part or a third part is `400`.
    A `Content-Encoding` on the request is `415`, on the file part `400`; nothing is
    decompressed.
40. **Jira `Epic Link` (CSV only: `Epic Link`, `Custom field (Epic Link)`) is the
    parent when `Parent` is empty. `Issue Type` (CSV and JSON) becomes a label when
    that label exists, or when `createLabels` is true.** Jira JSON has no story points
    and no epic link (the custom field ids differ per site): follow-up.

## Update existing (LAUN-384)

41. **`updateExisting` (options, default false, explicit opt-in) amends #11.**
    With it, a row whose external id maps to a LIVE, UNARCHIVED issue of the
    TARGET team updates that issue; without it a re-run still never overwrites.
    The issue is read with a query that filters org AND team, so another team's,
    another org's or an archived issue is absent and the row is counted in
    `updateRefused` (never touched, never named). Mappings are per org, so a
    same-named source in another org never matches.
42. **Only filled cells change.** Title always; description, state, priority,
    estimate, due date and assignee only when the cell is filled (and, for
    assignee, matched); an empty cell never clears. Labels are added, never
    removed. Never team, number, parent, project, cycle, creator or dates other
    than the state timestamps. A state change writes a `source 'import'` state
    row, moves the issue to the top of its new column and sets the timestamps as
    the API does. A row that changes nothing is `unchanged` (no version bump).
    The description keeps the `Imported from` line (replaced with the new text).
43. **Same rules as before:** cells are text, nothing is logged, no events, no
    notifications, the preview rolls back. An imported update writes NO
    `issue.updated` event, NO activity row and NO description-history version
    (T75 is bypassed on purpose, as the no-events rule #22 bypasses the feed);
    the `import` state-change row is the only history it leaves. Answer fields `updated`, `unchanged`,
    `updateRefused`; `skipped` counts only rows skipped because the option is off.
44. **More than 5,000 rows: NOT built.** It needs a background job with its own
    status and upload store, a design decision (T4 sessions or a new table). A
    higher cap in one request would break the 60 s write timeout. Follow-up.
45. **Only understood cells change (review).** A state cell that matched nothing
    (it falls to the team default on create), an unknown priority word, a bad
    date or estimate and an unmatched assignee never change or clear a live value
    on update: the plan carries `stateOK` and `priorityOK`, the other fields are
    nil when not understood. Timestamps on a state change pass the issue's
    current started, completed and canceled times like the API, so a move between
    two completed states keeps `completed_at`. A label-only change still bumps
    `version` and `updated_at` (the same row write, unchanged values).
46. **Row lock and lock order.** `FileImportGetIssues` reads `ORDER BY id FOR
    UPDATE`, so a concurrent PATCH is never overwritten from the snapshot (a held
    row waits, then `503 overloaded` by `lock_timeout`, nothing written). Order:
    `ImportLockOrg`, the parent lock, the rank lock, the counter row (creates),
    then the issue rows in id order (updates). `UpdateIssue` takes the parent
    lock, the rank lock, then its row, so the order agrees.

## Dates, comments, custom fields, date order (LAUN-385)

First slice of the follow-up. No migration, no new route, no MCP tool. The
options gain `dateFormat` and `jiraFields`; the answer gains counts. All the
rules above stand (10 MiB, 5,000 rows, UTF-8, no event, no mail, no login,
numbers from the counter, a re-run never overwrites, cells are text and never
logged). Amends #20 (dates) and #40 (Jira JSON has no story points or epic link).

47. **Created and updated times are read** (`createdAt`, `updatedAt` fields; CSV
    headers `Created`, `Created at`, `Updated`, `Updated at`, `Modified`; Jira CSV
    `Created`, `Updated`; Jira JSON `fields.created`, `fields.updated`). They are
    written to `issues.created_at` and `updated_at` of an issue THIS run made, by
    `FileImportSetIssueDates`, after the parent pass (so nothing bumps
    `updated_at` later). `version` stays 1. A time with no zone is UTC. A value that
    does not read, is before 1970 or is after the import time is not used and is
    counted in `datesInvalid`; the issue keeps the import time. With one of the two
    times, the other takes the same value; `updated` never precedes `created`.
    `datesSet` counts issues that got a created time. **Not changed on purpose:**
    `started_at`, `completed_at`, `canceled_at` and the first `issue_state_changes`
    row (source `import`) keep the import time (the file has no state history), so
    the burn-up still starts at the import; the issue id (uuidv7) is not re-timed.
    Dates are create only: a skipped or updated row never gets dates (#41 #42 stand).
    Known side effects, on purpose (no migration, so no neutral activity kind):
    `updated_at` can be OLDER than `completed_at` or `canceled_at` (those keep the
    import time), and the first `issue_state_changes` row is NEWER than `created_at`.
    **Team automations (T80):** the auto-close job reads the latest of `updated_at`,
    the last comment and the last activity row. An imported Backlog or Todo issue
    with an old `updated` date, and no newer comment, is therefore a candidate for
    auto-close on the next hourly run of a team that has `autoCloseDays` set. The
    auto-archive job uses the later of `completed_at` and `updated_at`, and
    `completed_at` is the import time, so imported closed issues are NOT archived at
    once. Chosen fix: no row is faked (no activity kind fits without a migration); the
    answer's `datesSet` makes the page show a warning, and the date option carries a
    hint. An admin who does not want this switches the team automation off for the
    import, or leaves the date columns out.
48. **Comments are read** (CSV header `Comment` or `Comments`, one column per
    comment, as Jira writes; Jira JSON `fields.comment.comments[]`, body text or
    Atlassian document flattened as in a description). The Jira CSV cell
    `<date>;<author>;<text>` is split only when the first part reads as a date;
    any other cell is the whole body. A comment becomes a `comments` row with
    NO parent (no threads), no event, no notification, no document thread row.
    Its author is matched like an assignee (userMap, email, username). **No login
    or user is ever made.** An author who matches nobody leaves `author_id` null
    and the body starts with `<author> wrote:` and a blank line (the name is cut
    to 100 characters); the distinct names are in `unmatchedCommentAuthors` (at
    most 50, never stored apart from the text, never logged). A comment time is
    read like #47 (else the import time). Limits: 50 comments per row, 10,000 per
    file (the rest counted in `commentsDropped`); a body is cut to the table
    limit of 100,000 characters (`commentsCut`); a CSV cell over 64 KiB is the
    existing row error. Comment text is text: a `=` or `@` cell is stored as typed.
    A BARE CSV cell that is only digits is a count column (Jira's `Comments`
    total), not a comment, and is skipped. The rule is limited to that cell: a
    Jira JSON comment with a numeric body (`"2"`) and a dated cell
    (`2024-01-05;bob;100`, text `100`) are kept. A cell such as
    `2024-01-05;fixed;done` reads as date, author `fixed`, text `done` (an ISO date
    counts as a date); any other cell is the whole text. The Jira JSON comment list
    is decoded element by element and keeps at most 50 per issue, so a huge list
    never fills memory; the rest is counted in `commentsDropped`. Jira field names
    are matched case-insensitively, and a `fields` or `comment` value of the wrong
    shape is the same `400` as before. An author text that equals a member's
    username or email matches that member, as an assignee does (a Jira display name
    such as `jane` can match the username `jane`: a display claim, never a permission).
    Comments are create only, so a re-run (skip) never makes a second copy, and
    `updateExisting` adds none. The in-transaction verify (#23a) still counts
    issues and mappings only, not comments.
49. **`dateFormat`** (`auto` default, `dmy`, `mdy`) says how a NUMERIC day and
    month is read (`03/04/2024`, `3.4.2024`, with or without a time). Without it
    only layouts with no ambiguous number are read (ISO, Jira's `12/Mar/24 2:15 PM`,
    RFC 3339); a numeric date is then invalid and counted, never guessed. The
    choice also applies to the due date (`dueDateInvalid`). English month names
    only; a Jira site in another language needs the dates exported as ISO.
50. **Jira JSON custom fields** (`jiraFields.estimate`, `jiraFields.epic`): the
    admin gives the field ids (`customfield_N`, checked against
    `^customfield_[0-9]{1,10}$`, else `400`); nothing is guessed from the file.
    Story points: a number or numeric string, read as `estimate` (#10 rules, bad
    value counted in `estimateInvalid`). Epic link: a key string or an object with
    `key` or `id`; it is the parent when `fields.parent` is empty (as the CSV
    `Epic Link`, #40). An unnamed field, an array or any other shape is empty.
    The custom field values are held per issue at most 64 KiB.
51. **Same counts in every mode.** The preview is the real run rolled back, so
    `datesSet`, `datesInvalid`, `commentsCreated`, `commentsCut`,
    `commentsDropped` and `unmatchedCommentAuthors` equal the import's. `verify`
    mode is unchanged. A test proves the preview and the import agree and that
    the preview writes no comment.
52. **Still not built (follow-up tickets):** attachments, issue links and
    relations (blocks, duplicates), Jira sprints to cycles, Jira XML, the
    `cmd/importer` file command, a saved mapping profile, a comment thread
    structure, state history and `completed_at` from the file, non-English
    month names, and importing comment edits.
53. **Imported issues are not auto-closed at once (LAUN-424, migration 0215).**
    Amends the T80 paragraph of #47. `issues.imported_at` (nullable `timestamptz`,
    no default, no backfill, never in the API, an event or the export) is set by
    `FileImportSetIssueDates` to the import time, on exactly the issues that got
    the file's dates (so `datesSet` and the marker agree). `ListAutoCloseCandidates`
    adds `COALESCE(imported_at, updated_at)` to the latest-activity test, so an
    imported Backlog or Todo issue waits `autoCloseDays` from the import, not from
    the file's old `updated` date; `ListAutoArchiveCandidates` takes it too (no
    change in practice, `completed_at` is already the import time). A later edit,
    comment or activity row still counts as before; nothing else reads the column.
    Issues made by older imports have no marker and keep the old behaviour. The
    Linear importer and the git and webhook paths do not set it. The warning on
    the import page now says what happens. Tests: the close job with an injected
    clock (marker 1, 29 and 31 days old, and no marker), and the import test checks
    the marker on dated and undated rows.
