# T80 decisions (LAUN-257): team automations, the archive view, manual archive

Two per-team automations (auto-cancel stale issues, auto-archive closed issues),
a team archive page, and a manual archive and restore. This note lists the
judgment calls. The wire shapes are in `server/api/openapi.yaml`. Migration 0070
(the number was kept free for this change: the lower numbers belong to open
merge requests, and this change merges after them).

## Settings

1. **Two columns on `teams`, NULL is off.** `auto_close_days` and
   `auto_archive_months`. Both are off by default; an existing team stays off.
   They are in the team PATCH (`autoCloseDays`, `autoArchiveMonths`; `null`
   turns one off) and in the team read. Admin scope, like every team setting.
   The change is `team.updated` with the FIELD NAME in `changes`, never the
   value. A PATCH that changes nothing writes no event. The columns are written
   by their own query (`UpdateTeamAutomation`), called from `UpdateTeam` next
   to `UpdateTeamSettings`, so the settings query other work edits stays as it
   is.
2. **Fixed sets.** Close after 30, 60, 90 or 180 days. Archive after 1, 3, 6 or
   12 months. Another value is `400 validation_failed`. The database CHECK only
   bounds the number (1 to 3650 days, 1 to 120 months); the sets are the
   application's rule, so a later change adds a value with no migration.

## Auto-cancel (the setting is `autoCloseDays`; the move is to Canceled)

3. **What closes.** An issue that is not archived, in a state of type `backlog`
   or `unstarted` (Backlog, Todo), with no activity for the whole period. The
   rule is conservative on purpose: `triage` issues wait for a person to
   decide, `started` issues are work in progress, and closed issues are done.
4. **What "no activity" means.** The latest of: `updated_at`, the newest comment
   and the newest `issue_activity` row. The issue is stale when that time is at
   or before `now` minus N days (at or before: an issue exactly N days old
   closes). A subscription, a mute, a reaction or a follow changes none of
   these, so notification noise never keeps an issue open and never closes one.
5. **Exclusion: an open sub-issue.** An issue with at least one non-archived
   sub-issue whose state type is not `completed` or `canceled` is skipped. The
   reverse (a child of an open parent) is NOT an exclusion: the ticket's "an open
   parent or open sub-issue" is read as "an issue that is an open parent". The
   other reading would leave a whole stale tree open for ever (the leaf waits
   for its parent, the parent for its leaf). The leaves close first; the parent
   closes on a later run when it is stale itself.
6. **Target.** The first active state of type `canceled` of the team by
   position (the default workflow: Canceled). A team with no active canceled
   state is left alone (no error). The ticket said "a chosen canceled state";
   one fixed target keeps the setting to a number. A later ticket can add a
   state picker.
7. **What a close writes** (the rows of any system move, T44 #5): the issue
   `version` + 1, `updated_at`, `canceled_at` = the run's `now` (the injected
   clock), the card goes to the top of the target column, an
   `issue_state_changes` row with `source = 'system'` and no actor, and one
   `issue.updated` event: `changes: ["state", "sortOrder"]`, `source: "system"`,
   `reason: "auto_close"`, no actor, ids and the identifier only (no title, no
   text), scoped to the team. The event is the LAST statement of the issue's
   transaction. The state history on the issue shows it as a system change.

## Auto-archive

