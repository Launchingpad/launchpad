# T103 decisions (LAUN-263): recurring issues

A team keeps schedules. A job makes one issue per due time from a schedule.
This note lists the judgment calls. The wire shapes are in
`server/api/openapi.yaml`.

**Migration order.** The migration is `0197_recurring_issues` (renumbered from 0086
when develop reached 0196). Numbers are contiguous; it follows 0196.

## Model

1. **Templates (LAUN-255) are not on develop, so a schedule owns its fields.**
   The ticket says "needs templates". That work is an open branch. A schedule
   row holds the fields of the issues it makes: title, description, priority,
   estimate, assignee, and "due after N days". No link to a template table, so
   this change does not wait for it and does not conflict with it. A later
   ticket can add "pick a template" to the create form, which only fills these
   same fields. Why: one table, no cross-branch dependency.
2. **One table, `recurring_issues`, in `internal/move/registry.go` as `ModeCopy`.**
   Composite `(org_id, team_id)` foreign key to `teams`, `ON DELETE CASCADE`: a
   deleted team takes its schedules. The creator and assignee are `ON DELETE
   SET NULL`. The issues a schedule made never point back to it, so a delete
   or an edit of a schedule never touches them ("edits to the template do not
   change issues already made").
3. **Frequencies: daily, weekly, monthly, with "every N".** `interval` is 1 to
   365 days, 1 to 52 weeks, 1 to 12 months, checked on the server (the CHECK
   only bounds 1 to 365). "Custom" is an interval above 1. Weekly repeats on
   the weekday of `startDate`; monthly on its day. Every due date is counted
   from the start date, never from the previous date, so a monthly 31st gives
   Feb 28 (29 in a leap year) and then Mar 31 again.
4. **Humans only, no agents (`403`).** A schedule runs with nobody watching;
   an agent token must expire (T10), so an agent could not own it. No MCP tool
   in this change.
5. **Limit: 50 schedules per team** (`400 validation_failed`, under the team
   row lock so two creates cannot both pass).
6. **Not copied:** labels, state, parent, project, cycle. A new issue gets the
   team's default state and no labels. Why: the form stays small; a follow-up
   can add labels. A cycle or project would be stale after a month.

## Time

7. **The team time zone is the team's cycle time zone** (`teams.cycle_timezone`,
   default Europe/London). There is no other team time zone. An unreadable
   value falls back to UTC; it never stops the job.
8. **Due time is 00:01 local.** The instant is computed with the wall clock in
   the zone, so DST moves the UTC instant, not the local time.
9. **The first issue comes at the first due time strictly after now.**
   `startDate` defaults to today in the team zone. Creating a schedule at 10:00
   with start today makes the first issue at 00:01 tomorrow, not at once.
10. **Linear's "after the previous one's due date passes" is not modelled.** The
    next issue is made on the calendar, whether or not the previous issue is
    done. `dueInDays` sets the new issue's due date.
11. **A change of the schedule, or a resume, moves the next due time to the first
    one after now.** A paused spell is never caught up.

## The job

12. **Runs at boot and every five minutes** (`RecurringJobInterval`), so an issue
    appears within minutes of 00:01. The start list is an indexed query on
    `next_run_at` for schedules that are not paused. Cap: 500 schedules per run;
    the rest wait for the next run.
13. **Once per due time, like T30.** Each schedule is its own transaction. The row
    is taken with `FOR UPDATE SKIP LOCKED` and re-tested (still due, not
    paused), so two instances, a restart or a repeated run never make a second
    issue for one due time. The schedule moves to its next due time BEFORE the
    issue is made, so the `issue.created` event stays the LAST statement of the
    transaction. If the issue fails, the whole transaction rolls back: the
    schedule stays due and the next run tries again.
14. **No burst after downtime.** If several due times passed (server down), the
    job makes ONE issue and moves to the first due time after now.
15. **The normal creation path.** The job calls `createIssueTx`, the body of
    `CreateIssue` moved into a function that takes the caller's transaction and
    returns `(id, pendingEvent, error)`; the caller emits the event last. This is
    EXACTLY the shape and the text LAUN-278 (project templates, !329) uses, copied
    from its branch, so whichever merges second is a clean merge: if git reports a
    conflict in `issue_write.go`, take either side (they are identical). The job
    passes the assignee as a USERNAME in `CreateIssueInput.Assignee`, as a caller
    would, so triage rules (LAUN-282), which run inside the create path for these
    issues, treat it as caller-set (`assignee byCaller`). A rule may still move or
    label a job-made issue; that is the rule's job. So
    the number, the rank, the state history and `issue.created` (with the
    creator as the actor) are exactly those of a person's issue, and the
    notification consumer sees an ordinary issue. Nothing in `tracker` imports
    `notify`.
