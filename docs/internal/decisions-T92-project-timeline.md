# T92 decisions (LAUN-301): timeline view for projects

A second layout of the projects page: bars by date, milestone markers, a cycle overlay and (when the data
exists) dependency lines. Web only. No migration, no route, no event, no OpenAPI change. The builder chose
every open point below on its own recommendation.

## Where it lives

1. **The Projects page, next to the table.** A "Table / Timeline" switch in the page head (`/:org/projects`).
   The filter bar, the filters and the project count stay as they are, and the timeline draws the same filtered
   rows. A team's projects page and an initiative page do not exist as screens yet: they use this component later
   (it takes a list of projects and nothing else from the page).
2. **Remembered per browser** in the existing projects view (`launchpad.projects.view.v1`): `layout`, `zoom`,
   `tlGroup`, `tlCycleTeam`, `tlShow`. A bad stored value falls back to the default, field by field. The projects
   page has no server view (LAUN-141 stores issue views only), so this is not on the server: moving it is a
   follow-up with the rest of the projects view.
3. **Data: existing reads only.** Projects from `useAllProjects` (the server already hides projects of a team the
   caller cannot see, T20); milestones from `GET /milestones` with no `project` filter (org wide, scoped by
   the route rule; fetched only while the timeline shows); cycles from `GET /cycles?team=` of the chosen team.

## Bars and zoom

4. **A bar runs from `startDate` to `targetDate`, both days included.** Only a target: a one-day bar ending on the
   target (dashed). Only a start: a one-day bar on the start (dashed). Neither: no bar; the row stays in its place
   with the words "No dates", so it is not lost. A completed or canceled project is drawn muted.
5. **Four zoom levels**: day (32 px a day), week (12), month (3.5), quarter (1). The axis shows the day, the
   Monday, the first of the month or the quarter start. The range is the earliest to the latest date (bars,
   milestones, cycles), plus a margin, and always holds today. A "Today" line is drawn. Today comes from the clock
   the page passes in; tests inject it.
