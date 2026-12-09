# Decisions T85: display options for the list and the board (LAUN-289)

Follow-up of LAUN-109, LAUN-141 and LAUN-171 (`decisions-T23-view-preferences.md`). Linear reference:
display options and board layout. The builder made the choices below on a recommendation; each is open
to the project owner. This record covers what is built in the first step and what is not.

1. **Web only, no migration, no API change.** The server table `user_view_preferences` is typed: `sort` and
   `group_by` have CHECKs with fixed values (T23 #1, #16). A new sort or group value would be `400`. So the new
   options live in a second browser blob and never go to the server. A later step adds migration `0075_*`
   (a `display jsonb` column with a size CHECK, plus openapi, sqlc, schema and the sync). Lower numbers belong to
   open MRs, so that migration merges after ALL lower migrations (check the numbers when it is built).
2. **Storage.** `localStorage` key `launchpad.display.v1:<org>:<user>`: `{ place: options }`, same place key as
   T23 (`placeKey`), at most 100 places (oldest by `at` goes first), every read cleaned against allowed sets.
   Any read or write can throw: the page then shows the defaults. A change in another tab shows (storage event).
   The panel says so, and says that saved views do not hold the options. With storage blocked the choice lasts in memory
   until the page closes. A stored list of unknown properties only reads as the defaults (an empty list is a real choice).
   Choices do NOT follow the person to another device in this step (judgment call, see #1).
   "Reset view" clears the display options of the place too.
3. **Options built:**
   - Order by: Default (the existing Sort control), Status, Due date, Title. Plus Reverse. The new orders are
     applied in the page, inside each group, as Priority already is (T23: the server has no such order). The list
     loads in pages, so a client order (or Reverse) is exact only for the loaded issues; the list hint says "(loaded issues)" while more pages exist; the board loads every card. Due date:
     no date last (also when reversed). Status: state type, then the state POSITION (the lowest over the teams, as the groups use it), then the name. Title: natural, case-insensitive.
   - Reverse does not apply to Manual. With Manual and a new order, the new order wins and dragging is off
     (the hint says why and offers "Switch to Manual").
   - Group by (list and board): None, Team, Parent issue, in addition to the five of LAUN-171. The option lives in the
     Display panel ("Default" means the board's own Group select, or Status on the list); while an extra kind is on, the
     older board select is disabled and its title says why, and the hint offers a "Group by: Default" button. They are display
     only: no drag, no hidden-column entries, no Columns control, no "+" create button. The server `groupBy`
     field is untouched (it keeps `state` while an extra group is on).
   - Show or hide: sub-issues (an issue with a parent), completed or canceled issues older than N days (Off, 7, 30, 90; by `completedAt` or
     `canceledAt`). They hide rows in the page only; the count of a group counts what is shown.
   - Properties on a row and on a card. Row: ID, Status, Priority, Assignee, Project, Labels, Updated (on by
     default) and Due date, Estimate, Created (off). Card: ID, Priority, Assignee, Project, Labels (on by default) and Status, Due date, Estimate, Created, Updated (off). The
     card's "Created" line was phone-only and on by CSS; it is now a choice (off by default, at every width when on): a small
     change of the phone default: phones lose the Created line until it is chosen (judgment call). The old `.cardDate` CSS is gone. A hidden row property keeps its grid
     cell empty so the columns stay aligned (judgment call: no new grid per combination). Due date, estimate and
     created on a row sit with the labels.
   "Empty groups" is not an option: the list never draws an empty group, and the board has "Show empty columns"
   (LAUN-163).
4. **Not built (follow-ups):** group by Cycle and Milestone (names need lookups); sub-grouping (list rows,
   board swimlanes, collapse a swimlane); counts or estimate totals per group; nested sub-issues in the list;
   row and card properties Milestone, Cycle, Links, Change request, Time in status; board: hide a column and
   drag into it, a card to the top or bottom by key, Space peek; server sync of the options (#1); the options in
   saved views (LAUN-253 `config`, server validated); a dated order for the list from the server.
5. **Control.** A "Display" button in the filter bar (next to Columns), a panel with native controls: selects,
   checkboxes. It opens on click, closes on Escape (focus back on the button) or outside click, and marks panel
   keys `data-no-hotkeys` (T23 #15). All colours are existing tokens, so the three themes need no new variable.
6. **Tests:** `displayOptions.test.ts` (clean, apply, order, groups), `display.page.test.tsx` (panel, keyboard,
   rows and cards react, storage, reset).

Update (LAUN-365, `decisions-T130.md`): the server sync (#1), group by Cycle, estimate totals and the
saved-view `display` key are built; the migration is `0205` (renumbered from the 0128 it was built as), not `0075`.
