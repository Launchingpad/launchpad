# T79 decisions (LAUN-255): issue templates

First slice. A template is named DATA: defaults that a new issue takes for the
fields its request leaves out. Out of this slice: sub-issue templates, form
templates with required fields, intake per template (email, Slack), project
templates and a keyboard shortcut for "new from template" (both are follow-ups,
not built; see 18). The MCP tools are in this slice (17). The wire shapes are in
`server/api/openapi.yaml`. Choices the ticket left open are marked (choice).

## Model

1. **Two tables (migration 0171; first numbered 0069, then 0091, then 0134, all below the shipped head and
   golang-migrate would skip them on an installed database, so it was
   renumbered above every open MR).** `issue_templates` (`org_id`, `team_id` NULL for an org
   template, `name` 1 to 100, `title` at most 500, `description` at most
   20000, `priority` 0 to 4 or NULL, `estimate` 0 to 1000 or NULL,
   `assignee_id`, `project_id`, `state_id`, `is_default`) and
   `issue_template_labels` (template, label). Every reference is a composite
   foreign key on `org_id`; another org's row cannot be named. A deleted state,
   project or assignee clears that default (`ON DELETE SET NULL (col)`); a
   deleted team deletes its templates; a deleted label drops its join row. The
   down drops both tables (every template is lost; the file says so).
2. **Scope.** An org template (no team) holds no state (states belong to one
   team), no team label and is never a default (CHECK and service). A team
   template may hold a state of its team and the org labels or labels of its
   team. Names are unique per scope, ignoring case (`409 conflict`); the same
   name may exist in two scopes. A scope holds at most 50 templates and a
   template at most 20 labels. (choice)
3. **Default.** `is_default` marks the one template that team's create dialog
   starts from: a partial unique index keeps one per team, and a write that
   sets it clears the old one in the same transaction, under an advisory lock
   per scope (it also guards the cap). (choice) The server never applies a
   default on its own: `POST /issues` without `templateId` is unchanged. Only
   the web preselects the default, so an API or MCP caller is never surprised.
4. **Validation reuses the issue rules.** `priority` and `estimate` pass
   `validatePriority` and `validateEstimate`; a project passes `ProjectExists`
   with the writer's access; a state passes `GetStateByID` (the writer's access)
   and must be an active state of the template's team; labels pass `FindLabels`
   for the template's team (archived and other-team labels are not found); an
   assignee must be a member who is not deactivated. A reference to another
   org's row, or to a row the writer cannot see, is `400 validation_failed`.
   NUL in a text field is `400`.

## Access

5. **Members read, admin scope writes** (the ticket's rule, as the catalogues
   T28 and T29). POST, PATCH and DELETE are `admin` routes (an agent token with
   `admin` scope CAN write templates, as it can write labels; no `refuseAgents`: a template is
   data, never a permission). Team templates are also admin only (choice: a team
   member with `write` scope may not change them; it can be widened later
   without a migration).
6. **Hidden team is 404.** A template of a team the caller cannot see is not
   listed and is `404 not_found` by id, as a missing one. `?team=` names a team
   as the labels list does (hidden or unknown: `404`). Another org's id is `404`
   in a path and `400` in a body (`templateId`). Every query has a `-- scope:`
   tag (`team` for the list, get and lock; `admin` for the writes; `resolved`
   for the label rows). Routes have rules in `teamrules.go`; Test B has samples
   for the list, `?team=`, the get and `POST /issues` `templateId`, with a
   hidden team template as a mark.

## Create from a template

7. **`templateId` on `POST /issues`**, applied in `Service.CreateIssue`, so the
   web, the API and any later caller (bulk create, LAUN-267) share it. The
   template fills a field only when the request leaves it out (an explicit field
   always wins): empty `description`, `state`, `assignee`; nil `priority`,
   `estimate`, `projectId`; no `labels`. Explicit `priority: 0` wins. Labels are
   a set that the request replaces, not a merge (choice). A request with a
   `milestoneId` does not take the template project (the milestone names its
   own). `dueDate`, `parent`, `cycleId` and `milestoneId` are never templated.
