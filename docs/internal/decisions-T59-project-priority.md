# T59 decisions (LAUN-275): project priority

A project can carry a priority, shown, sorted, filtered, grouped and set in bulk in the project list. This note lists
the judgment calls (the owner's rule: build on the recommendation and write it down). The wire shapes are in
`server/api/openapi.yaml`. It follows `decisions-T41-project-emoji.md` for the event rule.

## Model

1. **One nullable column, issue numbers.** Migration 0053 adds `projects.priority smallint`, NULL when none. A CHECK
   allows only NULL or 1 to 4. The numbers are the issue numbers (1 urgent, 2 high, 3 medium, 4 low), so one scale
   means one thing everywhere. Issues store 0 for none; a project stores NULL (the ticket asked for a nullable
   column), and the API maps both ways (#2). Existing projects stay NULL. The down drops the column (every project
   priority is lost). This migration is number 0053. golang-migrate applies only versions above the
   database's current one, so a gap or a late merge of a lower number is skipped silently. The merge order is fixed:
   favourites 0051 (!277), views 0052 (!285), this one 0053, then comment threads 0054 and drafts 0055. This MR
   merges after !277 and !285. (LAUN-393: on develop today 0051, 0054 and 0055 do not exist; the migrations that
   merged are 0050, 0052, this one 0053 and 0070. The files in `server/db/migrations` are the only authority for a number.)
2. **Wire shape.** A project read has `priority` (integer 1 to 4, or null) and `priorityLabel` (`Urgent`, `High`,
   `Medium`, `Low`, `No priority`). `POST` and `PATCH` take `priority` 0 to 4 or null: 0 and null mean none (the
   issue habit of 0 keeps working; the read never shows 0). Another number is `400 validation_failed`.
3. **No new route, no new team rule.** It rides the existing project routes; `LockProject` and the project select
   still decide who sees and writes (`404` for a hidden or other-org project). Agents may set it (like the emoji).

## Events

4. **A change is a content change** (as T41 #6). It goes through `UpdateProject`, bumps `version` and `updated_at`,
   and emits `project.updated` with `"priority"` in `changes`, the LAST statement of the transaction. The payload
   holds the field name only, never the value. A PATCH with the same value writes nothing.

## List filter and MCP

5. **`GET /projects?priority=`** is a comma list of 0 to 4 (0 means none); a project matches any of them. A bad item
   is `400`.
6. **MCP.** `save_project` takes `priority` (integer, nullable; 0 or null clears). `list_projects` takes
   `priority` (comma list as above). `get_project` passes the REST body through. The tool count is unchanged; the
   full-profile golden changed by two properties.

## Web

7. **Sort.** A "Priority" sort key: urgent first when ascending; a project with none is last in BOTH directions
   (as the lead and target date sorts do); a tie falls back to the name.
8. **Group.** `groupBy` in the remembered view (`launchpad.projects.view.v1`, per browser, like the sort and the
   filters): `product` (the old behaviour, still switched by the "Group by product" checkbox and its own key) or
   `priority`. "Group by priority" is a checkbox next to it; when on, the product box is hidden. Groups run Urgent,
   High, Medium, Low, then No priority; an empty group is left out. An old stored view has no `groupBy`: it reads as
   `product`.
9. **Filter.** A "Priority" chip (multi, with a "No priority" choice) in the filter bar; `priorities` is part of the
   remembered view. It counts in the "Clear (n)" number.
10. **Column.** The "Priority" column (it existed, hidden) now shows the icon and the label. It stays hidden by
    default.
11. **Set it, one project.** A "Priority" section on the project page (a select of the five values), with a fixed
    error sentence (no server text on the screen).
12. **Set it, many.** The list has a checkbox column ("Select all" in the head, one per row). A bar appears with
    "N selected", "Set priority" and "Clear selection". There is NO batch route for projects, so the web sends one
    `PATCH` per project at once (no `version`, so it never loses to a concurrent edit of another field) and says how
    many failed in a toast. This does not depend on the issue batch route (LAUN-345).
13. **Context menu and shortcut.** A right click on a row opens the same five-value menu at the pointer: it acts on
    the whole selection when the row is in it, else on that row. The `p` key opens the menu for the selection (no
    effect with no selection, while typing, or with a dialog or menu open). The menu marks the shared current value.
14. **No drag.** The ticket's "drag a project into a group" is NOT built: the project list has no drag, and a drag
    between product groups has no meaning (a project is in several products by its teams). Set the value with the
    menu, the bar or the page. A follow-up ticket may add it.
15. **Create form.** The create and edit dialog does not carry priority; set it on the page, the list or the API.