6. **Group by**: none, status, lead, initiative (default none). *Amended by #23 and #24 (LAUN-369): initiative is offered; status follows the org order.*
7. *(Dependencies is offered only when a listed project has an edge: #22.)* **Shown properties** (a menu of toggles, remembered): milestones, dependencies, lead, priority, status, health.
   They show as small chips under the name in the left column. Health is the derived one of the table (LAUN-165).
   Default: milestones, lead, status, health.

## Milestones, cycles, dependencies

8. **A milestone with a target date is a diamond marker** on its project's row, titled with its name and date.
   An archived milestone or one with no date is not drawn (the project page lists it).
9. **Cycle overlay**: a "Cycles" menu picks one team (only teams the caller sees; default none). The cycles of
   that team are shaded bands behind all rows with a "C12" label in the axis. The band runs from the `startsAt`
   day to the day BEFORE the `endsAt` day, because `endsAt` is exclusive (it is the next cycle's `startsAt`), so
   two bands never share a day (the UTC date of the instant; the team zone can shift a band by one day: accepted,
   the band is a guide, not a record).
10. *(Amended by #22: the data is wired.)* **Dependency lines are built behind the data.** The project dependency routes (T76, LAUN-274) are not in
    `develop` yet and this branch does not merge them. `ProjectTimeline` takes an optional `dependencies`
    list of `{ blockerId, blockedId }`. With none, the Dependencies property is not offered in the Show menu
    and nothing is drawn. When T76 merges, one follow-up wires the list from the
    edge reads (one call per visible project, or a list route) and the overlay works. Lines go from the right end
    of the blocker bar to the left end of the blocked bar. A line is "violated" by the T76 #15 rule (the blocked
    project has a start date, the blocker has a target date, start strictly before target, neither project
    finished); it is computed here from the dates, so it moves with a drag. Normal lines use `--accent`, violated
    lines `--danger` and are dashed with a "!" word in the table; never colour only.

## Drag to change dates

11. **Writes**: `PATCH /orgs/{org}/projects/{project}` with `{ version, startDate?, targetDate? }`, the same call
    and scope (write) as a project edit; an agent token may write, as for an edit. Only the changed field is sent.
    The server emits `project.updated` (changes `startDate` / `targetDate`) as it always does. Nothing new.
12. **Pointer**: drag the body to move both dates (the length stays); drag the left or right edge to change the
    start or the target. Snaps to whole days. The name link opens the project; a click on a bar does nothing. Escape
    during a drag cancels. A bar with only one date moves that date. The start can not pass the target. A bar narrower than 24 px has no edge
    handles (the body drag still works). The drag listeners are removed when the page unmounts.
13. **Keyboard**: a bar is a focusable group. Arrow Left / Right move both dates by 1 day (Shift: 7 days);
    Alt+Arrow changes the target, Ctrl+Alt+Arrow changes the start (Shift: 7 days, as above). Enter saves, Escape cancels, and leaving the bar (blur) CANCELS too,
    as the live region says ("Press Enter to save, Escape to cancel"). While a save for that project is in flight,
    arrows, Enter, Undo and drags for it are ignored, and the PATCH `version` is the newest known (the larger of
    the list value and the last saved value, kept in a ref), so a second edit after Undo does not meet a 409. A
    live region says the new dates and the result; each bar has `aria-describedby` with a key hint.
14. **Undo**: after a save, a toast says "Moved X to a to b" with an Undo button (10 s). Undo sends the old dates
    with the new `version`. A `409 version_conflict` refreshes the lists and says so; a `403` says the person
    cannot edit it. In both cases the bar goes back to the server dates. While a save is in flight the bar shows
    the new dates.
15. **Read-only**: the web has no scope or role value for a plain member, so the page does not guess. The server
    decides; a refusal reverts the bar and the toast says why (`errorMessage`). A prop `readOnly` turns the drag
    and the keys off (used by tests and by later pages).
16. **Hidden projects**: never drawn, because the list never holds them (T20 #5). Milestones of a hidden project
    never come back, and a milestone whose project is not in the drawn list is dropped.

## Accessibility

17. **A table for screen readers**: the axis is `aria-hidden`; the bars are NOT hidden (they are focusable
    groups with a label and a key hint, so keyboard and screen reader users can move them); the milestone markers
    and lines are `aria-hidden`. A real `<table>` (visually hidden class, read by screen readers) with name, status, start, target, lead, health and milestones with
    their dates, in the drawn order; and "Dependency violated" words. The bars themselves are also reachable
    by keyboard (13) with a label like "Project X, 3 Nov to 20 Nov, status Started, on track". The "Table"
    layout is the full fallback and stays one click away.
18. **Not colour only**: a violated line has a dash and the word in the table; health is a word in the chips;
    overdue bars have a hatch pattern, not only a red fill; milestones are diamonds with a title; focus has the
    normal focus ring.

## Theme tokens

19. **No new token.** Bars use `--accent-solid` and `--on-accent`, the overdue hatch `--danger`, lines `--accent`
    and `--danger`, bands `--surface` and `--border`, text `--text` and `--muted`, focus `--focus`. Every theme
    already defines all of them, so `themeContrast.test.ts` keeps its coverage. Bar text on `--accent-solid` is
    `--on-accent`, the pair the primary button already uses.

## Mobile

20. **Narrow screens**: the left column is 140 px (260 px otherwise, read at render) and the chart scrolls
    sideways in its own box. The bar keeps `touch-action: pan-x pan-y`, so a finger on a bar scrolls; the edge
    handles set `touch-action: none` and drag. Properties chips hide below 640 px. Drag by finger is possible but the keyboard
    and the Table layout are the sure way; not checked on a device.

## Tests

21. `timeline.test.ts` (range, geometry, zoom ticks, shift and clamp, violated rule, cycles, grouping, view
    parse) and `projectTimeline.test.tsx` (draws bars and markers, a fixed clock, keyboard move and save with
    version, undo, 409 and 403 revert, hidden milestone dropped, table fallback, cycle overlay, dependency lines
    from a prop, layout remembered). Pointer drag is tested with fake pointer events in jsdom (no layout):
    positions come from `clientX`.

## Not built

- A server-stored view, a team-projects page and an initiative
  page, a "predicted end" (LAUN-306), drag of milestones, drag to reorder rows, scroll to today on a touch device
  without a button (a "Today" button is there).
- The page never sets `readOnly` (the web has no scope value); only the prop exists. (Dependency wiring, initiative
  grouping and status order were built in LAUN-369: see #22 to #25.)
- Migration number: none used. (0079 stays free for the caller.)

## LAUN-369 follow-up (dependency data, initiative group, status order)

22. **Dependency lines are wired** (amends #10). The page reads the edges of the projects whose `dependencies`
    counts are above zero (one `GET .../projects/{project}/dependencies` each, the same query key as the project
    page, so the cache is shared), only while the timeline shows AND the Dependencies property is on. The edges
    are joined once per pair (`edgesFromReads`). The server already leaves out an edge whose other end the caller
    cannot see (T76), and a line is drawn only when both projects are in the drawn rows. The Dependencies
    property is offered when any listed project has an edge. No route, no migration.
23. **Group by Initiative.** The page reads the initiative list and `GET .../initiatives/{id}/projects` of
    each, only while that group is chosen (the server hides hidden initiatives and projects, T99). A project in
    several initiatives sits under the FIRST one in list order of the initiatives (groups themselves appear in the order their first project is seen in the rows; a row must stay one row, because lines find bars by
    row); a project in none is under "No initiative", last.
24. **Group by status follows the org status order** (`position` from the project status list); a status the list
    does not know goes last, in first-seen order.
25. **Still not built:** the page still never sets `readOnly` (no web scope value; needs an owner decision on how a
    plain member is told apart; the server refusal still reverts the bar). Multi-initiative rows, a server-stored
    view, team and initiative pages, predicted end, milestone drag stay as in "Not built".
26. **Dependencies off means none shown.** With the layer off, the screen reader table has no Dependencies column
    and no edge text (the cached reads of the project page never leak). An edge whose other end is not in the drawn
    rows (filtered out) is named in the table from the edge read, and no line is drawn. While the initiative reads
    are pending or one failed, the timeline keeps the last complete grouping, or stays ungrouped if there is none.
