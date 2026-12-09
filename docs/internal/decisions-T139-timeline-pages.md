# T139 decisions (LAUN-370): timeline pages for teams and initiatives, milestone drag

Follow-up of T92. Web only. No migration, no route, no OpenAPI change, no event, no MCP tool (LAUN-380 owns MCP).

1. **Team timeline page**: `/:org/team/:team/timeline` (sidebar link "Timeline" under each team). It filters the
   org project list (`useAllProjects`, already scoped by team access, T20) to the projects that list the team and
   draws them with the T92 component. A team key the caller cannot see is the same "Team not found" as an unknown key.
   A hidden project is never in the list, so never drawn.
2. **Initiative timeline**: a "Show timeline" button in the Projects section of the initiative page. It draws the
   projects of `GET .../initiatives/{id}/projects` (the server hides hidden projects, T99). Nothing extra is
   fetched until the button is pressed.
3. **One shared component, `ScopedTimeline`**: the T92 `ProjectTimeline` plus its layers (org milestones dropped for
   projects not in the list, cycles of one chosen team, dependency edges, initiative grouping) and the same
   controls. The view (zoom, group, cycle team, shown properties) is remembered in the browser under
   `launchpad.timeline.view.v1`, one view for both pages. Nothing is stored on the server.
4. **Milestone drag** on every timeline (also the Projects page): drag a diamond, or focus it and press Left or
   Right (Shift: 7 days), Enter saves, Escape or leaving cancels. It sends `PATCH /milestones/{id}` with only
   `targetDate` (write scope). The milestone route has NO version check (`UpdateMilestoneInput` has no `version`),
   so none is sent; a repeat while a save is in flight is ignored. A refusal puts the marker back and a toast says
   why. A toast offers Undo for 10 s (sends the old date). `readOnly` turns it off. The markers are now focusable
   groups with a label (they were `aria-hidden`); the screen reader table still lists every milestone.
5. **Review fixes.** A saved project (and a saved milestone) is written into every cache that holds it before any
   refetch: `projectsAll`, the initiative project lists and the milestone lists; `refreshProjects` also
   invalidates the initiative project lists, so a bar does not snap back on the initiative page. An Undo toast
   belongs to one move: when the milestone moved again, Undo is skipped with a toast; an Undo or a move while a
   save is in flight says so. Undo shows the old date while it saves.
6. **Milestone markers are one labelled control** (`role="button"`, "milestone marker"), with a roving tab stop: one
   per project row (the last focused, else the first); Up and Down move focus between the row's markers; Left and
   Right (Shift: 7 days) move the date, as before. The screen reader table stays.
7. **`readOnly` is still not passed**: the web has no write-scope or role signal for a plain member (a browser
   session is a cookie; the server refuses and the bar goes back).
8. **No new theme token**; no new route in `router.go`.

## Not built

- **Server-stored timeline view**: no migration is allowed here, and `user_view_preferences.display` is checked
  key by key by `internal/viewdisplay` for list and board display options (T85/T130); adding timeline keys there is a
  server change with its own validation. Left for a ticket that owns a migration or the `viewdisplay` change. The
  view stays in the browser.
- **Predicted end date** from the project graph (T84): `GET /projects/{project}/graph` is one call per project and
  the prediction is a per-project read, so a list of N projects means N calls. Not cheap; not built.
- A touch-device check, drag to reorder rows, a team timeline for projects by a route filter (the list is filtered
  in the browser), multi-initiative rows.
