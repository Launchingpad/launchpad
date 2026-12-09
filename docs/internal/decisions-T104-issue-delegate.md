# T104 decisions (LAUN-265): delegate an issue to an agent

An issue can name a delegate: an agent user that works on it while a person
stays the assignee. This note is an addendum to `decisions-T10-agents.md` and
lists the judgment calls. The wire shapes are in `server/api/openapi.yaml`.

**Migration number.** The migration is `0194_issue_delegate` (renumbered from
0087 when develop reached 0193). It is order independent (see #11).

1. **One new column, `issues.delegate_id`.** A plain `users(id)` foreign key
   with `ON DELETE SET NULL` (as `assignee_id`), and a partial index. The
   assignee is not touched: it stays the person who owns the issue. The down
   drops the column and deletes the `delegate` timeline rows (the old CHECK
   cannot hold them).
2. **Who can be a delegate.** An active member of the org, who is an agent
   (`users.is_agent`), and who sees the issue's team (T20: an org admin, an
   `all` member, or a `team_members` row; any other value fails closed). The
   check is one query (`GetDelegateCandidate`), on every create and every
   change of the value. A person, an unknown name, another org's agent and an
   agent without the team are all `400 validation_failed` (a body reference,
   AGENTS.md), with ONE text for every refusal (a person, an unknown name, another org's agent and an agent without the team look the same, so a caller learns nothing about who exists or who sees which team). `me` is the
   caller, which is valid for an agent token only. A value that did not change is
   not checked again, so an old delegation never blocks an unrelated edit.
3. **Who can set it.** Anyone who may edit the issue (the same rule as the
   assignee: write scope and the issue's team). A hidden issue is `404` (T20).
   No new route, so `router.go` and `teamrules.go` have no new path. The
   `delegate` field is on `POST /issues`, `PATCH /issues/{issue}` and
   `POST /issues/bulk-update`; the `Issue` object always has `delegate` (null
   when none).
4. **Activity and event, no notification.** A change writes one `delegate`
   activity row (from and to are `{id, username, name}` snapshots, as the
   assignee) and the usual `issue.updated` event with `"delegate"` in `changes`.
   The payload holds ids only: `delegateId`, and `fromDelegateId` when it
   changed. `events.Emit` is still the last statement. The notification consumer
   reads neither field: agents get nothing (T13), and a delegation is not an
   assignment, so it posts no "assigned" notice to a person, a chat service or a
   push. The personal webhook "an issue I own changed" does fire, as for any
   change.
5. **Filters and "my issues".** `GET /issues?delegate=<agent>|me|none` is new.
   `assignee=me` from an AGENT token also matches the issues delegated to that
   agent (so "my issues" of an agent holds its work); from a person it does not
   change. `involved=me` counts a delegation as being involved. `delegate=me`
   from a person matches nothing. A hidden team's issue never shows (the team
   predicate is unchanged); `GET /issues delegate` is a Ref of the list rule in
   `teamrules.go`, with a Test B sample.
6. **Losing a team clears the delegation.** The invariant is "a delegate sees
   its issue's team". When an admin changes an agent's team access and the agent
   loses a team (`PUT /users/{user}/team-access`), every issue of that team that
   names the agent as delegate gets `delegate_id = NULL` (all states, archived
   too), one `delegate` activity row (source `system`) and one `issue.updated`
   event with `reason: "access_removed"` per issue. There is no new body field
   and no prompt: unlike the assignee (T20 #49, `assignedIssues`) this is a
   cleanup, not a choice. A dry run rolls it back with the rest. Deleting an
   agent clears it through the foreign key (T47).
7. **Git and automations keep it.** The git workflow move and the team
   automations rewrite an issue with `UpdateIssue`; both now carry
   `DelegateID` from the current row. Tests would not catch a missing field, so
   the carry is explicit.
8. **MCP.** `save_issue` takes `delegate` (a username, display name, email or
   `me`; null clears) and `list_issues` takes `delegate`. The reference goes
   through the same `resolveUser` as the assignee. The tool schema golden
   (`tools_full.golden.json`) is updated. `get_guidance` is unchanged.
9. **Web.** (Superseded in part by #14 and #15: the row, the card and group by delegate now exist.) The issue page has a Delegate picker (agents only; it shows when the
   org has an agent or the issue has a delegate, so it can be cleared). The
   filter bar has a Delegate chip with the same rule. The timeline words the
   change ("set the delegate to ..."). There is no group-by delegate and no
   delegate on the board card or the list row.
10. **Not built.** (Superseded by #14 to #18, which build the CSV column and the display; #18 lists what is still open.) The CSV export has no delegate column. The saved view
    `groupBy` does not take delegate. The importer sets no delegate (Linear has
    its own model). The web picker does not hide agents that cannot see the
    team (the member list holds team access for admins only); the server
    refuses them with a message. Follow-up tickets are in the ticket.
11. **The migration is order independent.** `issue_activity_kind_check` is not
    rewritten from a fixed list. The up reads the live definition
    (`pg_get_constraintdef`), refuses a missing or unexpected shape and a kind that
    is already there, and appends `'delegate'::text`. The down deletes the
    `delegate` rows, then removes only `, 'delegate'::text` from the live
    definition. So kinds that other open merge requests add (0080 'team', 0081
    'triage') survive whichever merges first. `TestMigration0194_ActivityKindOrderIndependent`
    adds a stand-in kind before 0194 and checks it survives the up and the down;
    `TestMigrateUpDownUp` still compares the whole schema.
12. **No "not the assignee" rule is enforced.** The same agent can be both the
    assignee and the delegate; nothing forbids it. The row in `AGENTS.md` no
    longer says otherwise.
13. **Move to another team (LAUN-256).** (Superseded by #17.) The invariant of #2 and #6 is "a delegate
    sees its issue's team". An issue move to another team (LAUN-256, open) must
    either clear the delegate or re-run the delegate check against the new team,
    and it must carry `DelegateID` in its `UpdateIssue` params (as #7). That change
    owns it; this one does not build on the move.

## LAUN-389 follow-ups

14. **Display.** `delegate` is a row and card property (`viewdisplay` props, off by default, so
    nothing moves for an existing view). The row draws a small second avatar in the assignee cell,
    so the row grid is unchanged; the card draws it in the top line.
15. **Group by delegate** is a board group (columns: the org's agents, then "No delegate"). Like
    milestone (T66 #11) it stays on the device: the stored view enums and the
    `user_view_preferences_group_by_check` do not hold it, so no migration, and the saved view and
    the synced view send `state` instead. Dragging is off for it (open the card to change it).
16. **CSV export** has a `delegate` column (username, after `assignee`), same rule as assignee
    (T56): the issue is in the export only when the caller sees its team.
17. **Move to another team (closes #13).** `MoveIssue` keeps the delegate only while the agent
    sees the target team (admin, `all`, or a `team_members` row: the same access test as `GetDelegateCandidate`, but written inline in the `MoveIssue` statement, and it does NOT check `deactivated_at`: a deactivated agent that sees the team keeps its delegation, as an access change does not clear it either);
    otherwise it is cleared in the same statement and a `delegate` activity row is written. The
    `issue.moved` events are unchanged (ids only).
18. **Not built.** The Linear importer sets no delegate (the export model has no delegate field to
    map); hiding agents without team access in the web picker (the member list holds team access
    for admins only); the `Me` option of the filter for agent users.
