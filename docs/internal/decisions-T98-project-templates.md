# T98 decisions (LAUN-278): project templates

First slice. A project template is named DATA: a project's starting values
(description, content, emoji, status, lead, teams, labels, date offsets) plus
preset milestones and preset issues (with one level of sub-issues). Creating
a project with `templateId` builds the project, its milestones and its issues
in ONE transaction. Out of this slice (not built, see 30): MCP tools to write
templates, a "save this project as a template" action, the template picker
keyboard shortcut, sub-sub-issues, preset issue due dates by calendar.
Wire shapes are in `server/api/openapi.yaml`. Choices the ticket left open are
marked (choice). The design mirrors issue templates (LAUN-255, T79): same
table style, scope rules, error rules and lock rules, with no code shared (T79
is an open MR).

## Model

1. **Six tables (migration 0187).**
   `project_templates` (org, optional team scope, `name` 1 to 100,
   `description`, `content`, `emoji`, `status_id`, `lead_id`,
   `start_offset_days`, `target_offset_days`), `project_template_teams`,
   `project_template_labels` (project labels), `project_template_milestones`,
   `project_template_issues` (parent for sub-issues, team, milestone, state,
   assignee, priority, estimate, `due_offset_days`) and
   `project_template_issue_labels` (issue labels). Every reference is a
   composite `(org_id, x_id)` foreign key. The down migration drops all six
   (every template is lost; the file says so).
