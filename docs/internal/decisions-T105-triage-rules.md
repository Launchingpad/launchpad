# T105 decisions (LAUN-282): triage rules

Per team, an ordered list of rules that run when an issue enters Triage. This
note lists the judgment calls and why. The wire shapes are in
`server/api/openapi.yaml`. Migration 0195 (renumbered from 0088 to follow develop's 0194). It also
touches the `issue_activity` source CHECK, rebuilt from the live definition.

## Evaluation

1. **First match wins.** The ticket left "first match wins, or all match in
   order" open. First match is easy to explain and to preview (one rule, one
   answer), and two rules cannot fight over one field. An admin who wants a
   catch-all puts a rule with no conditions last.
2. **Conditions (all that are set must hold).** Labels (the issue carries at
   least one of the listed labels), priorities (one of the listed values),
   unassigned, project. A rule with no condition matches every issue that
   enters Triage. NOT BUILT: the "source" condition (email, form, merge
   request). The tracker does not store where an issue came from, so there is
   nothing to match; a follow-up needs a source column first. "Team" and
   "state" are implied (the rule list belongs to a team, the trigger is entry
   into a triage state).
3. **Actions.** Set assignee, set project, set priority, add labels. A rule
   needs at least one. "Delegate to an agent" is "assign to an agent user": an
   agent is a user, and an agent can be the assignee. The richer delegation of
   LAUN-265 is not built here.
4. **A rule never overwrites what the same request set.** An issue made or
   moved with an explicit assignee, project or priority keeps it; the rule skips
   that field (reason `set_by_caller`). The person said what they wanted.
5. **A rule never clears a milestone.** A milestone belongs to one project; if
   the issue has a milestone the project action is skipped (`milestone_set`).
6. **Add labels only add.** A label the issue has is not added again. An
   archived label is not added (`label_archived`).

## When it runs

7. **In the same transaction as the write, not a job.** The ticket allowed a job
   from the change feed. A job would show the issue first without the rule's
   values, send the notification for the wrong assignee, and need its own
   locking. In the transaction the issue is never seen half-routed and the rule
   and the move commit or roll back together. The rule code is in
   `internal/tracker` and imports no `internal/notify`
   (`TestNoWritePathImportsNotify`).
8. **Triggers.** `CreateIssue` with a state of type `triage`, and `UpdateIssue`
   (so the bulk update and the board too) when the state changes from another
   type into a state of type `triage`. Not triggers: an edit of an issue that is
   already in Triage, a move between two triage states, the importer, the git
   webhooks, the automation job. An import must never rewrite history.
9. **Rules re-run on a move into another team's Triage: not built.** There is no
   route that moves an issue to another team today. The engine (`planTriage`)
   takes the team id, so that route can call it. Follow-up.

## Loop guard

10. **A rule cannot start a rule.** The actions never change state or team, the
    only things that trigger a run. The actions are written with direct queries,
    not through `UpdateIssue`. A rule runs at most once per write. The test
    `TestTriageRules_MoveIntoTriageAndLoopGuard` checks: no re-run on an edit in
    Triage, no state change by a rule, and a second entry finds nothing left to
    change (no new activity for a field that already has the value).

## Access (T20)

11. **A rule never gives access.** `assigneeId` must be an active member of the
    org (a person or an agent) who sees the team: an org admin, an `all` member,
    or a member of the team. The PUT refuses another (`400 validation_failed`).
    At run time the same check runs again; an assignee who lost access is
    skipped (`assignee_no_access`) and the rest of the rule still applies. The
    GET answer flags such a rule live (`problem`), so the flag is never stale.
    Tenant rows named in a body are checked like every body reference: another
    org's label, project or user is `400`.
