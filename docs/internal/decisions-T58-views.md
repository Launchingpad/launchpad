# T58 decisions (LAUN-253): saved issue views

First slice, accepted by the project owner from a probe. A view is a named,
saved set of filters and display choices for the issue list or board. Out of
this slice: project views, initiative views, subscriptions, a per-team scope,
favourites (LAUN-252) and typed filters (LAUN-288). The wire shapes are in
`server/api/openapi.yaml`. Judgment calls of the builder are marked.

## Model

Merge order: this MR (!285) merges after favourites (!277, migration 0051), because the
migration chain must stay contiguous in merge order. (LAUN-393: on develop today there is no 0051; the saved views migration is 0052.
`server/db/migrations` is the authority for a number.)

1. **One table, `saved_views` (migration 0052).** `id`, `org_id`, `owner_id`,
   `scope` (`personal` or `workspace`), `name` (1 to 100 characters),
   `description` (at most 2000), `version`, `config` (jsonb, at most 32 KiB) and
   two times. The owner is the composite foreign key `(org_id, owner_id)` to
   `org_members` with `ON DELETE CASCADE`: a member who leaves takes their views
   with them, including workspace views they own (judgment call: an owner-less
   workspace view has nobody to edit it, an admin can still make a new one).
   Another org's row cannot be named. The down drops the table.
2. **The config is a versioned JSON blob** of the remembered-view object
   (decisions-T23): `{version, filters, layout, sort, groupBy, hideEmpty,
   hiddenColumns}`. `version` is `1` and the server refuses any other value.
   `filters` is an opaque object to the server (only: it is an object, the blob
   is at most 32 KiB, checked on a conservative bound of the jsonb text form
   (which adds a space after each `:` and `,`), so a config near the limit is a
   `400`, never a database error; a NUL character in the name, description or
   filters is `400`); the web writes the keys it already has (`team`, `product`,
   `state`, `assignee`, `project`, `label`, `priority`, `q`). LAUN-288 (typed
   filters) and LAUN-289 (display options) add a version number and migrate the
   stored blobs; the `version` column mirrors `config.version` so a migration
   can select by it. The envelope enums (`layout`, `sort`, `groupBy`) are
   checked; an unknown key is `400`.
3. **A workspace view stores filters only** (the project owner's rule). The
   server drops `layout`, `sort`, `groupBy`, `hideEmpty` and `hiddenColumns`
   from a workspace config, so what a viewer sees in a shared view uses the
   viewer's own display choices. The web does not send them.
4. **A view holds no issue and no team.** It is re-run as the VIEWER: the web
   sends its filters to the ordinary issue list, so team access (decisions-T20)
   always applies. A view whose filter names a hidden team shows no hidden issue
   (the list answers the filter as an unknown team, T20 #17). A link to a view
   needs a sign-in and gives no access. Filters changed on the view page are
   temporary until "Save changes".

## Who may do what

5. **Personal:** only the owner reads or writes. Another member's personal view
   is `404`, as a missing one. **Workspace:** every member of the org reads it;
   the owner and org admins (role admin with the admin scope) change or delete
   it; any other member gets `403 forbidden` (they can read it, so `403` names
   nothing hidden). Only the OWNER changes the scope: an admin who is not the
   owner cannot take a shared view private (`403`). A PATCH with `"scope": ""` is
   `400` (a POST without a scope is personal). A change and a delete read the row
   with `SELECT ... FOR UPDATE` and write the scope they read, so an admin's rename
   racing the owner's "make personal" cannot write `workspace` back, and the events
   (`view.updated` only for a view that stayed workspace) match the final state.
6. **Agents get `403 forbidden` on every view route** (judgment call): a view is
   a bookmark of the web UI, the MCP server has no view tool, and an agent has
   no personal list to keep. This covers org views too: an agent that needs a
   filter calls the issue list with the parameters.
7. **At most 200 views per owner and org** (`400`), counted under an advisory
   lock on (org, owner), as the remembered-view cap (T23 #6).

## Routes, events, idempotency

8. Routes under `/orgs/{org}`: `GET` and `POST /views`, `GET`, `PATCH` and
   `DELETE /views/{view}`. Read scope reads, write scope writes. Each route has
   a rule in `teamrules.go` (`own`: no team row, tests A to D). No `Idempotency-Key`
   on PATCH and DELETE (a repeat of the DELETE is `404`); the POST mounts `s.idem`
   after the scope check. No IP, no User-Agent, no secret anywhere.
9. **Personal views emit no event** (per-user private rows, decisions-T13 #32).
   **Workspace views emit `view.created`, `view.updated`, `view.deleted`** with
   `entityType view`, the view id as entity id and a payload of the view id only
   (never the name, description or filters), scope `org` (every member reads it),
   as the LAST statement of the transaction. A view that becomes workspace emits
   `view.created`; one that becomes personal emits `view.deleted`. Nothing
   notifies. The web refetches the list on any of the three.
    **Scope change drops display choices.** A view that goes personal to workspace
    loses `layout`, `sort`, `groupBy`, `hideEmpty` and `hiddenColumns` (#3); a later
    switch back does not restore them. The edit dialog sends the STORED config with a
    scope change, never the temporary filters on screen.
    **Stored ids are not checked.** The server does not look inside `filters`, so a
    stored team key, project id, label name or assignee name is not checked against
    what a reader may see. A workspace view can therefore publish an identifier the
    creator can see (never a name, a title or an issue: the view holds none, and the
    re-run is the viewer's own, #4). Accepted limit.
    **Member removal.** The `(org_id, owner_id)` foreign key cascades when a member
    leaves, so their views go with no `view.deleted` event; other clients refresh the
    list at the 30 s stale time. LAUN-332 (`RemoveMember`, T54) removes the
    membership row and relies on its foreign keys for per-member rows, so the cascade
    still holds there; it emits no event either.
10. **Duplicate is a client action:** a `POST` of the same config as a personal
    view named "<name> (copy)". No route.

## Move bundle and tests

11. `saved_views` is in the move registry as `ModeCopy` (the drift test), no
    sealed column. It is copied in one piece: the owner is in `org_members`, which
    is restored first.
12. **Web:** `features/views/`. The sidebar Views section gets an "All views" link
    and the caller's own personal views first, then the workspace views (15 in all), above the old presets. The Views page lists
    Personal and Workspace views, with the empty state and "Create new view" (a
    dialog: name, description, Save to; then the view page, where the filters are
    set). The view page reuses `IssueBrowser` (list and board) with its filters in
    page state, a breadcrumb "Views > name", and a menu: Rename, Edit, Duplicate,
    Delete. "Save as view" is a button in the filter bar and Option+V (the
    physical `V` key; ignored while typing or with a dialog open) on the issue
    pages; it is off on a cycle, product or project page (their `extra` filters are
    not part of a view). Not in this slice: the Issues/Projects toggle of Linear's
    create screen (projects are a later slice), favourites, the `O` then `V` jump.
13. **Tests:** `saved_views_integration_test.go` (scopes, roles, events and their
    payload, validation, NUL, empty scope, size near the limit, the rename and scope
    race, agents, cross-org, cap and cascade, hidden-team filter),
    the move registry drift test, `viewConfig.test.ts` and `views.page.test.tsx`.
