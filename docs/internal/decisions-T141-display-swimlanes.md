# Decisions T141: display options step 3 (LAUN-401)

Follow-up of `decisions-T130.md`. Web plus the key check in `internal/viewdisplay`; no migration (the `display`
column is jsonb), no MCP tool (LAUN-380 owns MCP), no new route.

1. **Built:** (b) board swimlanes with collapse; (e) the Cycle property on rows and cards.
2. **Swimlanes.** New display key `lanes`: `none` (default, not stored), `team`, `parent`, `cycle`, `assignee`,
   `priority`. The server checks the value (`viewdisplay.Options.Lanes`, `400 validation_failed` otherwise) and the
   OpenAPI `ViewDisplay.lanes` lists it. A personal saved view holds it as `config.display.lanes`; a workspace view
   drops it (T58 #3). The Display panel shows the select on a board only.
3. **Rules.** Lanes apply only to a plain STATE board (no Display group, no group-by other than state, no
   milestone group). Each lane is the board's column row (same columns, so they line up) holding the lane's cards;
   a lane with no cards is not drawn; lane order: priority urgent to low then none, others by name, no value last,
   cycle newest first. A lane header is a button with `aria-expanded`; it shows the count and the estimate total.
   Collapsed lanes live in memory only (not stored, not synced).
4. **Drag in a lane.** A card can be dragged to another column of ITS lane: the state changes. The order inside a
   column is not saved (`reorder` is off, like a non-Manual sort), "+" in a column is off. A card does not change
   lane by drag (a lane is display only, like the Display groups of T130 #2). Each lane has its own drag instance.
5. **Cycle property.** `cycle` joins the property enum (not on by default, so the defaults are unchanged). It shows
   the cycle name from the same lookup as the Cycle group (T130 #2); while the name is unknown it reads
   `Cycle …abc123`. The lookup runs only while the group, the lanes or the property needs it.
6. **Theme.** No colour token, no `prefs.css` rule: the lane rules use existing tokens only (`themeContrast.test.ts`
   checks that every `var()` in the lane block is defined in `tokens.css`). The Linear board with no lanes has no
   changed rule.
   **Keyboard and selection (review fix).** The j and k walk follows the screen: lane by lane, column by column, and
   leaves a folded lane out (the page keeps the folded set, keyed `kind:laneKey`, so a shared key does not stay
   folded across kinds). A drag holds the selected cards of the dragged card's lane; a drop removes only the moved
   cards from the selection (`spendSelection`). Column heads inside a lane are h3. A same-column drop says
   "Reordering inside a swimlane is not available".
   **Deploy order.** An older server answers `400` to a PUT whose `display` has `lanes` or the `cycle` property
   (strict keys): deploy the server first, then the web app.
7. **NOT built (still open, carry to a follow-up):**
   - Sub-grouping on the LIST (a second level inside a group); lanes are for the board only.
   - Board: hide a column and drag into it is NOT in this step; hiding a column already exists (LAUN-163), dragging into a hidden column does not. Card to column top or bottom by key, and Space peek, are not built.
   - Properties milestone, links, change request, time in status: the issue list has no field for a link count, a change request or the time in the state (and a milestone name needs a lookup per project). They need an API field first. Nested sub-issues are not built.
   - (g) server-side order by due date, status, title (needs a new keyset order and its own record). The list order stays exact for the loaded issues only.
   - Lane scroll sync (each lane scrolls sideways on its own) and a lane that takes a drop (change assignee, priority or cycle).
   - A browser check of the three themes and of the keyboard walk across lanes; only jsdom tests ran.
8. **Tests:** `viewdisplay_test.go`, `displayOptions.test.ts`, `display.page.test.tsx`, `themeContrast.test.ts`.
