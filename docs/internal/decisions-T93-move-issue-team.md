# Decisions T93: move an issue to another team (LAUN-256)

Status: built. Linear lets a person move one issue, or many, to another team.
The issue gets the new team's key and a number there; the old identifier keeps
working. Launchpad had no team field on an update: an issue stayed in its team
for life. The project owner was not asked; the defaults below are the builder's
(standing rule: take the recommended option and record it). Neighbours read:
T20 (team access), T14 (manual order), T15 (activity), T32 (delete issue), T26
(delete team), T44 (git workflow), T80 (archive), LAUN-345 (bulk update).

The migration is 0184 (it was written as 0080 and renumbered when develop's
head reached 0183; the number is final once this ships).

## Routes

1. **One issue.** `POST /orgs/{org}/issues/{issue}/move`, body `{team, version?,
   state?, labels?, cycleId?}`, member scope (`write`; an agent token may
   move, inside its own team access). `s.idem` is mounted AFTER the scope check.
   `200` with `{issue, moved, fromIdentifier, dropped, previous}`.
2. **Many.** `POST /orgs/{org}/issues/bulk-move`, body `{issues[], team}`,
   one to 100 issues (`tracker.MaxBatchIssues`), same shape as
   `bulk-update`: each issue is its own transaction, one failure leaves the
   others alone, `200` with one item per issue in request order
   (`status` is `moved`, `unchanged` or `failed`). A bad request (no issues,
   too many, an empty reference, a missing or unknown team) is refused whole.
