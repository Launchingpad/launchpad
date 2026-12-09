# T142 decisions (LAUN-380): save a project as a template

Follow-up of T98 (LAUN-278). Wire shapes are in `server/api/openapi.yaml`.
Choices the ticket left open are marked (choice).

## Built

1. **Route.** `POST /projects/{project}/save-as-template`, body `{name, team?}`
   (`team` as `POST /project-templates`: empty makes an org template). Admin
   scope, like the template create route; `s.idem` after the scope check; `201`
   with the template. The service builds a `ProjectTemplateInput` from the
   project and calls `CreateProjectTemplate`, so every T98 rule holds: limits,
   unique name per scope (`409`), scope lock, the one `project_template.created`
   event (ids only), validation. No migration. (choice: a path route, so a hidden
   or other-org project is `404` like every project path.)
2. **What is copied.** Description, content, emoji, status, lead, project
   labels (up to 50), open milestones (up to 20, in order), open issues (up to
   100 with sub-issues). Description and content are cut to the template caps,
   titles to 255 characters. An issue's title, description, priority, estimate,
   assignee, labels (org labels or its own team's, not archived), milestone and
   due date are kept. (choice)
3. **What is left out.** Issue state (a project made from the template starts at
   each team's default state); issues that are done, canceled or archived; issues
   below the second level; a due or target date before the base day or more than
   3650 days after it; the project priority (T98 has no priority default).
4. **Dates.** Offsets in days from the project start date; with no start date,
   from the UTC creation day of the project. A project with a start date gives a
   start offset of 0. (choice)
5. **Access (T98 #9).** Only what the caller sees is copied. The template's teams
   are the project's teams the caller sees, plus the teams of the copied issues;
   issues of a hidden team are left out. The saved template therefore names no
   hidden team and is visible to the caller. A project with no visible team is
   `404`. An admin sees everything. Test: `TestSaveProjectAsTemplate` builds a
   caller with `selected` access by hand (a restricted member cannot call an
   admin route; an admin-scope agent with `selected` access can).
6. **Web.** "Save as template" on the project page (admins only) opens a small
   dialog (name) and links to Settings, Project templates. The template editor
   now edits the template content and emoji, and each preset issue's
   description, estimate and due offset.

## Known limits (review)

6a. **No snapshot.** The project, teams, labels, milestones, issues and issue
   labels are read in separate queries, not in one transaction. A concurrent
   edit can give a mixed copy (an issue without its newest label, a milestone
   index that points at a milestone that is gone) or a spurious `400` (a label or
   member removed between the read and the template write). A retry fixes it.
6b. **Silent trimming.** The copy cuts without a signal to the caller: at most
   10 teams (extra project teams are dropped, and an issue of a team that does
   not fit is dropped with its sub-issues); issues of teams the caller cannot
   see; at most 100 issues with sub-issues and at most 20 milestones (the first
   ones in order are kept); a date before the base day or past 3650 days becomes
   no offset; description, content and titles are cut to the template caps; an
   open child of a closed or hidden parent is promoted to a top-level preset
   issue; a sub-issue below the second level is dropped. The 201 body is the
   template only: no `omitted` counts (choice: not built, a follow-up if wanted).

## Not built

7. **MCP tools to write templates.** None: the template routes are admin scope
   and AGENTS.md says no MCP tool for an admin-only route. Note: `save_issue_template`
   (T79) is an admin-scope tool and exists, so this rule is not applied the same
   way everywhere; adding `save_project_template` is a small follow-up if the
   owner wants it. `list_project_templates` already exists.
8. Preset issue state, assignee and issue labels in the web editor (they are kept
   as stored on an edit); the editor of sub-issue details.
9. Update a project from a later template version; a project priority default in
   a template; an event when a team delete cascades a team template (T98 #28).
