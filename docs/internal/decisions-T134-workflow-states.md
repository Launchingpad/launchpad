# T134 decisions (LAUN-408): workflow state admin API

Before this ticket only `GET /teams/{team}/states` existed. The native apps list a team's states and need to
create, edit, reorder and delete them. There is no migration: `workflow_states` already has `archived_at`, the
unique `(team_id, name)` and the composite foreign keys. No new table, no MCP tool (an admin-only route has no MCP
tool), no web screen yet.

1. **Routes** (`/api/v1/orgs/{org}/teams/{team}/states`, admin scope, `adminRule()` in `teamrules.go`): `POST`
   (`Idempotency-Key` after the scope check), `PUT /order`, `PATCH /{state}`, `DELETE /{state}` (204). `GET` is
   unchanged except `?includeArchived=true`, which also lists archived states (`archivedAt` is set on those only).
   Org admins see every team, so the T20 hidden-team case cannot arise on a write; another org's team or state is
   `404` in a path, and another org's state id in a reorder body is `400`.
2. **The type never changes** (like a project status kind). A type change would rewrite the meaning of every
   issue in the state (started, completed and canceled timestamps, cycle and project graphs, insights). Create a
   new state and move the issues.
3. **Fields.** `name` 1 to 100 characters with no comma on create or when a rename changes it (the state filters split on commas; 400; an imported name that already has a comma stays and can still be recoloured), unique per team in any case and across archived states too (the key is
   unique per team: `409 conflict`); `color` `#rrggbb` (default `#95a2b3`); `description` at most 500; at most 50
   active states per team.
4. **Position.** A new state goes at the end of its type group (a position between the last state of its type or an
   earlier type and the first state of a later type). `PUT /order` takes EVERY active state of the team once, in
   the new order (else `400`), and the types must stay grouped: triage, backlog, unstarted, started, completed,
   canceled (else `400`). A restored (un-archived) state goes to the end of its type group, because an archived row keeps
   a stale position that a reorder skips. It renumbers to 0, 1, 2 and does nothing (no event) when the order did not change.
5. **Archive and delete rules** (`409`, checked in this order, under the locks):
   - the team's `defaultStateId` (T51) cannot be archived or deleted: `state_in_use`;
   - a built-in git anchor (the team's review or testing state, T44) cannot be archived: `state_in_use` (the built-in
     move does not check `archived_at`). It CAN be deleted when unused: the foreign key sets the anchor to null, which
     is the existing "no built-in move" state;
   - the last active state of a type: `state_last_of_type` (Triage only while the team's Triage is on, T106);
   - any issue in the state (archived issues too): `state_in_use`, move them first;
   - delete only: the state is in the history of any issue (`issue_state_changes` has no cascade), or a release stage
     (T119) or a git workflow rule (target or "only from", T44) names it: `state_in_use`. A state that ever held an
     issue is archived, not deleted. An archive is allowed while a rule or stage names it: T44 and T119 already flag
     an archived target and never follow it.
   - Issue templates and project template issues null their `state_id` on delete (T79, T98: a stale default is
     dropped); recurring issues hold no state. Nothing dangles.
   - Codes `state_in_use` and `state_last_of_type` are in `httpx.Codes` and the OpenAPI `ErrorCode` (distinct from the
     project status codes of T29).
6. **Locks.** Every write takes the team's rank lock first (`rankLock`, the order of every issue writer: a cascade such as
   the sub-issue automation can hold one state and need a second, so a state write must not hold a state row before it),
   then the team row `FOR NO KEY UPDATE` (`LockTeam`, as the git workflow PUT does), then the
   team's state rows `FOR UPDATE` in id order (`LockTeamStates`). An issue write holds `FOR KEY SHARE` on its state
   through `issues_state_fk`, so the issue count below the lock cannot miss a write in flight. The window between an
   issue write reading a state (active) and setting it is CLOSED: `holdActiveState` (`ShareLockWorkflowState`,
   `FOR KEY SHARE`) runs in the writing transaction right before every write that sets `state_id` (create and bulk
   and recurring create, a state change in `updateIssueTx` and so triage accept and release entry, the team move,
   git moves, inbound-hook create, the sub-issue and team automation jobs). It waits for a state admin write and, after
   it commits, sees `archived_at` or a missing row and refuses with `400 validation_failed`, so no issue lands in an
   archived state and a delete never reaches the foreign key. An update that keeps the state does not check it (an
   old issue in a state archived by the importer stays editable). The file import (T102) calls it too; only the Linear importer (T4) is outside
   this rule (it imports archived states on purpose). `events.Emit` is the last statement.
7. **Events.** One `team.updated` scoped to the team (`ScopeTeams`), payload `id`, `key` and
   `changes: ["workflowStates"]`: ids and a fixed word, never a name or colour (the precedent of
   `gitWorkflow`, `releasePipeline`). A write that changes nothing emits nothing.
8. **Triage on needs a Triage state.** `PUT /teams/{team}/triage` with `enabled: true` is `400 validation_failed` when
   the team has no active Triage state (the state API can archive or delete them while Triage is off). With Triage on,
   the last active Triage state cannot be archived or deleted (`state_last_of_type`, point 5).
