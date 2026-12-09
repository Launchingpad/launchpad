# T51 decisions (LAUN-343): a team's default status

A team already had `default_state_id` (T1 #4): the state a new issue gets when
the create call names none. Before LAUN-343 only the seed set it (Backlog).
This note lists how an admin changes it. No migration is needed.

1. **One field on the existing route.** `PATCH /teams/{team}` takes
   `defaultStateId` (admin scope, `teamrules.go` already has the rule). Absent
   means unchanged; `null` is `400 validation_failed` (a team always keeps a
   default; a deleted state still nulls it by the foreign key, and the create
   path then falls back to the first backlog state, as before).
2. **The state must be an active state of THIS team.** Another team's state,
   another org's state, an archived state and an unknown id are all
   `400 validation_failed` (a body reference, never 404). The check reads the
   state by `(org_id, id)`, so the answer is the same for all four.
3. **Event.** A real change is `team.updated` with `"defaultStateId"` in
   `changes` (never the id), the LAST statement of the transaction, scoped to
   the team. Setting the current value changes nothing and emits nothing.
4. **No effect on existing issues, the git workflow rules or the import.** Only
   the create path reads the field. Triage is allowed as a default (decisions-T19-triage.md).
5. **Web.** The Rename team dialog in Settings, Teams has a "Default status"
   select (active states of the team). The body carries `defaultStateId` only
   when the choice changed. Admins only, as the Rename button.
6. **MCP.** No tool changes; `save_issue` already starts an issue in the
   team's default state.