3. **No preview (`dryRun`).** The answer reports what was dropped and the web
   offers Undo (#14). A preview needs the same mapping code run twice and a
   second route; Undo covers the need.
4. **Not a PATCH field.** `UpdateIssueInput` stays as it is. A move changes the
   identifier, the rank, the state and the cycle, and emits its own event.

## Access (T20)

5. **The mover sees both teams.** The issue is resolved by the caller's scope
   (path rule): a hidden or other-org issue is `404 not_found`. The target team
   is a BODY reference, so the T20 body rule applies: a hidden, unknown or
   other-org target is `400 validation_failed` "unknown team", the same text
   and statements for all three, so a guess never confirms a hidden team. The
   ticket text says "hidden team is 404"; the existing T20 convention (body
   references are 400, as `POST /issues` and every other body field) wins, and
   no code path tells hidden from missing.
6. **A restricted member is stored as is.** Moving an issue never changes who
   may see which team. After the move the issue is judged by its new team.
7. **The assignee stays**, even when the assignee cannot see the target team
   (T20 L: assigning someone who cannot see the team is allowed, they get no
   mail and no inbox row). The creator stays.
8. **Subscribers who cannot see the target team are removed** (a non-admin
   member with `selected` access and no row for the target team; agents
   follow the same rule). Their count is in `dropped.subscribers`. The rows
   are derived data and the notification path would skip them anyway.
   Undo does not bring them back (#14). A mute (`state = 'muted'`) is such a
   row too: the query removes the rows (followed and muted) of people who
   cannot see the target team and keeps every row of people who still can, so
   a mute survives a move for them (#40).
9. **An archived issue is `409 conflict`** ("restore it first"), like a PATCH
   (T80 #20). An archived target team is `400` ("team is archived").
10. **Same team is a no-op**: `200`, `moved: false`, no version bump, no event,
    no activity. In a bulk move it is `unchanged`, not a failure, so a mixed
    selection works.
11. **`version`** is an optional compare-and-swap: `409 version_conflict`.

## Identifier and number

12. **`issue_aliases (org_id, team_id, number, issue_id)`**, primary key
    `(team_id, number)`, index on `(org_id, issue_id)`. Composite foreign keys
    `(org_id, team_id)` to teams and `(org_id, issue_id)` to issues, both
    `ON DELETE CASCADE`. A move writes an alias for the OLD team and number.
    The alias holds a team id, not a key text: a later team key rename keeps
    working, and a new team that reuses a deleted team's key meets no alias.
    Deleting the old team (allowed once it has no issues, T26) deletes the
    aliases of its moved-away issues: their old identifiers stop resolving.
    That is accepted, and said out loud (#37): the team read counts them and
    the delete dialog and the DELETE answer name the number.
    Deleting the issue deletes its aliases (the
    T32 cascade test stays green).
13. **Resolution.** `resolveIssueID` first reads the live `team.key` and
    `number`; when none matches it reads the aliases, scoped by the issue's
    CURRENT team (the same team predicate as the live lookup). So the old
    identifier works everywhere the new one does: every `{issue}` path, the
    `parent`, `placeAfter`, relation and filter references, MCP `get_issue`
    (the MCP server only forwards the reference to REST). An alias never
    shadows a live issue: a number is held by an issue row or by an alias,
    never both, because the counter only grows and a number is reused only by
    the issue that held it (#15). Chains work: `A-1` to `B-5` to `C-9` leaves
    two aliases; each points at the issue, not at the next alias.
14. **Undo is a move back.** The response holds `previous`
    (`teamId`, `stateId`, `labelIds`, `cycleId`). The web sends
    `POST .../move {team: previous.teamId, state, labels, cycleId}` for each
    issue. `state`, `labels` and `cycleId` override the mapping (#17 to #19);
    each is checked against the target team like a PATCH (`400` when it
    does not belong). Undo restores the state, the labels and the cycle that
    still exist. It does not restore removed subscribers and it does not undo
    later edits. It is one more move: a new version, activity row and events.
15. **A move back reuses the old number.** When the issue already has an
    alias in the target team, the lowest such number is reused and that alias
    row is deleted: `A-1` to `B-5` and back is `A-1` again, and `B-5` becomes
    the alias. Otherwise the number comes from `NextIssueNumber` (the team's
    counter row lock, the same path as `CreateIssue`). Only this issue ever
    held a number it left, so the reuse cannot collide. The counter itself only
    grows (T32 #6).
16. **Locks**, one order: the rank locks of BOTH teams in team id order, then
    (only when a number is allocated) the counter row, then the issue row
    `FOR UPDATE`. `CreateIssue` takes rank lock then counter, so two moves in
    opposite directions, a move and a create, and two moves into one team cannot
    deadlock or take the same number. The parent lock is not needed (the parent
    link is not touched). The cycle lock of T27 is not taken: clearing
    `cycle_id` is a row write under the issue lock, like a PATCH with
    `cycleId: null`.

## What follows the issue, what does not

17. **State.** Mapped to the target team in this order: a state with the same
    name AND type; else the first state of the same type (by position); else the
    team's default state (`default_state_id`), else its first backlog state.
    An archived state is never chosen. A `state` in the body overrides it. The
    timestamps follow `stateTimestamps` (same type keeps them). A state change
    row is written (`from` the old state, `to` the new one, source `api`) so
    cycle-time reports stay continuous. The mapping is reported by
    the new `issue.state`; `dropped` has no entry for state.
18. **Labels.** An org label stays. A label of the source team is replaced by
    the label of the same name (case-insensitive) in the target team, else by an
    org label of that name (the team label wins, as in T21 #4); with no match
    it is dropped and listed in `dropped.labels` (`id`, `name`). Remaps and
    drops are written as `labelRemoved` / `labelAdded` activity rows.
19. **Cycle.** A cycle belongs to one team: `cycle_id` is cleared and the cycle
    is listed in `dropped.cycle` (`id`, `number`, `name`). A `cycleId` in the
    body (the undo) must be a cycle of the target team.
20. **Project, milestone, estimate, priority, due date, assignee, creator,
    parent, relations, comments, attachments, reactions, subscriptions of
    members who see the target team, MR links, activity and state history
    stay**, untouched. A project spans teams (T20 #36), so it is kept even when
    its team list does not hold the target team. `created_at` stays;
    `updated_at` moves.
21. **Sub-issues stay where they are.** The parent link is by id and may cross
    teams (T20). Moving a parent does not move its children; a bulk move can
    name them. The issue's own children keep their parent link.
22. **Rank.** The issue goes to the top of its new column
    (`topRank(target team, state)`), like a new issue (T14).
23. **Saved views and filters** hold ids and keys of what they filter. A view
    that filters on the old team stops matching the issue; that is the filter's
    truth, not a redirect. (A filter by the identifier text goes through the
    search shorthand, #26.)
24. **Branch names.** The stored `gitBranchName` is computed on read from the
    live key and number, so it changes. The OLD branch, MR and commit text keep
    the old identifier; they link through the alias (#25).

## Git, search, notification

25. **Git links.** `FindIssuesByKeyNumber` (the webhook candidate query) also
    matches aliases and returns the identifier the MR NAMED, which is the key
    the Go code looks up in the "may move" map. The refs' key filter now
    accepts any team key of the org (an old key can be the key of a team the
    repository is not mapped to); the issue's CURRENT team must still be the
    repository's team (`onlyTeam`), so the T20 webhook guard is unchanged. An
    issue named by both its new and old identifier is processed once (the
    stronger "may move" wins). The MR link row, the link attachment, the
    activity and the issue event carry the CURRENT identifier.
26. **Search shorthand** (`LAUN-113`, `#laun-113`, `113`). The "names a ticket"
    match also matches an alias (old key and number), and that row sorts first
    like a live match. A bare number matches an alias number in any team the
    other filters allow.
27. **Notifications.** An inbox row and a mail hold the issue id; their link is
    built from the live row at read time. Old mails and old links with the old
    identifier resolve through #13. The new event is ignored by the consumer
    (#29): a move notifies nobody.

## Events (T20 #53 to #60)

28. **Two events, not one with two teams.** `issue.moved` (entity `issue`),
    scope any-of ONE team each, the LAST two statements of the transaction:
    - `direction: "out"`, scope the OLD team, payload
      `{id, identifier (old), teamId (old), version, direction}`;
    - `direction: "in"`, scope the NEW team, payload
      `{id, identifier (new), teamId (new), version, direction}`.
    A viewer of one team learns that the issue left or arrived and never reads
    the other team's id or key (a single event with both team ids would name
    the hidden team to the viewer of one). A viewer of both reads both and
    refetches once. Ids and the identifier only: no title, body, state name or
    label name. The web refreshes the issue lists, the open details, counts and
    cycle progress on either direction.
29. **Consumers.** The notification consumer and the chat poster act on
    `issue.created`, `issue.updated` and comment events only, so `issue.moved`
    is ignored: no mail, inbox row or chat post. Webhooks of a team (LAUN-312,
    not in this branch) that forward by scope get the `out` event on the old
    team and the `in` event on the new one; because each event holds one team,
    the "cross-team events are dropped" rule never applies. When that work
    lands it must list `issue.moved` in its event kinds.
30. **No `issue.updated`.** A move changes `team`, the number, the state, the
    cycle and the labels in one row write; a single `issue.moved` pair says so.
    The rebalance (`rebalanced`) is not used: the top rank needs no
    renumbering.

## Activity (T15)

31. **Activity kind `team`** (the check on `issue_activity.kind` gets one
    more value in migration 0184): `from` and `to` are
    `{id, key, name, identifier}` snapshots made at write time. At read time
    a snapshot of a team the reader cannot see is `null`, like a hidden parent
    or cycle (T20 #43): a reader of only the new team sees "moved from
    another team".
32. **Agent reads.** No MCP tool is added in this change (see follow-ups);
    `get_issue` with an old identifier works. `save_issue` tells an agent that
    gives `team` on an update to use the web app or `POST /issues/{issue}/move`
    (#41).

## Web

33. **Move dialog.** A "Move to team" button in the issue toolbar (that page
    has no options menu, T32 #10; not shown on an archived issue or when the
    person sees one team only) and a "Move to team" button in the bulk bar
    (the selection bar of the issue lists and boards). Both open one dialog: a
    team select from `useTeams()` (the caller's teams only), without a team
    every chosen issue is in already. Success shows a toast for 10 seconds with
    the new identifier (a count for a bulk move), the first note of what was
    dropped, how many failed, and Undo. A failure shows a fixed sentence for
    the status and keeps the dialog and the selection. The bulk bar has no
    hotkey.
34. **The old URL redirects.** The issue page asks for the identifier in the
    URL; when the server answers with another identifier, the page replaces
    the URL with the new one (no history entry).

## Review round (LAUN-256, two reviewers)

35. **A moved issue's history holds the old team's names (T20 #23, #43).**
    `include=stateHistory` reads the team of the from and to state. A reader
    who cannot see the team of a state gets: a row INTO such a state is left
    out (it is the old team's history); a hidden FROM state reads `null`
    (`fromStateId`, `fromStateName`), like a creation row. An all-teams reader
    sees every row. The activity rows a move writes were checked one by one:
    `team` (null by team, #31), `cycle` (null by team, T20 #43) and
    `labelRemoved` / `labelAdded`, which had no rule: a label snapshot is
    now null for a restricted reader when the label has a team the reader
    cannot see (`ListVisibleLabelIDs`: org-wide labels and visible teams'
    labels stay). A label that no longer exists is null for such a reader too
    (it fails closed, like the other kinds). The state row of the move itself is
    the state change row of #17 and follows the first rule.
36. **A writer that took the OLD team's rank lock.** After `LockIssue`, a
    write that locked a team before the row re-checks that the issue is still
    in that team. `UpdateIssue` (a placement or a state change) and
    `DeleteIssue` answer `409 conflict` ("the issue was moved to another team:
    re-read it and retry"); a git event (`linkAndMove`) skips that issue, as
    `autoCloseIssue` does, because the repository may not map the new team (the
    delivery is not lost: the provider's next event or the backfill links it).
    `updateLinks` already fails closed ("changed team during the lock"). The
    race is tested by holding the rank lock in a test transaction, moving the
    row in SQL and releasing it (`TestMoveIssue_WritersThatReadTheOldTeamGet409`);
    the git path has no such test (limit: its guard is the same line).
37. **Deleting a team ends old identifiers.** The cascade is kept (#12), but it
    is no longer silent: `Team.oldIdentifierCount` (read and list) counts the
    aliases that point at the team; the delete dialog names the number; the
    `204` of `DELETE /teams/{team}` carries the header
    `Launchpad-Old-Identifiers-Ended`. No refusal: an empty team with a
    stale alias is a normal delete. Tested after the delete: the old
    identifier is `404`, the new one still opens the issue.
    A second effect, found by that test: a moved issue keeps its state
    history, and `issue_state_changes` names the old team's states by foreign
    key, so the delete failed with a 500. The delete now removes the rows INTO a
    state of the team (`to_state_id` is required) and nulls the `from` of the
    rows OUT of one (it reads like a creation row), inside the delete
    transaction, before the team row goes. That is history of a team that no
    longer exists; the issue and its other history stay.
38. **Bulk toast.** The toast sums what was not carried over across all moved
    issues: "Not carried over: 7 labels, 3 cycles, 2 subscribers."
39. **The alias invariant has a guard in the database.** "An alias and a live
    issue never share (team, number)" is a trigger on `issues`
    (`INSERT` or `UPDATE OF team_id, number`, migration 0184): a row that takes
    a number an alias of ANOTHER issue holds fails with `unique_violation`.
    The importer, the explicit-number paths and any future writer are covered.
    The move itself frees a number first (a move back deletes the alias), so it
    passes. Limit: the importer then fails that row with a database error
    instead of skipping it; this needs an import into a team that moved issues
    out, with a Linear number the team once held (rare; follow-up if it shows).
40. **Mutes** are kept for people who still see the issue (#8). The count
    `dropped.subscribers` counts followed and muted rows removed.
41. **MCP.** `save_issue` (update, `team` given) answers: "this tool cannot move
    an issue to another team: use the web app, or POST /issues/{issue}/move";
    the `team` argument text says so; `docs/mcp.md` has the line. An MCP move
    tool stays a follow-up.
42. **Text is not rewritten.** `LAUN-12` written in a title, description,
    comment, branch name or commit message stays as written. The search
    shorthand and the page redirect (#26, #34) find the issue by the old
    text, and the old identifier resolves (#13) until its team is deleted
    (#37).
43. **An old key resolves for a reader of the new team even when the old team
    is hidden from them** (F4). Reading `ORB-12` shows the issue the reader can
    see; it does not show that `ORB` exists or what is in it. The answer
    needs a guessed key and number, and the issue is the reader's own. A
    hidden issue is `404` for both its identifiers.
44. **Merge order of the migrations (this one and the Triage migration, LAUN-281).** Both rebuild
    `issue_activity_kind_check` from the live constraint (a `DO` block adds
    its own kind with `regexp_replace`; the down removes only its own kind), so
    the CHECK holds every kind whichever merges first.
    `TestMigrateUpDownUp` passes with each alone.
45. **LAUN-291 (search, !321)** builds its own ticket match in `search.go`. It
    must add the alias branch of #26 when it merges (the MR text of this change
    says so, and a follow-up ticket holds it).

## Not built

No MCP tool, no preview, no cycle or project mapping, no move of sub-issues
with the parent, no restore of subscribers, and no "keep the old team's number
when the other team has the same key" (keys are unique per org). See the
follow-ups in the merge request.

## Follow-ups built (LAUN-378)

46. **MCP `move_issue`** (write tool, never in `readonly`; `POST .../move` with
    `team`, optional `version`, `state`, `labels`, `cycleId`). `save_issue`
    still refuses `team` on an update, and its text now names `move_issue`.
    A hidden team and a made-up team answer alike (T20 #5); a hidden issue is
    `404`. Amends #41 and "Not built".
47. **`GET /search` matches old identifiers** (#26, #45): the ticket shorthand
    (`ORB-12`, `#orb-12`, `12`) also matches `issue_aliases`, sorts first as
    `matchedIn: identifier`, and the hit shows the CURRENT identifier. The
    alias branch only names candidates; the T20 team predicate and the `team`
    filter still apply to the row, so a hidden issue adds no hit by either
    identifier.
48. **The importer skips, never errors, on an alias number** (amends #39): a
    row whose `(team, number)` an alias holds is skipped (`skip` count). When
    the alias belongs to the issue the importer already mapped, the mapping
    stays and its comments, relations and attachments are still written; when
    it belongs to another issue, the row and what hangs on it (state changes,
    comments, relations, attachments) are skipped. A live number held by an
    issue the importer did not make is still an error.
49. **The git skip path has a race test** (amends #36):
    `TestMoveIssue_GitEventSkipsAnIssueMovedWhileItWaited` holds the old team's
    rank lock, sends a PR event, moves the row in SQL and releases: no link,
    no state move, answer `200`.

50. **Known storage cruft** (amends #48): file uploads of an import run before the alias skip is
    known, so the files of a skipped issue can leave orphan objects in the store.
    No code change; the rows are not written.

Still open: hotkey and board-card menu, dry-run preview, carrying sub-issues,
and the LAUN-312 webhook event kinds.

**Delegate (LAUN-389, T104 #17).** The move keeps the issue's delegate only while the delegate agent sees the target team (the check is in the `MoveIssue` statement); else the delegate is cleared in the same statement and a `delegate` activity row is written. The `issue.moved` events are unchanged. A bulk move does this per issue.
