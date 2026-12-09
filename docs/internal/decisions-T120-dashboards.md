# T120 decisions (LAUN-305): Dashboards

A dashboard is a named page of widgets. A widget is a saved insight: the query
string of `GET /insights` (decisions-T101 #18), a title and a kind (`chart`,
`metric`, `table`). Migration 0193 (`dashboards`, `dashboard_widgets`). It is
stacked on the Insights branch (LAUN-304, T101): it uses `GET /insights` as it is
and changes none of it. The ticket left several choices open; each is taken on
the builder's recommendation and listed here.

## Model

1. **No result and no issue text is stored.** A dashboard holds a name, a
   description, a filter string and widgets (kind, title, query string). A widget
   query is checked with `ParseInsightsQuery` when it is saved and stored sorted
   and URL-encoded. The numbers are never stored: the web runs each widget when
   the page opens.
2. **One insight on many dashboards = a copy of the query.** There is no separate
   "insight" table: "Add to dashboard" on the Insights page copies the page's
   query into a widget. Changing a widget changes that dashboard only. At most 24
   widgets per dashboard and 200 dashboards per owner and org (a 400 after).
3. **Scope.** `personal` (default; the owner only, not even an org admin),
   `org` (every member reads it), `team` (the members who see that team: the
   `team_id` predicate is in the SQL, `-- scope: team`, so a hidden team's
   dashboard is `404` like a missing one and is not listed). A body that names a
   hidden or unknown team is the same `400 validation_failed` (the rule of T20
   for a body reference). `team` is required for the `team` scope and only for it
   (`400` otherwise). Deleting a team deletes its team dashboards (FK cascade; a
   team that still holds issues cannot be deleted anyway). A member who leaves the
   org takes their dashboards.
4. **Who writes.** The owner, and org admins for an `org` or `team` dashboard.
   Only the owner changes the scope or moves a dashboard to another team (`403`
   for others). The owner can be changed (`owner`: a username of a human member
   or `me`) by the owner or an org admin; an agent or a non-member is `400`. A
   personal dashboard cannot change owner (move it to `org` or `team` first). The
   new owner must be under the 200-dashboard cap (`400`), and for a team dashboard
   must see the team (`400`; also checked when the dashboard moves to another team).
   An agent token is `403` on every route (like saved views).
5. **Favourite (LAUN-252)** is NOT built: the favourites feature is not in this
   tree. A follow-up adds a dashboard as a favourite target when LAUN-252 lands.

## Filters and private-team data

6. **Dashboard filters.** `filters` is a query string of filter parameters only
   (the list filters and the four date ranges of Insights; never the measure,
   slice, segment, bucket, points or cumulative). They apply to every widget:
   a key the dashboard sets REPLACES the same key in the widget (the widget keeps
   all its other filters); on a team dashboard `team` is always that team. The
   server returns each widget's `resolvedQuery`; the web sends it to
   `GET /insights`. A combination that does not parse (a range that ends before
   it starts) is `400` at save time, for a widget and for a filter change. If
   stored text drifts into such a clash, the read flags the widget
   (`resolveError: true`, empty `resolvedQuery`): it never runs unfiltered, and the
   web says "Could not apply the dashboard filters".
7. **Run as the viewer.** `GET /insights` runs with the viewer's token, so team
   scope (T101 #2, T20) applies to the viewer, never to the owner: two viewers of
   one dashboard may see different numbers, and no count, group or point comes
   from a row the viewer cannot see. The server never runs a widget for the
   dashboard (there is no run route), so no cached or owner-run result can leak.
8. **Org dashboards leave out private-team data.** An org dashboard is read by
   every member, so its stored text may not name a team-owned row: an org
   dashboard (its filters and its widgets) refuses `team`, `product`, `project`,
   `cycle` and `parent` (`400`, "make it a team dashboard") and an id (uuid) in
   `state` or `label`; moving a dashboard to `org` re-checks them. Every value of
   a key is checked, and a stored query may give a key only once (a second value
   cannot ride along); an unknown key is already `400` (the list filter refuses
   it). This is a GUARD against stored text naming a hidden row, NOT an access
   control: the numbers always follow the viewer (#7). Otherwise the stored `team=SECRET` would tell a member
   who cannot see the team its key. A team dashboard (made inside the team) may
   use them, and its readers all see the team. Moving to personal removes the
   limit. The slices (`slice=team`, `slice=project`) are fine: the answer is the
   viewer's.

## Events and API

9. **Events.** `dashboard.created`, `dashboard.updated`, `dashboard.deleted`
   (entityType `dashboard`, payload `{id}` only), the LAST statement of the
   transaction, for an `org` dashboard with the org scope and for a `team`
   dashboard with that team's scope. A personal dashboard emits nothing. A
   widget add, change, move or delete is `dashboard.updated`. A dashboard that
   stops being personal is `dashboard.created`, one that becomes personal is
   `dashboard.deleted` (with the scope it had). A change of audience between two
   shared scopes (team A to team B, org to team, team to org) emits
   `dashboard.deleted` with the old scope and then `dashboard.created` with the new
   one (the last statement), so the old audience refreshes. Nothing notifies. The web
   refetches the dashboards on any of them.
10. **Routes** under `/orgs/{org}`: `GET/POST /dashboards`,
    `GET/PATCH/DELETE /dashboards/{dashboard}`, `POST /dashboards/{dashboard}/widgets`,
    `PATCH/DELETE /dashboards/{dashboard}/widgets/{widget}`. The two POSTs take
    `s.idem` after the scope check. A widget route answers the whole dashboard. A
    widget move is `position` (0-based; the others close up). Cross-org is `404`.
    `teamrules.go`: `ownRule` for all eight, with Test B samples (a hidden team's
    dashboard by path and the hidden team in a body).
11. **Refresh** is a client action: it refetches the dashboard and runs the
    widgets again (the widget runs are not under the issues key, so an issue
    event does not refresh them).

## Web

12. `/:org/dashboards` (a sidebar entry: personal, workspace and team sections,
    "Create dashboard") and `/:org/dashboards/:dashboard` (a grid of widgets:
    chart, metric, table; move up/down, remove, a small filter form for priority
    and created dates, Refresh, Delete). A bar and a count metric open the issue
    list with the filters the list can express (T101 #15); a point opens its
    issue. The Insights page has "Add to dashboard" (dashboard, title, kind).
    Charts and tables are the Insights components.

## Follow-ups

- Favourite a dashboard (LAUN-252).
- Drag to reorder and a free layout; per-widget size.
- A full filter editor on the dashboard (today: priority and created dates in the
  form; any stored filter is kept and the API accepts all).
- A `get_dashboard` MCP tool (not built: the tool list is changed by other tickets).
