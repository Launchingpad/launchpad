# T76 decisions (LAUN-274): project dependencies

A project can block another project. The project page lists the edges, the project
list marks them and filters by them, and the API reads and writes them. This note
lists the judgment calls. The wire shapes are in `server/api/openapi.yaml`.

## Model

1. **One table of edges.** Migration 0168 adds `project_dependencies` (`id`, `org_id`,
   `blocker_id`, `blocked_id`, `created_by`, `created_at`). A row says "blocker blocks
   blocked". Both references are composite `(org_id, x_id)` foreign keys to `projects`, so an
   edge cannot join two orgs. A CHECK refuses a self link. A unique index on the unordered
   pair (`LEAST`, `GREATEST`) refuses a duplicate in either direction. `created_by` is
   `ON DELETE SET NULL`. The down drops the table (every edge is lost).
2. **Only "blocks".** The API has two views of the same row, `blocks` and `blockedBy`, as the
   issue relations do. There is no "related" kind.
3. **A project delete takes its edges** (T26): the foreign keys cascade. The other project is
   untouched and the delete emits `project.deleted` only, no per-edge event.
4. **The move registry** copies the table (`ModeCopy`): ids and `created_by` travel as they are.
5. **Migration number.** 0168: renumbered from 0066, then 0096, then 0133, because develop moved past each (develop holds 0167 at the third merge).

## Rules the server holds

6. **No loop, at any length.** An edge that would make A block itself through other projects is
   `409 conflict` (`that dependency would make a loop`). The check is a recursive walk over
   ALL edges, hidden projects included, because a loop through a hidden project is still a
   loop. The answer is a fixed sentence and names no project. It does tell a caller that some
   chain exists; that one bit is accepted (the alternative, checking visible edges only, would
   let hidden loops form).
7. **No duplicate, either direction.** A second edge between the same two projects is
   `409 conflict` (A blocks B, then B blocks A is the shortest loop).
8. **A cap of 50 edges per project**, both directions together, counting hidden ends (a fixed
   number: the answer names nothing). Over the cap is `400 validation_failed`.
9. **One writer at a time per org.** Create and delete take a transaction-scoped advisory lock
   (`project_dependencies:<org>`) FIRST, then lock the project rows (path project, then the
   body project). So the cap and the loop check hold under concurrency and two writers cannot
   deadlock.
10. **Who may write.** Write scope (not admin): the same as a project edit. Both ends must be
    visible to the caller. An agent token may write, as it may edit a project.

## Visibility (T20)

11. **Path vs body.** The project in the path is the usual project rule: hidden or other-org is
    `404 not_found`. The other project is a body reference (`projectId`): unknown, hidden and
    other-org are all `400 validation_failed` with the same text.
12. **Lists hide edges to hidden projects.** `GET .../dependencies` leaves out an edge whose
    other project the caller cannot see: no placeholder, no count. The summary on every
    project (`dependencies.blocks`, `.blockedBy`, `.violated`) counts only edges both of whose
    ends the caller sees. A project with teams is visible when the caller sees one of its
    teams; a project with none is visible to every member.
13. **Delete.** `DELETE .../dependencies/{dependency}` finds the edge only when it touches the
    path project and its other end is visible: else `404 not_found`, nothing written.
14. **The list filter** (`GET /projects?dependency=any,blocks,blockedBy,violated`, a project
    matches any chosen kind) counts only edges whose other end is visible, so a hidden project
    never makes a visible one match. Every query carries a `-- scope:` tag; every route has a
    rule in `teamrules.go` with Test B samples.

## The violated flag

15. **Definition.** An edge is violated when ALL of these hold: the blocked project has a start
    date, the blocker has a target date, the blocked start date is STRICTLY before the blocker
    target date, and neither project is completed or canceled. A missing date means "cannot
    say": not violated. A finished blocker (the work is done) or a finished blocked project
    (history) never flags. Starting on the target date is not a violation.
16. **Computed, never stored, no clock.** The flag is derived in SQL from the dates and the
    state kind on every read, so a date or state change updates it with no job. Nothing reads
    the time. The "predicted end" the ticket mentions needs the finish-date prediction
    (LAUN-306); when it exists it replaces the target date in this one rule.
17. **Both sides show it.** The blocker's page, the blocked project's page and the list show the
    mark. `violated` in the summary counts violated edges on either side.

## Events

18. `project_dependency.created` and `project_dependency.deleted`, entity type
    `project_dependency`, entity id the edge id. The payload holds `id`, `blockerId` and
    `blockedId` only (no name, no date). The event is the LAST statement of the transaction.
    Nothing notifies.
19. **Scope.** All teams of BOTH projects (`ScopeAllTeams` over the union): only a viewer who
    sees every one of those teams reads it, so no viewer learns the id of a project they cannot
    see. When neither project has a team, the event is org-level. This is stricter than the
    "sees either end" rule of the lists: a viewer who sees both ends through different teams
    never receives the live event and sees the edge only on the next read. So the web reads the
    edge list again when the window gets focus (`refetchOnWindowFocus: 'always'`, `staleTime`
    5 s), and refetches it on every `project_dependency.*` event it does receive. The type is in the `kindScopes` table (`ScopeKindAll`,
    `ScopeKindOrg`) and in the backfill "never placed" list (it was always written with a scope).

## Web

20. **Project page.** A Dependencies section: "Blocked by" and "Blocking" lists, a violated mark
    ("Dependency violated", an icon and words, never colour only), a Remove button per edge
    and a form (kind, project, Add dependency). The project choices leave out the project
    itself and every project already linked. A refusal shows a fixed sentence by status; no
    server text reaches the screen.
21. **Project list.** Next to the name: "Blocked by N", "Blocking N" and "Dependency violated".
    A Dependencies filter (any, blocked, blocking, violated) filters in the browser from the
    summary counts, as the other filters do; it is remembered in the view.
22. **Events.** The web refreshes the project lists, details and the edge list on both event
    types. The edge list key is in the `MIXED` set, so a team loss empties it.

## MCP

23. **Two tools.** `list_project_dependencies` (read-only: `project`) returns the same
    `{blocks, blockedBy}` as the API. `save_project_dependency` is NOT read-only (the reviewer
    profile does not list it, and its read-only client refuses it). It adds an edge
    (`project` plus exactly one of `blockedBy` or `blocks`, a project name or id) or removes one
    (`remove: true` with the edge `id`), as `react` adds or removes. Guards: remove needs `id` and
    takes no `blockedBy` or `blocks`; an add takes no `id` and exactly one of the two; a refused
    call never reaches the API. `list_projects` takes `dependency`, passed to the API as is.
    Tool counts in `docs/mcp.md`, `docs/architecture.md` and `docs/features.md` are correct for
    THIS branch (27 in the full profile); other open MRs also change them: reconcile at merge.

## Ticket status

24. **Partly met.** The violated rule uses the blocked start date and the blocker's TARGET date.
    The ticket also says "or predicted end": that needs the finish-date prediction (LAUN-306), so
    it is not built; when LAUN-306 lands it replaces the target date in this one rule.
25. **Left out.** Timeline lines come with the timeline view (LAUN-301). `GET /export` does not
    carry edges.
