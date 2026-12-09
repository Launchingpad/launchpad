# T145 — Sub-initiatives (LAUN-273)

Builds on T99 #30 (`parent_id` reserved in migration 0189). No migration.

1. **One parent.** An initiative has at most one parent, set with `parentId` on
   `POST` and `PATCH /initiatives` (`null` makes it a root). MCP `save_initiative`
   takes `parent` (id or exact name, `null` clears). Writes stay admin scope.
2. **Depth 5.** A tree has at most 5 levels, the root being level 1. The check
   counts the moved subtree, so moving a deep branch under a deep parent is refused.
3. **Errors.** A loop (the parent is self or a descendant, at any length) is
   `409`; a tree that would pass 5 levels is `409`; an unknown, other-org or
   malformed `parentId` is `400 validation_failed`.
4. **Lock.** Every write that changes the tree takes the org advisory lock
   `devops:initiative-tree:<org>` before any row lock, so two moves cannot
   build a loop together.
5. **Visibility (T20, T99 #12).** A hidden initiative is absent. `parentId` is
   `null` when the parent is hidden from the caller. `childCount` counts only
   visible, not archived children. A hidden node ends its branch: nothing below it
   is counted, even if the caller could see the descendant.
6. **Rollup.** The rollup of an initiative covers its own projects and those of
   its visible, not archived descendants. A project linked twice in the tree counts
   once. `directProjectCount` is the count of the initiative's own links.
7. **Filters.** `GET /initiatives?parent=<id>|none` (a hidden id is an empty
   list). `GET /projects?initiative=<id>` and
   `GET /initiatives/{id}/projects` include descendants unless
   `initiativeDirect=true`.
8. **Delete.** Deleting an initiative keeps its children as roots and bumps their
   `version` (`BumpInitiativeChildren`). No sub-initiative is deleted.
9. **Events.** Unchanged: ids and field names only; a parent change adds
   `"parent"` to `changes`, never a name.
10. **Web.** The list nests children under their parent inside a group and folds
    them (fold state in `localStorage`, per org, device only). The edit dialog has
    a Parent picker (only valid parents). The initiative page has a Sub-initiatives
    section and "Add sub-initiative", and the Projects section can show or hide
    projects of sub-initiatives. "Add sub-initiative" is hidden on a level-5
    initiative and on an archived one (neither is a parent option in the web; the
    server still accepts a child under an archived parent).
11. **Not built:** cross-org trees, a drag to re-parent, a rollup of updates or
    health across the tree.
