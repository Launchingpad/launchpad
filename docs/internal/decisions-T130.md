# Decisions T130: display options step 2 (LAUN-365)

Follow-up of `decisions-T85-display-options.md` (LAUN-289, web only). The builder took the recommended option
each time; each is open to the project owner.

Base: this work is on the same branch as LAUN-289 (one MR). The migration was `0128` and is renumbered to the
next free number at merge time (develop holds up to `0204`).

1. **Built in this step:** (a) group by Cycle (the Milestone group is NOT built here: see #2); (c) the estimate total next to the count of a list
   group and a board column; (f) the server sync of the options and their place in saved views.
   **Not built (open items; a follow-up ticket carries them, LAUN-365 keeps them until then):** (b) sub-grouping and swimlanes; (d) hide a board column and drag into
   it, card to top or bottom by key, Space peek; (e) the row and card properties Milestone, Cycle, Links, Change
   request, Time in status, and nested sub-issues; (g) server-side order by due date, status, title; (h) the contrast
   and keyboard test on all three themes (the panel adds no colour token; keyboard tests of T85 still apply).
2. **Cycle group** is display only (like Team and Parent): no drag, no hidden columns. The names come from the
   cycles of each team on the page, fetched only while that group is on (same query keys as the cycle pages; at
   most 30 teams). Cycles: newest first; the team key is added to the name when the page holds two teams (numbers
   repeat). Issues with none go last ("No cycle"). **Lookup limits:** a group whose name is unknown (loading, the
   lookup failed, or beyond the limit) reads `Cycle …abc123` (the end of its id), so headers never repeat, and it
   sorts after the known groups by id.
   **Milestone group (LAUN-279, merged first):** the filter-bar Group select already has `milestone` (project page,
   list and board, `filters.group`, decisions-T66). This record built a second, display-only Milestone option; it was
   dropped when the branch met develop (decision "option A": one milestone grouping, the merged one). The Display
   panel has no Milestone group, and the server refuses it in `display.group` and in a saved view's `display`.
3. **Server copy.** Column `user_view_preferences.display jsonb`, NULLABLE: `NULL` means "never synced" (every row
   from before the migration; the unshipped migration was edited in place for this), `{}` is a real write of the
   defaults. CHECK: null, or an object of at most 8 KiB (the server limit is 4 KiB). `PUT /me/views/{place}` takes
   an optional `display`: absent or `null` keeps the stored value (an older client cannot wipe it), `{}` writes the
   defaults; the list and the answer return it (`null` when never synced).
   **Upgrade case (review fix):** a step-1 user holds local options and every server row reads `display: null`,
   often with a newer `at`. The web treats null (or a missing field) as "says nothing": it never clears a local
   choice, and it pushes the local one up with a new time (so the write is newer than the row). Test:
   `displayOptions.test.ts` and `display.page.test.tsx` (upgrade). The same last-writer-wins rule as the other fields (`at`). Every web PUT carries the
   display the device holds. The web merges on load: the newer time wins per place, a place only this device holds is
   pushed. Known limit: a view change made on a device that has not yet loaded a newer display from another device
   carries its older display (last writer wins, as for the other fields); a reset made offline can come back
   from the server on the next load.
4. **Validation** lives in one package, `internal/viewdisplay`, used by the remembered view (notify) and the saved
   view (tracker): strict JSON (unknown key is `400 validation_failed`), order, group, completedDays 0/7/30/90 and
   the property names are enums, a property list is `null` (the default) or a list (`[]` is a real choice), at most
   4 KiB. The blob stores `{}` for the defaults. Private to the caller: own rows, no event, agents `403` as before.
5. **Saved views.** `config.display` is an optional key of config version 1 (no version bump, no migration: `config`
   is jsonb). A personal view stores it (not when all defaults); a workspace view drops it, like the other display
   keys (T58 #3). On a view page the Display button edits the view's own options (a change is part of "Save changes");
   a workspace view page has no Display button.
6. **Estimate total** shows only when some issue of the group has an estimate: "N pts" with a title that says what it is.
   A screen reader hears ", N points estimated" apart from the count. While more list pages are unloaded the total
   covers the loaded issues only: it reads "N+ pts" ("N or more points" spoken) and the title says so. The board
   loads every card, so its total is exact.
7. **Tests:** `internal/viewdisplay`, `TestViews_Display` (also: null for an old row, another person and another org see no display), `TestSavedViews_Display` (integration), `displayOptions.test.ts`,
   `viewConfig.test.ts`, `display.page.test.tsx`.