12. **Routes.** `GET /teams/{team}/triage-rules` (read scope),
    `PUT /teams/{team}/triage-rules` (admin scope, `Idempotency-Key` after the
    scope check, replaces the whole list, at most 20 rules),
    `POST /teams/{team}/triage-rules/preview` (read scope, a dry run). Agents get
    `403` on all three, as for the git workflow (T44 #9): an agent has no use for
    the settings, and the effect on the issues is the same for them. A hidden team
    is `404` (T20); the preview's body issue that is unknown, hidden or another
    org's is `400` (a body reference). Rules in `teamrules.go`; Test B samples
    the two reads.
13. **Replace-all, new ids each time.** Like the git workflow, one PUT replaces
    the list. The rule ids are new on each change; nothing else refers to them
    except the event payload (a past event names an old id; harmless).
14. **Dry run.** The preview takes an issue of the team and answers which rule
    would meet it and what it would change or skip. It writes nothing and emits
    nothing, and works on any issue of the team whatever its state.

## What is written

15. **Activity.** A change made by a rule is an `issue_activity` row with
    source `triage_rule`, no actor, and `rule_name` (a copy: the rule may be
    renamed or deleted later). The kinds are the existing ones (`assignee`,
    `priority`, `project`, `labelAdded`). The web timeline shows
    "Triage rule "name" changed ...".
16. **Event.** No new event type. The write's own event (`issue.created` or
    `issue.updated`) carries the final values and `triageRuleId` (an id), and the
    rule's fields are added to `changes`. No rule name, title or text. It is the
    last statement of the transaction. A PUT of rules is `team.updated` with
    `changes: ["triageRules"]` (a fixed word), scoped to the team; the same
    list again emits nothing.
17. **Notifications are the normal ones.** The assignee set by a rule is notified
    like any assignment (the consumer sees `assigneeId` in the event). Agents get
    nothing (T13). The notify consumer is not changed.

## Storage

18. **Relational, not JSON.** `triage_rules` (conditions and actions as columns,
    position unique per team) and `triage_rule_labels` (kind `match` or `add`).
    Foreign keys are composite `(org_id, x_id)` where the target has one. A
    project that a rule MATCHES on cascades the rule away when the project is
    deleted: a rule whose condition vanished must never widen to "match
    everything". A project or a user that a rule only SETS is nulled; the rule
    then does less. Both tables are in `internal/move/registry.go` (copied).
19. **Queries** carry `-- scope:` tags (`resolved` for the team the route or the
    locked issue resolved, `admin` for the writes, `system` for the live checks
    of access, labels and projects); the lines are in `scope_optouts.golden`.

## Web

20. **Settings, Triage rules** (admin only, Administration group): one section
    per team with the rules as cards, Up and Down buttons for the order (no
    drag, for the keyboard and for phones), Add rule, Save, and a Preview box.
    The `problem` flag shows on the rule. Theme tokens only.
21. **What's new** entry `2026-11-20-triage-rules`.

## Fix round (review)