8. **The title is never taken from a template on the server** (choice). The
   `title` of a template is the text the web dialog starts the title field with,
   so the schema keeps `title` required. A caller that wants a prefix sends it.
9. **A default that no longer fits is dropped at create, not an error**
   (choice): an archived state or label, a deactivated assignee, a project the
   caller cannot see. A template of another team, an unknown, hidden or other-org
   id is `400`. `GET` shows `projectId` as null when the caller cannot see that
   project.
   An org template applies to any team. A template is not linked from the issue:
   the issue keeps its own values, and a template delete changes no issue.

## Events and data

10. **Events** `issue_template.created`, `.updated` and `.deleted` (entity type
    `issue_template`), the LAST statement of the transaction. The payload holds
    the template id and its team id only (null for an org template): never the
    name, title or text. Scope: the team for a team template, org for an org
    template. A default switch emits one `.updated` for the template written.
    Nothing notifies. The backfill treats them as always scoped.
11. **Move.** Both tables are `ModeCopy` in `internal/move/registry.go`.

## Web

12. **Settings page** `Settings > Issue templates` (admin only, as the other
    catalogue pages): the list by scope (org, then each team), a dialog to make
    and change one (name, title, description, priority, estimate, assignee,
    project, state and labels for a team template), a default switch, delete
    with a confirm. Members do not see the page; they see the picker.
13. **Picker in the New issue dialog:** a `Template` chip (the `ChipPicker`
    listbox, as the other chips, so keyboard and screen reader work like the
    other pickers) listing the org templates and the chosen team's
    (`GET .../issue-templates?team=KEY`). The team's default is preselected
    when the dialog opens for that team and no title is typed; a change of team
    clears the untouched template fields and lets that team's default apply;
    "No template" clears the fields the template set.
14. **The web fills the form and omits `templateId`** (choice). The dialog
    records which fields the template set. A field is free when it is empty or
    still holds the template's value: only a free field is replaced by another
    template, by "No template" or by a team change. A typed title or description,
    and any field the person changed, is never overwritten. A default the person
    removes stays removed, because the request carries the form and no template
    id (the server would put it back). `templateId` stays for API and MCP callers.

## Updates, locks and limits

15. **An update validates only the fields it changes.** A template whose state,
    project, assignee or label went stale can still be renamed or have another
    field edited; a NEW reference (a label added, a state or assignee changed)
    is checked as on create (`400` for an archived label). The edit dialog shows a
    stale reference as an "Unavailable ..." choice that can be removed. The
    error sentences in Settings are fixed by status and code (`validation_failed`
    gives one sentence that names no server text).
16. **Lock order.** Update and delete take the scope advisory lock first, then
    the row lock (a peek read finds the scope), the order create and the default
    switch use, so two writes cannot deadlock. A test runs concurrent default
    switches.

## MCP

17. **Tools** (full profile; the count is now 27): `list_issue_templates`
    (read-only; `team`, `query`, `limit`, `cursor`) and `save_issue_template`
    (create with no `id`, edit with `id`, delete with `id` and `remove: true`
    and nothing else; refers to states, labels, assignee and project by name;
    no `team` makes an org template; the team cannot change on edit). `save_issue`
    takes `template` (name or id) on create only. The server enforces access: a
    hidden template answers as a made-up one (restricted-token pairs in
    `team_access_integration_test.go`). Other open MRs also add or remove MCP
    tools: the counts in `docs/mcp.md`, `docs/architecture.md` and
    `docs/features.md` need a recount at merge.

## Not built (follow-ups)

18. **Sub-issue templates** and the **"create from template" keyboard
    shortcut** were not built here. LAUN-360 built both: `decisions-T112-sub-issue-templates.md`.