16. **The creator is re-checked at every run, with the creator's OWN standing.**
    The job loads the creator's real org role and team access the way the auth
    layer does (`GetMembership`, `ListMemberTeamIDs`, `auth.NewTeamAccess`) and
    runs `createIssueTx` with that role and access, not with admin and all
    teams. So the assignee, project and cycle rules are the creator's. The
    schedule PAUSES (reason `creator`) when the creator is deleted, left the org,
    was deactivated or became an agent, and (reason `access`) when the creator
    no longer sees the team (team-access change, demotion to a restricted
    member). It makes nothing in that run. The pause emits `team.updated` with
    `changes: ["recurringIssues"]` (ids only, no actor) so the dialog refreshes.
    A person adds a new schedule; a resume would pause it again. An assignee who
    left the org or was deactivated is dropped (the issue is unassigned). An
    archived team makes nothing and the schedule waits.

## Routes and events

17. **Routes** (all under `/teams/{team}`, rule `path`, a hidden team is `404`):
    `GET` and `POST /recurring-issues`, `PATCH` and `DELETE
    /recurring-issues/{recurring}`. Read scope reads, write scope writes (a member
    may; it is team work, like creating an issue). `Idempotency-Key` on the POST
    only, after the scope check. "Pause" is `PATCH {paused: true}`.
18. **From an issue:** the POST body `issue` copies title, description, priority,
    estimate and assignee into every field the body leaves out. A hidden issue,
    an unknown one or one of another org is `400` (a body reference); an issue
    of another team is `400`.
19. **Events:** a change to the list is `team.updated` with `changes:
    ["recurringIssues"]`, ids and the team key only (no title), scoped to the
    team, the LAST statement of its transaction. The web refetches the list on
    it. The job emits no schedule event; the issues it makes emit
    `issue.created`.
20. **Queries** carry `-- scope: resolved` (the team came from the scoped
    resolver) or `system` (the job); the golden opt-out file lists them.

## Web

21. **Where:** Settings, Teams: a "Recurring issues" button per team opens a
    dialog (list, pause or resume, delete, add). On an issue page: "Make
    recurring" copies the issue into a schedule. Both use the theme tokens
    only. The Teams table is admin-only for its other buttons; this one is
    shown to every member because members may write.
22. **Not built:** a "Repeat" field inside the create-issue dialog; labels in a
    schedule; "pick a template" (needs LAUN-255); an MCP tool; the edit of a
    title or schedule in the web (the API has it; the dialog pauses and
    deletes); a link to the last issue made. Follow-up tickets are listed in the
    hand-off.

## Review round (failures, races, dates, web)

18. **A failed run is recorded, backed off and eventually pauses.** A run that
    fails rolls back (the schedule stays due). Then, in its own transaction, the
    job adds one to `fail_count`, sets `last_error` to the fixed word `failed`
    (never an error text: the CHECK allows only that word), pushes `next_run_at`
    out by 10 minutes times 4 to the power of the earlier failures (10 minutes,
    40 minutes, 2h40, 10h40), and at five in a row pauses the schedule with
    reason `errors` and a `team.updated` event. A good run sets the count to
    zero. Fair ordering: the list is oldest due first, and a failing schedule
    leaves the front of the queue, so 500 poison schedules cannot starve a
    healthy one (the cap is per run). `paused_reason` is `manual`, `creator`,
    `access` or `errors`; a CHECK keeps it null exactly when not paused. The
    answer carries `pausedReason`, `failCount`, `lastError` and `timeZone`.
19. **A PATCH takes the schedule row lock.** `UpdateRecurringIssue` reads the row
    with `GetRecurringIssueForUpdate` (`FOR UPDATE`) and writes from that copy,
    so a job run that holds the lock finishes first and the PATCH does not put
    back a stale `next_run_at`. `next_run_at` moves only when the frequency,
    interval or start date change, or on a resume. A DELETE is one statement, so
    it waits for the lock by itself. Tests hold the lock in an open transaction
    (a PATCH during a run keeps the advance and the due time is not made twice;
    a held schedule is skipped; two concurrent runs make one issue each).
20. **`startDate` is 2000-01-01 to 2100-12-31**, else `400` (year 0 was a 500).
20a. **Lock order with an issue delete (LAUN-420).** `last_issue_id` is `ON DELETE SET NULL`
    to `issues`, so deleting the issue a schedule made needs that schedule row. The job
    takes the schedule row, then the rank lock. `DeleteIssue` therefore takes the schedule
    rows that point at the issue (`LockRecurringIssuesByLastIssue`) BEFORE the rank lock.
    The test holds the schedule row and checks that the delete waits without the rank lock.
21a. **Cross-org:** another org's token on any route is `404`; another org's issue
    as the `issue` source is `400` (tests in the api package).

## Web (review round)

23. The dialog shows the repeat in words and its day ("Every 2 weeks on
    Fridays", "on the 31st (the last day in a shorter month)"), the start date,
    the next and the last made time in the TEAM's time zone (the answer's
    `timeZone`), the pause reason in words, failed runs, and asks before a
    delete. The add form takes an optional start date (the weekday or day of
    month follows it) and a legend; "Make recurring" says which fields are
    copied. Editing a schedule in the web stays a follow-up.

**Team-limited tokens.** The recurring issue routes answer `403` to a
team-limited token, as they do to an agent (`refuseAgentsWith`; see
`refusesLimitedToken` in `internal/api/teamrules.go`, decisions-T67 #10). The
schedule runs with the creator's own access, so a limited token must not set one
up.
