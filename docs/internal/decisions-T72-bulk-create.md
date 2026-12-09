# T72 decisions (LAUN-267): create several issues at once

One call creates up to 50 issues of one team, with shared properties; the web
app turns a pasted list, or the checklist of a description, into that call. No
schema change (no migration). The wire shapes are in `server/api/openapi.yaml`.

## API

1. **Route.** `POST /issues/bulk-create`, write scope, `Idempotency-Key` mounted
   AFTER the scope check (`r.With(write, s.idem)`), as for `POST /issues`. The
   answer is `201 {items: [Issue]}` in request order (ids and identifiers
   included). A replay of a key returns the stored answer and creates nothing.
2. **Cap: 50 issues** (`tracker.MaxBulkCreateIssues`). The bulk update (LAUN-345)
   takes 100; a create does more work per item (counter, rank, labels, state
   history, event). 0 or more than 50 is `400 validation_failed`.
3. **One transaction, all or none.** This differs from `bulk-update` (per-issue
   results) on purpose: the ticket asks for one transaction, a half-made
   checklist is hard to retry, and a retry of a partly made list would
   duplicate. The first bad item refuses the whole request with `400` (or the
   code the single create gives) and writes nothing; the message names
   `issues[i] (item N)` (0-based index, then the 1-based item). A database failure
   is `500`, with nothing written. A test hook (`afterBulkInsert`) fails an item after
   earlier inserts: no issue, no event, and the counter is not advanced.
4. **Same code as the single create.** `CreateIssue` was split: `insertIssue`
   is its transaction body. Both routes use it, so the checks, the numbering
   (`issue_counters`), the rank, the state history and `issue.created` are the
   same. One `issue.created` event per issue, each the LAST statement of its
   insert (the events stay in one transaction, so they commit together).
   **Order.** The single create puts an issue at the top of its column, so a loop
   would show A, B, C as C, B, A. `rankPlan` fixes it: the first item takes the
   top rank minus (N-1) steps, item i the first rank plus i steps. The list and
   the board read A, B, C from the top, above the older issues, while the
   numbers ascend in request order (A = n, B = n+1). A test reads the ranks and
   the manual-order list, flat and under one parent.
   **Fan-out.** Each issue notifies as a single create does: one `assigned`
   notification per issue to a shared assignee, and one chat post per issue per
   ticked chat service, up to 50 (the same as the bulk update; a digest is a later
   ticket). There is no depth limit on `parentIndex` nesting (the same as PATCH).
   A non-admin cannot delete what they created (T32), and the bulk create has no
   undo: the success toast says "Bulk-edit the list to change them".
5. **One team per request.** `team` is a shared field, not per item. This keeps
   the lock order of the single create (team rank lock, then the counter row):
   two bulk creates in two teams in opposite order cannot deadlock.
6. **Shared properties, per-item title.** The shared fields are those of
   `POST /issues` except title and description: `team`, `state`, `priority`,
   `estimate`, `assignee`, `labels`, `parent`, `projectId`, `milestoneId`,
   `cycleId`, `dueDate`. An item has `title`, optional `description` and
   optional `parentIndex`. Per-item priority or assignee are not offered (a
   later ticket may; the single create or an update does it today).
7. **Nesting.** `parentIndex` is the 0-based index of an EARLIER item (a later
   or equal one is `400`); it wins over the shared `parent`. This gives a list
   of any depth in one call and no cycle is possible (a parent is always made
   first). The shared `parent` makes every item without `parentIndex` a
   sub-issue of an existing issue ("sub-issues of the open issue").
8. **Team access (T20).** The rule is a `bodyRule` for the same fields as
   `POST /issues` (`teamrules.go`). A hidden or other-org team, parent, project,
   milestone, cycle, state or label is `400 validation_failed`, as a made-up
   one (a body reference); Test B samples cover every field. Another org's
   admin gets `404` on the route. No new query, so no new `-- scope:` tag.
9. **Logs.** Nothing logs a title or a description.

## MCP

10. **`create_issues`** (write tool, full profile, not in the reviewer profile):
    `issues` (items with `title`, `description`, `parentIndex`), `team` (default
    `LAUNCHPAD_TEAM`), `parentId`, `state`, `priority`, `assignee` (resolved as
    in `save_issue`), `labels`, `project` (resolved to an id), `dueDate`. It calls
    the one REST route. The golden file is updated. It has no `estimate`,
    `milestone` or `cycle` field, by design (a later ticket may add them). The MCP
    client sends no `Idempotency-Key` on any POST (it has no support for one), so
    a retried `create_issues` after a lost answer can make a second batch; this
    is the same as `save_issue` and is not reworked here.

## Web

11. **A new dialog, not the New issue dialog.** `BulkCreateDialog.tsx` has its own
    small store (`bulkCreateStore.ts`), so `CreateIssueDialog.tsx` and
    `ui-context.tsx` are untouched (LAUN-266 changes the New issue dialog). The
    hook-ins are one line in `Shell.tsx`, one palette command ("Create several
    issues") and one button on the issue page.
12. **Parsing is on the client** (`lib/bulkList.ts`): one issue per non-blank
    line; a list marker (`-`, `*`, `+`, `1.`) and a checkbox (`[ ]`, `[x]`) are
    removed; a line indented deeper than the line above is a sub-issue of the
    nearest line with less indent (a tab counts as 4 spaces, a no-break space as
    1). Checked checklist lines (`- [x]`) are done work: they are SKIPPED and
    counted. Heading lines (`#`) and code fences with their content are skipped
    too. The hint says what was skipped. The dialog shows the item count and the
    number of sub-issues, and refuses more than 50 or a title over 500 characters
    (naming the line) before it sends. A server error that names `issues[i]` is
    shown as "line N" of the pasted text (the parser keeps the source line).
    **Idempotency-Key.** It is tied to the request body: the same body keeps the
    key after a network error, a 5xx or an unknown outcome (a retry cannot make two
    batches); a changed text or field, or a 4xx refusal, takes a new key.
13. **Checklist to sub-issues.** On an issue page, "Sub-issues from checklist"
    opens the dialog with the UNCHECKED checklist lines of the description
    (`- [ ] text`) as the text, and the issue as the shared parent. The
    indentation of a nested checklist is NOT kept: the lines come out flat (the
    person can indent them in the box). The person
    deletes the lines they do not want ("selected lines"); checked lines are
    done work and are left out. The description is never changed.
14. **Shared properties in the dialog**: team, status, priority, assignee (plain
    selects). Labels, project, cycle and the rest are not in the dialog (the
    API takes them); each can be set in the list afterwards with the bulk edit.
15. **Undo.** The board and list undo (LAUN-236) is not fed by a bulk create.
    docs/architecture.md, docs/mcp.md and docs/features.md say 27 tools (26 + `create_issues`). Develop reached 30 tools (LAUN-315), so the merged full profile has 31.
    The open MRs !289, !286, !287, !288 and LAUN-276 also change that count: it
    needs a reconcile at merge.
16. **What's new** has an entry (T52 #10).

## Merge order

17. No migration. The change touches `teamrules*_test.go`, `openapi.yaml`,
    `CommandPalette.tsx`, `Shell.tsx`, `IssueDetailPage.tsx` and `queries.ts`
    lightly; a conflict with an older open MR is a rebase of one hunk.