2. **Scope.** `team_id` NULL is an org template; a team id makes a team
   template. The scope team is always one of the template's teams (the service
   adds it). A template's names are unique per scope, ignoring case (`409
   conflict`); the same name may exist in two scopes. A scope holds at most 50
   templates. Deleting the scope team deletes its templates (cascade).
   (choice)
3. **Teams and issue teams.** A preset issue belongs to one of the template's
   teams (a composite foreign key from the issue to `project_template_teams`,
   cascade: removing a team from a template removes its preset issues, and the
   service refuses an update that would do it silently: remove the issues in
   the same request). At most 10 teams. (choice)
4. **Caps.** A template holds at most 20 milestones, 100 preset issues
   (sub-issues count), 50 project labels, 20 labels per preset issue. A
   sub-issue is one level deep (a sub-issue has no children and no milestone of
   its own: it takes its parent's). Text fields use the rules of the project
   and issue fields (description 20000, content 100000 characters for a
   template; NUL refused). (choice)
5. **Relative dates (choice).** The template holds no calendar date. The
   project start, the project target, each milestone target and each issue due
   date are an offset in days (0 to 3650) from the day of creation (the UTC
   calendar day of the server clock, `s.now()`, so tests inject it). A target
   offset must be at least the start offset. An explicit `startDate` or
   `targetDate` in the request wins over the offsets; a request date also
   leaves the milestone and issue offsets as they are (they stay relative to
   today, not to the request date).
6. **References are ids on the wire** (as T79): `statusId`, `leadId`, `teamIds`,
   `labelIds`; an issue has `teamId`, `stateId`, `assigneeId`, `labelIds` and
   `milestoneIndex` (the position in `milestones`, or null). `subIssues` nest
   under their parent. The write replaces the whole `milestones` and `issues`
   set when the field is present (null or `[]` clears), because a nested set
   has no stable ids on the wire.
7. **Write-time checks.** A reference must be a row of this org: another
   org's row or an unknown id is `400 validation_failed`. A state belongs to
   the preset issue's team; an issue label is an org label or a label of that
   team. Archived states and labels and deactivated members are NOT refused at
   write time (they are accepted and dropped at use, 10), so an edit of the
   name never fails on a stale reference. Project labels are share-locked in id
   order, as T28 #10.

## Access

8. **Members read, admin scope writes** (as T28, T29, T79). POST, PATCH and
   DELETE are `admin` routes (a restricted member gets `403`; an agent token
   with `admin` scope can write, as it can write labels; no `refuseAgents`: a
   template is data, never a permission). Team templates are admin only too
   (choice, can be widened without a migration).
9. **A template is visible to a caller only when the caller sees EVERY team it
   names** (scope team, project teams, preset issue teams). Otherwise it is not
   listed and is `404 not_found` by id, like a missing one: no field, count or
   id of a hidden team ever reaches a restricted member. This is stricter than
   the project rule (a project with any visible team is visible, T20 #36), on
   purpose: a template read with parts cut out would build a different project
   than the admin sees, and a partial read would still name that parts exist.
   An org template with no team is visible to all. An org admin and a member
   with `all` access see every template. (choice) The `?team=` filter names a
   team as the label list does: a hidden or unknown team is `404`.
   Another org's id is `404` in a path and `400` in a body (`templateId`).
10. **Stale references are dropped at use, never an error** (choice): a deleted
    status (the column becomes NULL) falls back to the default `planned`; an
    archived or deleted state falls back to the team's default; a deactivated
    or removed lead or assignee gives none; an archived issue label is left
    out. A deleted project label or milestone drops its join row; an issue
    whose milestone was deleted has none. The template stores no copy.
11. **Projects the creator sees.** A project made from a template is a normal
    project. A restricted member (`selected` access) can create from a visible
    template (9 makes every team visible); the `teams must name one of your
    teams` rule of T20 #39 still holds because a visible template's teams are
    all visible, and a request `teams` list replaces the template's.

## Create from a template

12. **`templateId` on `POST /projects`** (no new route; `write` scope, the
    existing `Idempotency-Key` after the scope check). An explicit request field
    always wins: `description`, `content`, `emoji`, `state` or `statusId`, `lead`
    (non-empty), `teams` (non-empty), `labelIds` (non-nil, replaces; `[]` clears),
    `startDate`, `targetDate`. `name` stays required and is never taken from the
    template (the template name is the template's own name; choice).
    An unknown, hidden or other-org `templateId` is `400`.
13. **One transaction.** Insert project, teams, labels, then milestones in
    template order, then issues in template order (a parent, then its
    sub-issues). Issue numbers come from `issue_counters`; ranks from the column
    top, exactly as `Service.CreateIssue`, which now shares its body
    (`createIssueTx`) with this path. **Lock order:** first the rank lock of each
    issue team in team id order, then the project row and labels (T28 order),
    then the counter row of each team as its issues are made (the rank lock of a
    team always comes before its counter row, so two instantiations cannot
    deadlock; a lock error maps to `503` through `database.InTx`, T26).
14. **Events** (ids only, the LAST statements of the transaction, in order):
    `project.created`, one `milestone.created` per milestone, one `issue.created`
    per issue (the normal payloads and scopes; an assigned preset issue notifies
    its assignee as any new assigned issue). Nothing in them names the template.
    An issue's activity is the usual first state-change row. The project keeps
    no link to its template, and a template delete changes no project.
15. **Idempotency.** A repeated key replays the first answer (no second
    project). The caps of 4 bound the work of one request.

15a. **Later facts.** An explicit `startDate` OR `targetDate` in the request
    drops BOTH template date offsets (this refines 5). A template PATCH merges
    the stored template with the changed fields, then validates and rewrites
    all children; `milestones` alone is `400` when preset issues name
    milestones. MCP resolves a template name by listing templates; an
    ambiguous name needs the id.

## Events and data

16. **Events** `project_template.created`, `.updated`, `.deleted` (entity type
    `project_template`), the LAST statement of the write. The payload holds the
    template id and its team ids only (never a name or text). Scope: all-of the
    template's teams (a viewer must see every team, as for products, T18 and
    T20 #9), org when it names none. The backfill places them from `teamIds`
    like the product events. Nothing notifies.
17. **Move.** All six tables are `ModeCopy` in `internal/move/registry.go`.
18. **Lock order for writes.** A template write takes the scope advisory lock
    (`project_templates:<org>[:<team>]`) first, then the row (`FOR UPDATE`),
    then labels; create, update and delete use the same order, so no two writes
    deadlock (as T79 #16).

## Web

19. **Settings page** `Settings > Project templates` (admin only): list by
    scope, a dialog to make and change one (name, scope, description, status,
    lead, teams, labels, start and target offsets, milestones, preset issues with
    sub-issues), duplicate (the web posts a copy named "<name> (copy)"; no
    route), rename in the dialog, delete with a confirm. The dialog edits the
    title, team, priority, milestone and sub-issue titles of a preset issue;
    description, estimate, state, assignee and issue labels are API-only for now
    (see 30).
20. **Picker in the New project dialog:** a `Template` chip (the `ChipPicker`
    listbox) above the form; choosing one fills the empty fields and the
    dialog shows a summary line ("N milestones, M issues"). The web sends
    `templateId` plus the form, so the server stays the one place that merges
    (unlike T79 #14: milestones and issues cannot be shown in the form, so the
    server must apply them). "No template" clears it.
21. **Themes.** New UI uses existing colour tokens only; the three themes need
    no new tokens.

## MCP

22. **`list_project_templates`** (read-only; `team`, `limit`, `cursor`) and
    **`save_project.template`** (name or id; create only). Authoring templates
    through MCP is not built (30). A hidden template answers as unknown. The
    full-profile tool count is now one higher (the counts in docs need a recount
    at merge, as T79 #17 says).

## Review fixes (second round)

23. **Torn read (M1).** The create path reads the template row `FOR SHARE`
    (`ShareProjectTemplate`, inside the create transaction, before the rank
    locks); PATCH and DELETE take `FOR UPDATE`. A create therefore waits for a
    writer and reads the template whole, after it commits (READ COMMITTED sees
    the new rows). Lock order stays acyclic: a template write never takes a
    rank lock. Test: `TestProjectTemplates_CreateWaitsForWriter` holds the row.
24. **Cost at the cap (M2).** A create at the cap (100 issues incl.
    sub-issues, 20 milestones, one team) measured 89 ms on this machine
    (`TestProjectTemplates_CreateAtCap`, logged). Far under 1.5 s, so the
    caps stay and no batching was added (choice).
25. **Free text (L1).** `ptText` also refuses invalid UTF-8. Every free text
    (template name, description, content, milestone name and description,
    preset issue and sub-issue title and description) refuses NUL: 400, never
    500. Tests: `TestProjectTemplates_NulIsRefused`.
26. **Request `teams` (L3).** A request `teams` list replaces only the
    project's teams. Preset issues keep the template's issue teams. This is
    documented (features, mcp docs, tool descriptions), not a restriction
    (choice).
27. **Search and picker.** The settings page keywords are specific ("project
    template", "project templates"), so a search for "template" does not match
    this page next to the issue templates page (LAUN-255). The picker hint of
    an org template is "Organisation", so it differs from a team template of
    the same name.
28. **Team delete.** Deleting a team cascades its team templates with NO
    `project_template.deleted` event. The web refetches on the access events.
29. **After LAUN-281 (triage routing)** merges: if triage routing for new
    issues lives outside `createIssueTx`, it must also apply to the issues a
    template makes.
29a. **Numbering.** 22 is the last MCP item; 23 to 29a above came after review;
    the numbers 30 and up are "not built". There is no other gap.

## Not built (follow-ups)

The web editor cannot edit: the template's own content and emoji, and a
preset issue's description, estimate, state, assignee, issue labels and due
offset. An edit keeps them as stored; a duplicate copies them. They are
API-only for now.

30. Follow-up tickets (to file): "Project templates: MCP tools to write
    templates", "Project templates: save an existing project as a template",
    "Project templates: edit preset issue state, assignee, estimate, description
    and labels in the web editor", "Project templates: update a project's
    template content from a later version (no link is kept)".
