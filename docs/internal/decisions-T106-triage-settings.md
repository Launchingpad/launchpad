# T106 decisions (LAUN-283): Triage settings, required priority, triage responsibility

An addendum to `decisions-T19-triage.md`. T19 #1 said "no per-team switch; add
it later if a team asks". This note adds the switch, a required priority, and a
duty list with a rotation. Code: `server/internal/tracker/triage.go`,
`server/db/queries/triage_settings.sql`, the hooks in `tracker/issue_write.go`, the
`triageOnDuty` read in `notify/consumer.go`. Migration `0196_triage_settings`.

NUMBERING. The migration was 0089 while it waited; it is now 0196 (develop
ended at 0195). If another change takes 0196 first, renumber to the next free
number before merging. The same text is in the migration header.

## Choices

1. **One route, one admin path.** `GET` and `PUT /teams/{team}/triage` hold all
   five settings (`enabled`, `requirePriority`, `mode`, `rotation`, `duty`).
   The team PATCH is NOT changed. The team read gains two read-only booleans,
   `triageEnabled` and `triageRequirePriority`, so the web hides the state and
   the Teams page can show a summary without a second call. Why: the
   on-call tool needs one small route and one token; a PATCH field per setting
   would spread one feature over two routes.
2. **The switch.** `teams.triage_enabled`, default true: every existing team
   keeps T19 behaviour. Off means: no issue is CREATED in a Triage-type state
   and none is MOVED into one (`400 validation_failed`, "Triage is off for team
   X"); the rows stay; an issue already in Triage can still leave. The state
   list route is unchanged (it still returns the Triage state): the web
   pickers (create dialog, issue status picker) hide it, and keep the issue's
   own state visible. Why the server does not hide it from the list: other
   code reads the list to name a state (history, git rules, imports); hiding
   would break them. A PUT that turns Triage off is `400` while the team's
   default state is a Triage state (T19 #5 lets an admin choose it), because
   every create would then fail; the team PATCH refuses a Triage state as
   `defaultStateId` while Triage is off, for the same reason.
3. **Required priority.** `teams.triage_require_priority`, default false. An
   issue may not move from a `triage`-type state to a state of type backlog,
   unstarted or started (an ACCEPT) while its priority is 0 (`400
   validation_failed`, text names the team). A move to a completed or canceled
   state (decline, duplicate, cancel) is NEVER gated: those are not "work", and
   a gate there would trap junk in Triage. The priority sent in the SAME request
   counts (accept and set priority is one call). Creating in Triage with no
   priority is allowed. The gate is skipped while Triage is off. Git webhook
   moves and team automations are NOT gated (system moves; a refusal would lose
   the event). Heads-up for LAUN-281: its `TriageIssue` accept calls
   `updateIssueTx` with only the state, so with a required priority the accept
   works only when the issue already has a priority, else it gets this `400`.
   Either the 281 accept body gains an optional `priority` field (preferred), or
   the web asks for the priority first.
4. **Duty list.** Table `team_triage_duty (org_id, team_id, user_id,
   position)`. The key is `(team_id, user_id)`; a composite FK to
   `org_members` cascades, so a removed member leaves the list. A PUT `duty`
   REPLACES the whole list (at most 50, no repeats). Every id must be an active
   (not deactivated) member of THIS org, human or agent, who sees the team
   (org admin, `all`, or a `team_members` row): else `400` (another org's user
   too, per AGENTS.md body-reference rule). Only NEW ids (not already in the
   current list) are checked: a person who later becomes ineligible stays in the
   list, is flagged `eligible: false` in `GET` (the web marks the entry), is
   skipped by the rotation, and never makes a later PUT fail; an admin removes
   them. A member who leaves between the check and the insert is `400`, never
   `500`. "Or agents": an agent may be on duty and be assigned; it gets no
   notification (T13).
5. **Rotation.** `none`: the whole list is on duty (notify reaches all; assign
   picks the first). `day`: one person per UTC day, `index = days since epoch
   mod n`. `week`: one person per ISO week, Monday 00:00 UTC, `index = (days
   + 3) / 7 mod n`. The index runs over the list of people who are ELIGIBLE at
   that moment (active and still seeing the team), in list order, so a
   deactivated person is skipped and the rotation shifts: this is accepted. UTC
   (not the team cycle zone) because the duty tool is a different system and
   must compute the same answer. There is no rotation JOB: the person on duty
   is a pure function of the clock, read when an issue enters Triage
   (`pickOnDuty`). Tests inject the clock with `Service.SetClock`
   (acceptance: the clock is injected).
6. **What happens when an issue enters Triage.** "Enters" is: created in a
   Triage-type state, or moved into one from a non-Triage state.
   - Mode `assign`: when the caller named no assignee, the first person on duty
     becomes the assignee (same transaction; the history shows an assignee
     change; the ordinary `assigned` notification follows from the event). An
     assignee named by the caller wins.
   - Mode `notify`: the tracker adds the ids of the people on duty to the
     event payload as `triageOnDuty`; the notify consumer makes a `new_issue`
     candidate for each. It reuses the `new_issue` kind (no new notification
     kind, no migration of the kind CHECK, no change to the settings page or
     the mail). Their own notification settings still apply (the inbox is on
     and the mail off by default for that kind), a muted issue and the actor
     are skipped, and agents and members who cannot see the team get nothing
     (the existing recipient filter). The "follow the team" requirement of
     `new_issue` does not apply to the people on duty.
   - Mode `none`: nothing.
   Reading the duty list inside the issue's transaction, and carrying ids in
   the event, keeps a replay of the event stable (the consumer never asks "who
   is on duty now").
6a. **Order when an issue enters Triage** (also for LAUN-282 / decisions-T105):
   (1) the team's triage RULES (282) run FIRST; (2) the duty fill, which writes
   the assignee ONLY when it is still empty after the rules (and the caller
   named none); (3) the required-priority gate LAST, so a rule may supply the
   priority. In `UpdateIssue` the three steps sit after every field of the
   request is applied and before the "nothing changed" return, under the comment
   "triage entry". HOOK POINT: 282's `planTriage` goes at the marked place, ahead
   of the duty fill; this branch has no 282 code. The duty fill is the SYSTEM's
   change: its history row has no actor and source `system` (the caller's own
   changes keep the caller). The issue event still names the caller as actor.
7. **Event.** A change emits `team.updated` with `changes` naming the fields
   that changed (`enabled`, `requirePriority`, `mode`, `rotation`, `duty`),
   never the values or the ids, as the last statement, scoped to the team (T20). A PUT
   that changes nothing emits nothing. `issue.created` and `issue.updated`
   carry `triageOnDuty` (member ids of the same team scope) only in notify
   mode.
8. **Access.** `GET` is a team-scoped read (`pathRule("team")`, a hidden team
   is the `404` of a missing one); `PUT` is admin scope. An agent token never
   carries admin scope (T10 #3), so agents can read the settings and cannot
   write them: the on-call tool must use a HUMAN admin's token. Agents get no
   notifications (T13), and may be on duty and be assigned.
9. **Move (T46).** `team_triage_duty` is `ModeCopy` in `internal/move`.
10. **MCP.** LAUN-391 adds `get_triage_settings` (read only, in the `readonly`
    profile, `GET /teams/{team}/triage`). There is NO set tool: the PUT is
    admin scope and AGENTS.md allows no MCP tool for an admin-only route.
    Counts: 56 full, 29 readonly, 3 reviewer.
11. **Web.** Settings, Teams: a Triage column (On, On with priority required,
    Off) and a Triage dialog (switch, required priority, mode, rotation, duty
    list with up, down, remove, add; an ineligible entry is marked). The create
    dialog, the issue status picker and the quick status picker (palette, bulk
    bar) hide Triage states when the team turned it off; an issue's own state
    stays visible. Filters, saved views and board columns are unchanged: they
    show existing data.
12. **Down.** Drops the table and the four columns with their data (the old
    schema has no place for them); issues stay as they are.

13. **Names.** To avoid a clash with LAUN-281 (`triage.go`, `triage.sql`,
    `TriageInput`, `api/triage_integration_test.go`) every 283 file and symbol
    carries `triage_settings` / `TriageSettings*`: OpenAPI `getTriageSettings`,
    `putTriageSettings`, `TriageSettings`, `TriageSettingsInput`,
    `TriageDutyEntry`; queries `*TriageSettings*`; tests `TestTriageSettings_*`.
14. **Merge order.** Migration 0196: develop ended at 0195 when it was
    renumbered; if the number is taken before merge, renumber to the next free
    number. It is never auto-merged.

## Not built

- A set tool for the MCP server (the PUT is an admin route, #10).
- Linear's PagerDuty / OpsGenie sync (an outside service); the route and a
  token are the interface for such a tool.
- Hiding Triage states in the filter bar, saved views and board columns (they show existing data).
- A notification kind of its own for "you are on duty" (see #6).
- Per-person time zones or work hours for the rotation.
- Gating git and automation moves with the required priority (#3).
