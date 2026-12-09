# Decisions T99: initiatives (LAUN-271)

Status: built. The project owner did not choose; the builder took the option
marked here for each point (the standing rule) and each can be reversed in a
follow-up. Linear calls this the roadmap level: an initiative groups projects
under a goal. This file copies that, small. Updates and health (LAUN-272) and
sub-initiatives were built later (LAUN-273, `decisions-T145-sub-initiatives.md`).

Migration number: `0189_initiatives` (renumbered from 0084 when develop reached 0188).

## The object

1. **Fields.** `initiatives`: `name` (1 to 255), `description` (short text),
   `content` (markdown body; both are cut by the same `maxDescriptionRunes`
   rule as a project), `status`, `priority`, `owner_id`, `team_id` (the lead
   team), `target_date`, `emoji`, `version`, `archived_at`, `created_by`,
   `created_at`, `updated_at`. Names are not unique (as for projects).
2. **Status is a fixed enum**, not a catalogue like T29: `proposed`,
   `planned`, `active`, `completed`, `canceled`. The default is `planned`
   (Linear's default). No started or completed timestamps in v1: LAUN-272 adds
   the update history, and a status change is already an event.
3. **Priority** is the project rule (T3 / LAUN-275): 1 urgent to 4 low; null
   or 0 means none; `priorityLabel` names it.
4. **Owner** is one person: an org member (`resolveMember`, "me" or a username;
   null clears). The FK is `users(id) ON DELETE SET NULL`, like a project lead.
   An agent may be the owner (the check is the same as the project lead).
5. **Lead team** is optional and is the access boundary (see 12). The FK is
   composite `(org_id, team_id)` and `ON DELETE NO ACTION`, never `SET NULL`:
   a null team would turn a restricted initiative into an org-wide one. A team
   delete that finds an initiative on the team is `409 team_in_use` (the
   T26 / T38 shape), checked in the same transaction.
6. **Target date** is a date (`YYYY-MM-DD`) or null. No start date in v1.
7. **Icon** is one optional emoji, the T41 rule (`normalizeProjectEmoji`; at
   most 32 bytes). A change is `initiative.updated` with `"emoji"` in `changes`.
   No logo upload in v1 (avatars are not extended).
8. **Labels reuse the project labels** (T28): org-wide, optional one-level
   groups, admin catalogue. A second catalogue would double the settings page
   for no gain. `initiative_label_assignments (org_id, initiative_id, label_id)`
   with composite FKs and cascade on both sides; at most 50 per initiative;
   `labelIds` on POST and PATCH replaces the set (T28 #4). The project label
   `projectCount` is unchanged (it counts projects only). A label delete
   removes its assignments and emits only `project_label.deleted`; the web
   refreshes the initiative queries on that event.
9. **Archive.** `archived: true` / `false` on PATCH sets or clears
   `archived_at`. Lists leave archived initiatives out unless
   `includeArchived=true`. An archived initiative is still readable by id.
10. **Ordering.** No manual order in v1. The list is keyset-paged by
    `(updated_at, id)` descending, as projects. The web groups and sorts inside
    the loaded list (an org has few initiatives). Manual order is a follow-up.
11. **Delete.** `DELETE /initiatives/{initiative}` is admin scope, hard delete,
    `204`. The projects are NOT touched: the link rows, label assignments and
    resources go by foreign key cascade. No project, document or issue is
    deleted. Event `initiative.deleted` (ids only). No `Idempotency-Key` (a repeat
    is a `404`), as other deletes.

## Team access (T20): the rule, precisely

12. **An initiative is visible when it has no lead team, or the caller sees its
    lead team.** SQL: `team_id IS NULL OR (all_teams OR team_id = ANY(team_ids))`
    (`initiativeScope`, the one-predicate rule of #36 for a project, with one
    team instead of any-of). An org admin sees every initiative. A hidden
    initiative is `404 not_found` in a path, absent from a list, an empty list
    for `?team=<hidden key>`, and a hidden team in a body is `400 validation_failed`
    (unknown team). Never `403`. The initiative is NOT hidden or shown because of
    its projects: an org-level initiative whose projects are all hidden is still
    listed, with no project and zero counts.
13. **What a restricted member sees of a visible initiative.** The fields
    (owner and labels are org-wide, T20 #7 and #8); the lead team (the member
    sees it, since that is why the initiative is visible); and:
    - **projects**: only the projects the caller sees (T20 #36, `projectScope`),
      with the project's own redaction (teams shown are the visible ones; issue
      counts hold only issues of visible teams, T20 #37);
    - **rollup**: computed ONLY over those visible projects, in SQL (`projectScope`
      inside the aggregate). `projectCount`, the state counts and the issue counts
      never include a hidden project. There is no other count of the links
      anywhere, so there is no oracle for "how many projects are hidden". Two
      callers with different access can see different numbers; that is the rule;
    - **resources**: external links to everyone who sees the initiative (an admin
      typed them for the initiative, not for a team); a document resource only
      when the document is visible (T20 #38, `documentScope`).
14. **Writes are admin scope only** (create, edit, delete, link and unlink
    projects, resources): the roadmap is an org-level object, like products,
    project labels and statuses. `403 forbidden` for a member or an agent
    (agents cannot hold admin scope), BEFORE any lookup, so a restricted member
    gets `403` and never learns of a hidden id. An admin sees every team, so no
    write has a hidden-project case; an unknown or other-org project id in a body
    is `400 validation_failed`, a document likewise. Allowing members with
    `write` (for example project leads linking their project) is a follow-up.
    The ticket text "agents may read" holds: read scope lists and gets.
15. **Events** carry the scope of the lead team: `events.ScopeTeams(team)` (org
    scope when there is none); a change of the lead team uses `eitherScope(before,
    after)` so the team that loses the initiative still hears of it. The
    payload is ids only: `initiative.created` and `.deleted` carry `id`;
    `.updated` carries `id`, `changes` (field names: `name`, `description`,
    `content`, `status`, `priority`, `owner`, `team`, `targetDate`, `emoji`,
    `labels`, `projects`, `resources`, `archived`) and `version`. Never a name, a
    project id, a label, a URL or a body, so a viewer of an org-level initiative
    event learns nothing about a hidden project. Each is the LAST statement of
    its transaction. Nothing notifies (agents and humans alike); LAUN-272 owns
    reminders.
16. **Access changes.** A member who loses the lead team loses the initiative at
    once (the predicate runs on every request). The web refetches initiative
    queries on the `access` event, like the other org lists.

## Projects in an initiative

17. **Many to many.** `initiative_projects (org_id, initiative_id, project_id,
    created_at)`, primary key `(initiative_id, project_id)`, both composite FKs
    `ON DELETE CASCADE` (a project delete detaches it; nothing else changes).
    Index `(org_id, project_id)`.
18. **How links change.** `projectIds` on POST; `addProjectIds` and
    `removeProjectIds` on PATCH (append and remove, not a replace, so two admins
    never lose each other's add; a repeat add or a remove of an absent link is a
    no-op; at most 100 ids per request; a project in both lists is `400`). The
    change is `initiative.updated` with `"projects"` in `changes`. The rows of
    projects are share-locked in id order so a concurrent project delete waits.
19. **Listing.** `GET /initiatives/{initiative}/projects` returns the normal
    Project objects (same filters as `GET /projects`: `state`, `lead`, `team`,
    `label`, `query`, `priority`, `full`, paging) of the visible linked projects.
    Archived projects are left out unless `includeArchived=true`. A hidden
    initiative is `404`.
20. **Rollup shape.** On every initiative answer: `rollup` =
    `{projectCount, states: {backlog, planned, started, paused, completed,
    canceled}, issueCounts: {total, scope, done, started, canceled}}`. Only
    visible, non-archived projects count. The issue counts add the project issue
    counts (visible teams only, T20 #37) of the projects that are not canceled
    (a canceled project is not scope). Progress is `done / scope`, worked out in
    the web. One grouped query per page of initiatives (no N+1).

## Resources

21. **Table.** `initiative_resources`: `id`, `org_id`, `initiative_id`, `label`,
    `url`, `document_id`, `created_by`, `created_at`, `updated_at`. A CHECK says
    exactly one of `url` and `document_id` is set. Composite FKs to
    `initiatives` and `documents` with cascade (a document delete removes its
    resource). Read order: `created_at, id` (no manual reorder in v1; follow-up).
    At most 20 per initiative (`409 conflict` over the cap, counted under the
    initiative row lock).
22. **Links** follow T69 (project resources): `http` or `https` only, a host, no
    user info, no control or invisible formatting character, at most 2048 bytes;
    the label is 1 to 100 characters, no control and no bidi or zero-width
    character. The server NEVER fetches the URL (no preview, no `netguard` call).
    The web renders a plain `<a target="_blank" rel="noopener noreferrer">`.
    T69 is an unmerged branch, so the checks live in `initiatives.go`; merging
    both leaves a duplicate to unify (follow-up).
23. **Documents.** A resource may point at a document (`documentId`; the label
    defaults to the document title). It follows T20 #38 on read. When LAUN-302
    (team-scoped documents, !330) merges, the document resource read MUST be
    rechecked with the new `documentScope` and a restricted-member sample added
    to the team-rules matrix then. Documents have no
    new attachment path; the link is a pointer.
24. **Routes.** `GET .../resources` (read), `POST` (admin, `Idempotency-Key`
    after the scope check), `PATCH` and `DELETE .../resources/{resource}` (admin).
    A change bumps the initiative's `version` and `updated_at` and emits
    `initiative.updated` with `"resources"`.

## The routes and wiring

25. `GET /initiatives` (read; filters `status` (list), `owner` (username, `me`,
    `none`), `team` (key or id), `label` (id or name, a group matches its labels),
    `query` (name), `full`, `includeArchived`), `POST /initiatives` (admin,
    `Idempotency-Key`), `GET`, `PATCH` (admin; optional `version`
    compare-and-swap, `409 version_conflict`) and `DELETE` `/initiatives/{initiative}`.
    Route authority is `router.go`; `openapi.yaml` and `teamrules.go` agree
    (list and path rules enforced; every write is `adminRule`).
26. **Sidebar switch.** `orgs.initiatives_enabled boolean NOT NULL DEFAULT false`;
    `GET /orgs/{org}` returns `initiativesEnabled`; `PATCH /orgs/{org}` (admin,
    `org.updated` with `"initiativesEnabled"` in `changes`) sets it. The switch
    decides ONLY whether the web shows the sidebar entry and its pages. The API
    is always on (agents and the MCP read initiatives either way); it is a
    display setting, not a gate or a permission. The Organisation settings page
    has the toggle.
27. **MCP.** `list_initiatives`, `get_initiative`, `save_initiative` (create or
    update; `projects` and `removeProjects` by name or id; `labels` by name or
    id; `owner`, `team`, `status`, `targetDate`, `emoji`, `priority`,
    `archived`) and `save_initiative_resource` (add a link or a document, edit,
    `remove: true`). The save tools need an admin token (an agent token is
    refused by the REST scope; the tool text says so). Golden updated.
28. **Move bundle.** `initiatives`, `initiative_projects`,
    `initiative_label_assignments` and `initiative_resources` are `ModeCopy` in
    `internal/move/registry.go`; the drift test passes.
29. **No IP, no User-Agent**; no secret anywhere; no outbound request.

## Room for the next tickets

30. **Sub-initiatives (LAUN-273).** `initiatives.parent_id` exists, nullable,
    with the composite self FK `ON DELETE SET NULL (parent_id)` and an index.
    Nothing reads or writes it and the API does not name it: no depth or loop
    check yet. LAUN-273 owns the rule, including whether a hidden child counts
    in a parent's numbers (this record's #13 says: never; keep that).
31. **Updates and health (LAUN-272).** An `initiative_updates` table can follow
    `project_updates` (composite FK, ids-only events, scope of the lead team).
    `initiatives.version` and the `changes` list are already what its property
    change feed needs. The `status` word set is fixed, so health stays a
    separate field.
32. **Not built, on purpose:** initiative updates and health, sub-initiatives,
    saved views as tabs, the initiative graph, search and palette
    entries, reactions on an initiative, a logo, manual order, resource
    reorder, members creating initiatives, notifications and reminders,
    inclusion in `GET /export` and in the Linear importer. (The `initiative`
    filter on `GET /projects` and the initiatives on the project page were
    listed here and are built: #34 to #37, LAUN-387.)

33. **Lead team race.** `resolveTeam` runs before the insert or update with no
    team lock. A team delete between the two holds FOR UPDATE on the team row;
    the write then fails the `initiatives_team_fk` foreign key. The service maps
    that to `400 validation_failed` (unknown team), never a 500. The delete side
    counts initiatives under the same row lock (#5).

## Follow-up LAUN-387 (project page link, filters)

34. **`GET /projects?initiative=<id>`** keeps the projects linked to that
    initiative. The id must be a UUID (else `400`). The initiative scope (#12)
    is inside the SQL, so a hidden or made-up id is the empty list, the same
    answer, never `404` or `403`. The project scope still applies.
35. **`GET /initiatives?project=<id>`** keeps the initiatives that hold that
    project. The project scope (T20 #36) is inside the SQL, so a hidden or
    made-up project gives the empty list and no initiative name leaks through a
    hidden project. The initiative scope applies as always.
36. **Project page (web).** Shows a row of links to the initiatives from #35,
    nothing when there is none, and a short fixed error line if the read fails.
    It reads one page of 50, so a project in more than 50 initiatives shows the
    50 most recently updated. It does not depend on `initiativesEnabled` (a
    display switch for the sidebar only).
37. **Still not built:** include in `GET /export`, search and palette entries,
    members linking projects (needs an owner decision on #14), manual order,
    reactions and logo, the T69 / T99 URL validator unification, saved views,
    graph, custom statuses.
