# T74: Sub-issue status automation (LAUN-259)

Linear's "parent and sub-issues" page: close a parent when all its sub-issues
are done, close sub-issues when the parent closes. Launchpad adds two per-team
switches, both off by default. The choices below were open in the ticket; each
is the builder's recommendation (the standing rule: decide, record, list in the
MR).

## Decisions

1. **Two switches on the team row** (migration 0169): `auto_close_parent` and
   `auto_close_children`, `boolean NOT NULL DEFAULT false`. Both are in
   `PATCH /teams/{team}` (admin scope, `autoCloseParent`, `autoCloseChildren`,
   null is `400`) and in the `Team` read model. A change is `team.updated`
   with the field names in `changes`; the payload carries names only. A PATCH
   of the same value emits nothing.
2. **What "done" means.** The kinds `completed` and `canceled` are terminal.
   - Up (`auto_close_parent`): a sub-issue moves into a terminal state; if
     every non-archived sub-issue of the parent is then terminal and at least
     one is `completed`, the parent moves to the team's first non-archived
     `completed` state (lowest position). All sub-issues canceled does NOT
     close the parent: nothing was done.
   - Down (`auto_close_children`): an issue moves into a `completed` state; its
     open sub-issues (any non-terminal kind, triage included) move to the
     team's first `completed` state. An issue that moves to `canceled` moves
     its open sub-issues to the first `canceled` state. A team with no state
     of that kind moves nothing.
   - The trigger is a state move only. Creating an issue, re-parenting, or
     un-archiving never runs the automation. A reopened sub-issue never
     reopens a closed parent, and a reopened parent never reopens its
     sub-issues. An archived issue never moves and does not count.
3. **Which switch.** The switch of the team of the issue that moved. Because
   of decision 4 the parent or the sub-issues are always of that team.
4. **Same team only (the hidden-team rule).** Only issues of the SAME team as
   the issue that moved take part. A sub-issue or a parent of another team is
   never moved and does not count for or against the parent. The code reads
   the parent's team WITHOUT a lock first and takes the row lock only for a
   same-team parent, so an issue of another team is never locked either. So
   the actor always sees every issue the automation touches (a move needs the
   actor to see the issue's team), a hidden sub-issue cannot be changed, and
   the parent's behaviour never depends on, and so never reveals, a hidden
   issue (no side channel through "the parent did not close"). The same rule
   makes the cascade safe for locks: it needs only the team's rank lock that
   every state change already takes.
5. **No loops, no double moves.** A move found by the up rule goes on upward
   only; a move found by the down rule goes on downward only (so a child closed
   by its parent never asks the parent to close, and a parent closed by its
   children never closes the children again; the up rule also requires the
   sub-issues to be terminal already). An issue is touched at most once per
   cascade. An issue already in a terminal state is never moved.
6. **Caps.** A cascade goes at most `MaxCascadeDepth` (10) levels below or
   above the issue that moved and moves at most `MaxCascadeMoves` (200) issues,
   exactly. At a cap it stops and keeps the moves already made (the same
   transaction). Every event of a capped cascade carries `"capped": true` (a
   flag, no text) and the server logs one line with counts only.
7. **Who and how.** An automation move is the same write as a git workflow
   move (decisions-T44 #8): the issue row with the version bumped and the
   issue at the top of its new column, a `issue_state_changes` row with
   `source = 'system'` and no actor, and an `issue.updated` event with no actor,
   `changes: ["state","sortOrder"]`, `source: "system"` and `automation:
   "closeParent" | "closeChildren"`, scoped to the team. The state history is
   the activity row (the history of a state has always been that table; the
   git moves write no `issue_activity` row either). The events follow the
   events of the change that started the cascade, in one transaction, after all
   rows are written (Emit stays the last statement per issue). Notifications
   follow the normal rules for a state change with no actor.
8. **Every path.** One function, `runSubIssueAutomation`, runs after every
   state change: `UpdateIssue` (so the web, REST, MCP, agents and each item of
   the batch endpoint) and the git moves (`moveByRule`, built-in and T44
   rules, including the close rule). Create and the importer do not run it
   (the importer is a copy of history, create is not a move). Results do not
   depend on the caller: they depend on the rows and the team switches.
9. **Web.** Settings, Teams: the team dialog (rename, default status) gains
   two checkboxes under "Sub-issues". What's new entry per T52.
10. **Notifications.** An automation event has no actor, so the consumer
    would send the person who clicked Done one "state changed" per sub-issue.
    The cascade therefore adds `automationActor` (a user id, nothing else) to
    each event it makes for a change made through `UpdateIssue`; a git move has
    none. The notify consumer, for that event only, treats that person as the
    actor: no notification, chat or personal-webhook row for them, and the
    row's actor is that person (true: they caused it). The event row's own
    actor stays empty. No new notification kind. Assignees, creators and
    subscribers of the sub-issues still get one "state changed" each.
11. **Known risk.** With `auto_close_children` on, moving a parent to Done also
    marks ALL its open sub-issues Done (up to 200), which sets `completed_at`
    on work nobody finished, and the web undo does not cover a cascade. The
    settings hint says so ("Use Canceled to drop work you did not do") and the
    web asks the admin to confirm when the switch is turned ON. A person who
    wants to drop work uses Canceled, which cancels the sub-issues instead.
12. **No MCP change, no new route.** The team PATCH route is the one that
    changes; its teamrules entry already covers it.

## Merge notes

- Migration 0169 (renumbered from 0064, 0094, then 0149, when develop moved past them; 0168 is the highest in develop at the renumber).
- Open MR !298 (LAUN-268) also edits `teams.sql` / `UpdateTeamSettings`:
  expect a conflict when the second one merges; regenerate with `make sqlc
  schema`, never hand-merge generated files.

## Not done

- A per-sub-issue opt-out, a choice of target state per team (the first
  state of the kind is used), and automation across teams.