22. **A rule's project must be open to the team.** A project is open to a team
    when it has no `project_teams` rows or one of them is this team (the rule of a
    normal create, T20 #36). The PUT refuses `set.projectId` and `match.projectId`
    that fail it (`400 validation_failed`, a fixed text). At run time the project
    action is skipped with `project_no_access` and the GET flags the rule with the
    same word, so a rule never sets a project that the team's restricted members
    cannot see. Query `TriageProjectOpenToTeam`.
23. **A rule that lost its action is flagged `no_action`.** The set targets
    (`set_project_id`, `set_assignee_id`) are `ON DELETE SET NULL`, so a rule can
    end with nothing to do. The GET flags it `no_action`; the engine SKIPS such a
    rule (it never shadows the rules after it); a PUT may send it back unchanged
    (the same content as a current rule), so the team can still save its list. A
    NEW or changed rule with no action is still `400`.
24. **Names are plain text.** The name must be 1 to 80 characters with no control
    character (newline and tab too), no format character (zero width, bidi
    override) and no line or paragraph separator. The name is copied into
    `issue_activity.rule_name`; it is admin-written text and it is NOT redacted for
    viewers of the issue, so a name must not name a hidden thing (a hidden project,
    a person, a client).
25. **GET shows ids to any member who sees the team.** A rule's label, project and
    assignee ids are readable by every member of the team (read scope), as team
    settings are. A rule's ids are not secrets, and the project check of #22 means
    a rule never names a project the team cannot see. The routes still refuse
    agents.
26. **A move into triage from another state fills only EMPTY fields (reverses
    part of #4 for moves, not for creates).** When an issue RE-enters triage (the
    update path), the rule sets the assignee, project and priority only if the
    field is empty (no assignee, no project, priority 0). A manual assignee is
    never overwritten (`already_set`). Labels are only ever added. A create in
    triage keeps the rule's values, subject to #4: a value the caller sent in the
    request is theirs.
27. **"Set by the caller" is read from the REQUEST.** `byCallerAssignee`,
    `byCallerProject` and `byCallerPriority` come from the fields the request
    named (`in.Assignee.Set`, and so on), not from what changed: a request that
    names the value the issue already has still counts as the caller's choice.
28. **A rule failure aborts the whole issue write.** The rules run in the write's
    transaction. A database error while planning or applying a rule rolls the
    create or the update back and the caller gets a 500; there is no "write
    anyway without the rule" path. This is deliberate (no half-routed issue) and
    the checks a rule makes are few reads and one insert per label.
29. **PUT against a project delete.** A PUT of rules takes the team row lock then
    inserts rules that reference projects; a project delete takes the project row
    and cascades rules. Two concurrent transactions touching the same project and
    team in opposite orders could deadlock; Postgres aborts one with an error the
    caller can retry. Not guarded further: both writes are rare admin actions.
30. **Merge notes.** The migration is 0195 (first written as 0088; renumbered
    to follow develop's 0194). It rebuilds the `issue_activity` source CHECK from
    its live definition with `triage_rule` appended (a DO block, as in 0194); the
    down removes only `triage_rule`. Conflicts to expect in `issue_write.go` (the
    create and update paths): LAUN-265, LAUN-263 and LAUN-278.
31. **Order with LAUN-283 (triage settings).** The triage settings also write an
    assignee when an issue enters triage. Rules run FIRST. Duty assignment (LAUN-283)
    runs after the rules and fills the assignee only when it is still empty. Both
    take "set by the caller" from the request, not from `changes`.
32. **Inbound hooks use the same path (LAUN-416, T109 #16).** An issue made by
    an inbound hook goes through `createIssueTx`, so the rules and the duty fill apply to it. With Triage OFF, a Triage default
    state is unusable and the hook falls back to Backlog (`201`, no rule runs; no 400). The issue has no creator, so a rule sees
    it as unassigned. A priority the sender left out is open to a rule. The rule
    still has no "source" condition and no migration was added: the activity
    rows keep source `triage_rule`, the state change `system`.

## Follow-ups (LAUN-390)

33. **Mode `all` (migration 0210).** `teams.triage_rules_mode` is `first` (default,
    the old rule, #1) or `all`. It is read and written with the rules:
    `GET/PUT .../triage-rules` carry `mode`; a PUT without `mode` keeps it; any
    other word is `400`. A change of the mode alone is `team.updated` with
    `changes: ["triageRules"]` (a fixed word, no value). In `all` every enabled
    rule whose conditions hold runs, in order. The conditions read the issue as it
    ENTERED (not as an earlier rule left it), so the result does not depend on a
    rule's side effects on the match. The FIRST rule to set assignee, project or
    priority keeps it: a later rule that would set a different value skips that
    field with reason `earlier_rule`. Labels only add (union). #4, #5, #11, #26 hold
    per rule. Each rule that changed something writes its own activity rows under
    its own name; the event carries `triageRuleId` (the first) and, with more than
    one, `triageRuleIds` (ids only). The preview answers `rules` (one entry per
    rule that would run, each with `changes` and `skipped`); `ruleId`, `ruleName`,
    `changes` and `skipped` stay as the first rule's name and the merged totals.
34. **Re-run on a move to another team (reverses #9).** The route exists now
    (T93). `MoveIssue` (and so `bulk-move`) runs the TARGET team's rules when the
    mapped state is of type triage and that team's Triage is on, in the move's own
    transaction: the values go in the same `MoveIssue` statement (one version bump).
    It is a move into triage: only EMPTY assignee, project and priority are filled
    (#26), the mover set none, labels are added. Facts use the labels after the
    move's own mapping. The rows have source `triage_rule`; the `issue.moved`
    event for the target team ("in") carries the rule ids. NOT done on a move: the
    duty fill and the required-priority gate of T106, and no notification for the
    assignee a rule set (a move notifies nobody, T93).
35. **MCP.** `list_triage_rules` (read only, so also in `readonly`) is a GET of
    the route; an agent token is `403` as on REST (T105 #12). There is no write tool.

## Not built (follow-ups)

- A "source" condition (email, form, merge request): needs a stored source.
- A rule action "delegate to an agent" beyond assignment: the delegate column
  exists now (T104) but the action was not asked for in this round; needs an
  owner decision on whether a rule may delegate to an agent that did not opt in.
- Undo of rule changes; a multi-select for labels; the member picker hiding people
  without team access; the reason in the preview text (the words are shown now).
