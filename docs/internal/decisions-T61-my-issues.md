# T61 decisions (LAUN-292): My Issues tabs

My issues was the issue list with `assignee=me`. It now has four tabs:
Assigned, Created, Subscribed and Activity. The wire shape is in
`server/api/openapi.yaml` (`listIssues`). The owner's standing rule applied: where the
ticket left a choice open, the builder chose and wrote it here.

## API: four filters on `GET /issues`, no new route

1. **No new route.** The ticket asked for "an activity feed route". The tabs are
   lists of issues, so they use the issue list with four new filters. This keeps
   one query path, one team-scope predicate (T20) and one cursor. The MCP
   `list_issues` tool gets the same four parameters.
2. **`createdBy=me|<username>`**: `issues.creator_id`. An issue made through an
   integration or by an agent has that user as creator, so it shows for them.
3. **`subscriber=me`**: the caller has a stored `issue_subscriptions` row with
   `state = 'subscribed'`. A muted row, and the implicit reasons (creator,
   assignee, commenter), do not count: the Subscribed tab lists what the person
   chose (manually, or by a mention). Only `me` is allowed (another person's
   subscriptions are private). An agent has no rows and gets an empty list.
4. **`involved=me`**: the issues assigned to the caller NOW, with a comment of
   the caller, with a stored `mentioned` subscription row of the caller that is still `subscribed` (a muted mention does not count), or with
   a change request whose author handle is the caller's linked handle on that
   connection. "Was assigned" in the past is not kept: the tab shows the
   current assignee only (the issue activity log is not a per-person index; a
   past assignment of an issue that is now someone else's is out of scope).
   "Had a change request opened" means any state of a change request the
   caller wrote. Order is the list's own (`updatedAt` newest first, the issue's
   last change), not the date of the person's own act.
5. **The handle is still a claim.** T57 #1 allowed a linked git handle to pick
   rows for the Reviews page. `involved=me` is the second permitted use of a git handle as a personal filter (the same kind of use):
   it gives no permission and every row passes the team predicate. The same
   ASCII-only compare as T57 #3 applies.
6. **`blocked=true|false`**: an open blocker is a `blocks` relation from an
   issue that is not completed, canceled or archived, and whose team the caller
   sees. A blocker in a hidden team is not a blocker for this filter, so the
   filter confirms nothing about a hidden issue (T20).
7. **Hidden teams.** Every filter runs after the team predicate on `i.team_id`.
   An issue of a team the caller lost access to never appears, whatever row of
   the caller (creator, subscription, comment, mention) points at it, and no
   title leaks. Another org's rows never appear (every subquery joins on
   `org_id`). Test: `my_issues_integration_test.go`.

## Web

8. **Tabs are links**: `/:org/my-issues` (the last tab) and
   `/:org/my-issues/{assigned|created|subscribed|activity}`. An unknown tab goes
   to `/my-issues`. A reload keeps the tab. The tab links use `replace` (a tab switch is not a page): Back leaves My issues, it does not walk the tabs. The choice is deliberate, as for the other in-page switches.
9. **The last tab is remembered on this device**, in `localStorage`
   (`launchpad.mytab.v1:<org>:<user>`), like the layout and the sort. It is
   not sent to the server: the T23 server copy holds layout, sort and columns
   per place, and a new field there is a migration for one word. The layout and
   the sort of each tab are remembered per place as before (`mine` for Assigned,
   `mine:created`, `mine:subscribed`, `mine:activity`).
10. **Focus order** (Assigned tab, list layout only; the board keeps its status
    columns): Urgent, Blocked, Current cycle, Active, Triage, Backlog, Done.
    Each issue is in the FIRST group that fits:
    finished work (completed, canceled) is always Done; else priority Urgent;
    else blocked; else in an active cycle; else by state type (started is
    Active, triage is Triage, backlog and unstarted are Backlog). Empty groups
    are hidden. Inside a group the chosen sort applies.
11. **Blocked and Current cycle come from two extra reads** of at most 250 ids
    each (`assignee=me&blocked=true`, `assignee=me&cycle=active`). No new field
    on the issue. Beyond 250 blocked or in-cycle issues the rest fall to their
    state group. If a read fails, the list falls back to state groups.
12. **No drag in the focus groups.** A focus group is not a column, so the
    list reorder handle is off there.
13. **Bulk subscribe and unsubscribe**: Shift+S and Shift+U (and two buttons in
    the selection bar) on the selected issues, or the focused one. Subscribe is
    `PUT subscription {subscribed:true}`. Unsubscribe follows the issue page rule
    (decisions-T13 #40): delete the stored row, or mute when an implicit reason
    holds. One request per issue, in order; the toast says how many changed and
    how many failed. A subscription change emits no event, so the web refetches
    the issue lists itself. Agents get 403 from the routes, as before.