8. **What archives.** A non-archived issue in a state of type `completed` or
   `canceled`, whose closing time is at or before `now` minus N calendar
   months (month end clamped, `subMonths`: Mar 31 minus one month is Feb 28 or 29, never Mar 3), with no open sub-issue (same test as #5). The closing time is the
   later of `completed_at` / `canceled_at` and `updated_at`, so a restore or any
   later edit starts the wait again (a restored issue is not archived again at
   the next run). An auto-close sets `canceled_at`, so its wait starts at the
   close.
9. **No notification.** A run notifies nobody. The notify consumer returns at
   once for an `issue.updated` whose payload `reason` is `auto_close` or
   `auto_archive`: no inbox row, email, push, chat post or personal webhook. A
   bulk close would otherwise flood every assignee and every channel. The web
   still refetches from the change feed. (A manual archive or restore has an
   actor and a different reason; it follows the normal rules.)
10. **What an archive writes.** `archived_at` and `updated_at` = `now`, `version`
    + 1, an `issue_activity` row of kind `archived` (source `system`, no actor;
    migration 0070 adds the kinds `archived` and `unarchived` to the CHECK), and
    `issue.updated` with `changes: ["archivedAt"]`, `reason: "auto_archive"`,
    ids only, last in the transaction. No new event type: the web and the
    feed readers already handle `issue.updated`. An archive does not move the
    issue: cycle, parent and state stay.

## Archive view and manual archive

11. **The archive page.** `/{org}/team/{KEY}/archive`, a sidebar link under each
    team. It uses `GET /issues?team=KEY&archived=true` (a new `archived` filter:
    only archived issues; it wins over `includeArchived`) with the existing
    `query` title search, newest first, 50 per page. Read scope. A hidden team is
    "Team not found", as everywhere (T20). Migration 0070 adds a partial index for
    it. Each row has a Restore button.
12. **Manual archive and restore are member scope** (write, not admin): any
    member can archive or restore, as any member can close an issue. Agents may
    too. `POST /issues/{issue}/archive` takes only a completed or canceled issue
    with no open sub-issue (`400 validation_failed` otherwise); `POST
    /issues/{issue}/unarchive` clears `archived_at`. Both answer the issue; a
    repeat is `200` with no version bump and no event. Both write the timeline row
    (`archived` / `unarchived`, source `api`, the actor) and `issue.updated` with
    `changes: ["archivedAt"]` and `reason` `archive` or `restore`. A hidden or
    other-org issue is `404` (rules in `teamrules.go`). No `Idempotency-Key`
    (a repeat is a no-op). No MCP tool.

## The job

13. **One pass per interval.** `RunTeamAutomationJob` runs at boot and then every
    hour (`CycleJobInterval`), on the server's background context, like the cycle
    job (T3 #9, #10). A pass reads the teams that have a setting on
    (`ListAutomationTeams`, archived teams left alone), then for each team closes
    first and archives second.
14. **Locks and idempotency.** Every issue is its own transaction: the team's
    automation advisory lock (`devops:team-automation:<team>`), then for a close
    the team's rank lock (the order of T14 #10), then the team (re-read, so a
    setting turned off since the list stops the run), then the issue row
    `FOR UPDATE`, then the candidate test AGAIN for that one issue. An issue that
    changed since the list is skipped. Two instances, a restart or a repeated run
    never change an issue twice. Manual archive takes the same advisory lock.
15. **Cap per run.** At most 200 issues per team, per kind and per run
    (`DefaultMaxAutomationPerRun`); the oldest go first. The cap is not an
    error: the next run continues. A failed issue is logged and collected; the
    other issues and teams still run.
16. **Scope.** Every candidate query carries the team id and the org id, so a
    team with the setting off, another team and another org are never read. The
    job has no caller, so its queries are `-- scope: system`; the access rules of
    T20 apply to every person-facing route above.

## Web

17. **Settings, Teams, Automations.** A column with a summary and an Automations
    button (admin) that opens a dialog: a checkbox and a select for each
    automation. Turning the close automation on, or choosing fewer days, shows a
    warning step first ("every Backlog or Todo issue with no activity for N days
    is canceled at the next run; nobody is notified") and sends nothing until
    the admin confirms. The archive setting needs no warning: an archived issue
    is restorable.
18. **The warning step has a count and an archive warning (fix round).** The
    confirm text says: up to 200 issues per hour until none are left; each is
    a SYSTEM move to Canceled in the issue history; nobody is notified; reopen
    by hand. It shows a read-only UPPER BOUND ("up to N issues match", or "250
    or more"): the open-type issues of the team with `updated_at` older than the
    cutoff, from `GET /issues?team&stateType&updatedBefore&limit=250` (a new
    `updatedBefore` filter). It is an over-estimate: a comment or an activity row
    also keeps an issue open on the server. The same step, with its own count,
    shows when the archive setting is turned on or shortened. The wording is
    "cancel" for the move everywhere; the field name `autoCloseDays` stays.

## Fix round (review)

19. **An open merge request keeps an issue open.** The cancel query skips an
    issue with a `mr_links` row in state `opened`. A later merge would not
    reopen a canceled issue (T44 moves forward only), so the job leaves such an
    issue alone. A merged or closed link does not block.
20. **An archived issue is read-only, except comments.** `PATCH /issues/{issue}`
    (and so bulk update) on an archived issue is `409 conflict`, "the issue is
    archived: restore it first". Archive, restore and the job do not go through
    that path. Comments, reactions and relations stay allowed: a note on an old
    issue is harmless, and it must not change the archive view's order. The
    archive view is therefore ordered by `archived_at` (newest archive first;
    `orderBy=archivedAt`, the default with `archived=true`, refused without it),
    which the partial index serves; `updated_at` plays no part. (Pages #11 and
    the page text follow this.)
21. **Month arithmetic** is in Go (`subMonths`) with the month end clamped: Mar
    31 minus one month is Feb 28 (29 in a leap year), never Mar 3.
22. **The archive action is on the issue page.** A completed or canceled issue
    has "Archive issue" and an archived one "Restore issue" in the issue page
    tool row (write scope; a 403 shows "Write access is needed"). The sidebar
    Archive link is named `<KEY> archive`.
23. **Cap starvation.** The oldest candidates go first, so a team with more than
    200 candidates is worked through in order, one cap per run; nothing starves
    because a candidate that is not taken stays a candidate. A team that reaches
    the cap writes one log line with the counts (kind, team id, cap).

## Limits (read before relying on it)

24. Canceling a stale issue that BLOCKS others silently unblocks them: the
    relation stays but an open blocker no longer counts. The job does not look
    at relations.
25. The job writes through `UpdateIssue`-level queries, not the code path that a
    person's state change takes, so it does NOT trigger the sub-issue
    automation (LAUN-259, T74): a child that is auto-canceled does not cascade to
    its parent.
26. A canceled issue that has an open merge request is skipped (#19); one with a
    merged request is canceled.
27. No dry-run list of the matching issues (only the upper-bound count), no
    per-issue opt-out (an edit or a comment keeps an issue open), no MCP tool
    for archive, and a due date or a priority never excludes an issue.
28. **Archive removes issues from the aggregates.** The planning queries count
    only non-archived issues (`archived_at IS NULL`), so after the archive wait
    the issues leave project, milestone and cycle progress counts. A fully done
    project then reads 0 total. This is by design for now. Follow-up: count
    archived issues in the aggregates.
29. **Known limit: error-slot starvation.** A candidate that errors on every run
    keeps its place among the oldest 200 and uses a slot of the cap each run. A
    team with 200 such issues would stall. The error is logged and the other
    issues still run; there is no skip list yet.
