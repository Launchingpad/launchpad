# T101 decisions (LAUN-304): Insights

A read-only aggregate over issues: one measure, sliced by one dimension, with an
optional segment (colour), over the issues a caller may see. There is no
migration (the existing indexes on `issues`, `issue_state_changes` and
`workflow_states` serve it), no event, no table and no secret. The wire shape is
in `server/api/openapi.yaml` (`getInsights`, `Insights*`). The ticket left many
choices open; each is taken on the builder's recommendation and listed here.

## Route and scope

1. **`GET /orgs/{org}/insights`**, read scope, no `Idempotency-Key` (it changes
   nothing). Agents may read it (as `GET /issues`). Rule in `teamrules.go`: a
   `list` rule on resource `issue`, Refs: every filter parameter that names a
   team-owned object. Cross-org: the org is the path (`404`); a filter value that
   names another org's row matches nothing, as the issue list.
2. **Team scope is applied BEFORE aggregating.** The aggregate reads the same
   rows as `GET /issues`: one `listWhere` builds the filter (it was cut out of
   `ListIssues` with no change of meaning), and its first predicates are the org
   and `teamScope(i.team_id)`. An aggregate over hidden rows would be an oracle,
   `Insights` also adds `teamScope(i.team_id)` in its own text, so the scope does not depend on `listWhere` alone. So no count, sum, average, percentile, bucket, point or group key is computed
   from a hidden row. Every group key comes from a visible row AND from a visible
   dimension row: a project, milestone, cycle or team label the caller may not see
   is joined with the same predicate as the list (`projectScope`, `teamScope`), so
   that row is the "none" group, never a group named after it. Assignee and creator
   names are shown only on visible issues, as in the list.
3. **No issue text.** The response holds numbers, keys, group labels (state,
   team, user, label, project, milestone, cycle names, as the lists show them)
   and, for points, the issue id and identifier (`LAUN-12`). Never a title,
   description or comment. The filter `query` (title and description search) is
   allowed as a filter only.
4. **Filters are the issue list's.** `ParseListFilter` reads the flat filter
   parameters (`team`, `product`, `state`, `stateType`, `assignee`, `createdBy`,
   `label`, `project`, `cycle`, `parent`, `priority`, `query`, `createdAt`,
   `updatedAt`, `updatedBefore`, `includeArchived`, `archived`, `subscriber`,
   `involved`, `blocked`) with the same semantics. `orderBy`, `sort`, `full`,
   `limit` and `cursor` are `400` here. The typed `filter` object of LAUN-288
   (T81) is read too (LAUN-388): `ParseListFilter` parses `filter` and `listWhere` ANDs it after the team
   scope, so Insights takes it with no change of its own contract (a hidden team, project or label in it matches
   nothing). `filter` is in the `GET /insights` rule Refs.
   Added here: `createdFrom`, `createdTo`, `completedFrom`, `completedTo`
   (`from` inclusive, `to` exclusive; each reads as the list's `createdAt`: an ISO-8601 duration, an RFC 3339
   time or a `YYYY-MM-DD` date at 00:00 UTC, so a stored insight can say `-P30D`). `completedFrom` or `completedTo` leaves out issues that are not completed.
   A multi-value priority is `priority` `in` in the typed filter (LAUN-388).

## Measures

5. `measure` is one of `count` (default), `estimate`, `cycleTime`, `leadTime`,
   `triageTime`, `age`. An issue with no value for the measure is LEFT OUT of
   every group and of the total, so `count` of a group is the number of issues
   the numbers are about:

   | measure | value | left out when | x of a point |
   |---|---|---|---|
   | `count` | 1 | never | created |
   | `estimate` | the estimate (points) | no estimate | created |
   | `cycleTime` | completed minus started (seconds) | not started or not completed | completed |
   | `leadTime` | completed minus created (seconds) | not completed | completed |
   | `triageTime` | first leaving of a Triage-type state minus created (seconds) | never left Triage (still in it, or never in it) | the leaving time |
   | `age` | now minus created (seconds) | the state type is completed or canceled | created |

   Canceled issues have no `completed_at` (a state change to Canceled clears it) and are not counted in
   `cycleTime`, `leadTime` or `age`. A reopened issue has `completed_at` cleared too, so it is out of the two
   completed measures and in `age`. An issue completed straight from Backlog gets `started_at` = `completed_at`: it
   has NO cycle time (left out of `cycleTime`; it still has a lead time), because 0 would pull the percentiles
   down. `rows` in the answer is the number of issues READ (the filter's matches, up to the cap), not those with a
   value, so `estimate` with 4 of 7 issues estimated reports `rows` 7 and `count` 4.
   A negative time (imported rows) is `0`. Seconds are whole (floor). "Now" is
   `Service.now()`, the injected clock (tests set it). Triage time reads the first
   `issue_state_changes` row whose from-state is of type `triage`.
6. **Stats** per group: `count`, `sum`, `avg`, `min`, `max`, `p25`, `p50`,
   `p75`, `p90`, `p95`. The percentiles are **nearest-rank** (`percentile_disc`:
   the smallest observed value with at least p of the values at or below it), so a
   percentile is a value that exists, an integer for every measure, and easy to
   check by hand; no interpolation. They are `null` for `count`.
7. **Zero groups.** A group with no issue is not returned, except that time
   slices (`created`, `completed`) are filled between their first and last bucket
   with `count: 0` stats, so a chart and a burn-up are continuous.

## Slice and segment

8. `slice` (the x axis, default `none`: one group, the total) and `segment`
   (colour, default none) are one of `team`, `state`, `stateType`, `assignee`,
   `creator`, `label`, `project`, `milestone`, `cycle`, `priority`, `created`,
   `completed`. They must differ. `none` is also the answer for "no value": the
   key `none`, a label such as "No assignee".
   - `state` groups by the state NAME (lower-cased) across teams; the cross-team
     choice is `stateType`.
   - `label`: an issue with two visible labels is in both groups (the groups
     sum to more than the total; `total` counts each issue once). An issue with no
     visible label is in `none`.
   - `cycle` groups by cycle (label `KEY Cycle N` or its name), ordered by start.
   - `created` / `completed`: the period of that timestamp; `completed` leaves out
     issues that are not completed (the total too).
9. **Period.** `bucket` is `day`, `week` (Monday start, ISO) or `month`, default
   `week`, for `created` and `completed`. It is computed in the **org time zone**
   (`orgs.time_zone`, the zone the cycles and the project update schedule
   already use), not the viewer's: a shared number must not depend on who looks.
   The key is the first local date of the bucket (`2026-11-02`). A zone per person
   is built (#24).
10. **Order.** `priority` runs urgent to none; `stateType` in workflow order;
    `cycle` and the periods by time; every other slice by `count` descending, then
    label. `cumulative=true` (periods only, and only for `count` and `estimate`: a running total of times means nothing, `400`) turns `count` and `sum` into running
    totals in time order and sets the other stats to `null`: a burn-up is two calls
    (`slice=created` for the scope line and `slice=completed` for the done line,
    both cumulative; or `completed` against `created`). The per-cycle snapshots of T3 are not
    read: they hold one cycle, and this works for any filtered set.
11. **Group `ref`.** Every slice and segment carries `ref`: the value of the `GET /issues` parameter that selects
    it (team key, state name, state type, username, label name, project id or `none`, cycle id, priority number), or
    null where the list has none (periods, milestones, no label, no cycle, no creator). The web opens the list with it;
    a dashboard (LAUN-305) can do the same. There is no `generatedAt` in the answer: a hidden and a made-up filter
    value must answer byte for byte alike (Test B), and the HTTP `Date` header says when.
12. **Points** (`points=true`, only for `cycleTime`, `leadTime`, `triageTime`,
    `age`): one point per issue and cell with `id`, `identifier`, `at` (the x of
    the table above), `value`, and the slice and segment keys; newest `at` first.

## Caps (all answered, none silent)

13. At most **100,000** issues are read (newest created first; `rows` says how
    many, `capped` holds `rows` when more matched). At most **200** slices (the
    top by the order of #10; the latest buckets for a period), **20** segments and
    **1,000** points are returned (`capped` holds `slices`, `segments`, `points`).
    A period slice over more than **5,000** buckets (`bucket=day` over a decade) is
    `400 validation_failed`. The slice-by-segment cells, the slice roll-ups and the segment roll-ups are capped apart (20,000 cells; 5,000 each), and the total is never capped, so a big cell level cannot starve the rest; a cut is `groups` in `capped`.
    Date filters: a range that ends before it starts is `400`.
14. **Concurrency.** At most 2 reads at once for one user and 8 on the server (`insightsLimiter`, the
    pattern of the T56 export limiter, counting slots instead of one per user). The next is `503 overloaded` with
    `Retry-After: 5`, as the timeout. Each read can scan 100,000 issues, so this bounds the database load.
    **Time cap.** One read-only transaction with `statement_timeout` of 10 s. A
    timeout is `503 overloaded` with `Retry-After: 5` (the code of the search
    timeout; no new code). The error text names no row.

## Web, CSV, MCP

15. **Web.** An Insights page (`/:org/insights`, a sidebar entry): the measure,
    slice, segment and bucket pickers and the filters. A bar graph for `count` and
    `estimate`, a scatterplot for the time measures with the p25, p50, p75 and p95
    lines (p90 is in the table), a table of the same numbers under every chart
    (the accessible form; the chart is `aria-hidden` summary text plus the table),
    and a full-screen toggle. A bar (for the `count` measure only: the list would show more issues than an effort or time bar counted) opens the issue list filtered to that group
    plus the page's own filters the list can express (team, project, label, priority, and since LAUN-426 the status type and the created and completed dates through the list's typed filter, #21); no link is offered while the archived filter is set, for the slices the list can
    filter by (team, status, assignee, label, project, priority, and by #21 status type, creator, cycle and a UTC period; not milestone); a point opens its issue. The page state is the URL (`measure`, `slice`, `segment`, `bucket`,
    `cumulative` and the filters, with the API's names). Series colours are eight tokens `--chart-1` to `--chart-8`
    in every theme and variant (`tokens.css`, `themes.css`), 3:1 on every background token (`contrast.test.ts`,
    `themeContrast.test.ts`); a ninth segment reuses the first colour, and the table tells the groups apart. The
    server's label colour is not used (it carries no contrast promise). A time measure shows the scatterplot
    (p25, p50, p75, p95 from the total) and, with a slice, a bar graph of the medians.
16. **CSV.** Built in the browser from the table the page shows (the slice and segment dimension names, the group
    labels and the numbers; no issue text). The date filters are labelled UTC, and the "to" fields "before". Any caller who can read the numbers can export
    them, so there is no admin gate: a member sees nothing in the CSV that the
    table does not show.
17. **MCP** (LAUN-388): `get_insights`, a `ReadOnly` tool (so in the `readonly` profile), one GET of this route. It takes
    the measure, slice, segment, bucket, cumulative, points, the four date filters and the list filters (team, user
    and project names are resolved as `list_issues` does) and the typed `filter`. It returns the route's JSON
    unchanged: numbers, group labels and `ref`, never an issue text. `cycle`, `parentId` and `archived` were added by LAUN-426 (#19).

## For LAUN-305 (dashboards)

18. A saved insight is the query string of this route (measure, slice, segment,
    bucket, cumulative, the filters) and nothing else: store it, never the
    result. A dashboard re-runs it AS THE VIEWER (#2), so a viewer sees numbers
    only for what they may see. Relative dates (`createdAt=-P30D` style durations
    of the list filter) keep a stored insight current.

## Follow-ups

- A per-person time zone for periods: built in LAUN-426, #24.
- A "time in state" measure and a cumulative flow slice.
- A server-side CSV (`format=csv`): built in LAUN-426, #23.

### LAUN-426 (follow-ups after LAUN-388 slice 1)

19. The MCP `get_insights` tool takes `cycle` (a number, `active` or a cycle id, mapped the way
    `list_issues` does), `parentId` and `archived` (archived issues ONLY, the archive view of T80;
    `includeArchived` still adds them). They are the list filters of `GET /insights`, so team access
    (#2) applies as before. The route answers `503 overloaded` with `Retry-After: 5` when the
    limits of #14 are full; an HTTP test pins it.
20. The web burn-up chart (LAUN-426): a "Burn-up chart" switch (`burnup=true` in the page URL, count and effort
    only; a time measure ignores it) replaces the slice and segment controls with two cumulative calls, scope
    (`slice=created`) and done (`slice=completed`), with the same period and the filters that do not distort a line.
    The completed dates and the status type are NOT sent (and their controls are hidden): they would cut the scope
    line to the done issues. Canceled issues stay in the scope line and never reach the done line, so "left" counts them. The created dates are sent to both, so the scope line starts at the first created period
    and the done line counts only issues created in that range. The web joins the answers on the period key: a period
    missing from one answer keeps that line's last value (0 before its first period); when an answer was cut to its
    latest 200 periods (`capped` has `slices`), the periods before its first one are dropped, so no line is joined to
    a false 0. The chart is drawn only when both answers are current (no old line beside a new one). It is web only:
    no route, no migration, no event. The page keeps `burnup` out of `toApiQuery` (a dashboard widget never stores
    it) and hides "Add to dashboard" and disables "Export CSV" in this view. Two lines (scope dashed, done solid,
    markers, tokens `--chart-1` and `--chart-2`) and a table with every number and what is left.
21. Click-through (LAUN-426): a bar opens the issue list through the list's typed filter (`f=`, T81) where the list has
    no flat parameter: status type (`stateType in`), creator (`createdBy in` the username `ref`) and cycle (`cycle in`
    the cycle id `ref`). The page's own status type and created and completed dates are carried the same way
    (`after` is `>=` and `before` is `<` on UTC days, as on this page), so a bar no longer loses its link when they
    are set. A period bar becomes a date range (`createdAt` or `completedAt`, `after` the key, `before` the next
    period) ONLY when the periods are in `UTC` (the list's dates are UTC days) and the bar is not a running total; a
    group with no `ref` (no creator, no cycle) and `includeArchived` have no link. A segment by `completed` adds `completedAt set` (the server keeps only completed issues then). A dashboard widget whose stored query holds a filter the page state does not read (assignee, createdBy, state, cycle, parent, query, archived and so on) has no link at all (`queryFullyRead`): the link would show more issues than the bar counted. Web only, no route; the
    dashboard widget keeps its period bars unlinked.
22. Scatter keyboard model (LAUN-426): the scatterplot is ONE tab stop (a focusable group, not up to 1,000 link
    stops); the dots stay links for the mouse and have `tabindex=-1`. Left and right walk the dots in time order,
    up and down in order of value (up is the longer), Home and End go to the first and last in time, Enter or Space
    opens the active issue, and a polite live line names the active dot, its value, its date and its place in time
    order. The first focus picks the first dot in time. Ties are broken by id, so the order never changes between
    renders (`scatterNext`). The active dot is drawn with a ring. Web only.
23. Server-side CSV (LAUN-426): `GET /insights?format=csv` (`json` is the default; another value is `400`) answers the
    table of #16 as `text/csv` with `Content-Disposition: attachment`, `private, no-store` and `nosniff`: a `Total`
    row, a row per group and a row per group and segment, the same columns and rows as the browser CSV
    (times in seconds, `avg` to two decimals, CRLF; the formula guard is the wider `csvSafe`, so a name that starts
    with `|` or with spaces before `=` gets the apostrophe here and not in the browser file). It renders the result the route already computed, after the
    parse, the limiter, the team scope (T20) and the caps, so a hidden row adds nothing and a bad query is the same
    `400` as for JSON. It holds group names and numbers only (no point, no issue text); a group name that starts
    with `=`, `+`, `-`, `@` or `|` gets a leading apostrophe (`csvSafe`, as the export routes). `points` is ignored
    (removed before the parse: not computed, not validated) and `format` is not a filter (taken out before the parse). No migration, no event, no MCP tool (`get_insights`
    keeps returning JSON); the web button still builds its CSV in the browser (it works from the loaded result).
24. Per-person time zone (LAUN-426): `timeZone=<IANA name>` on `GET /insights` puts the periods of a `created` or
    `completed` slice or segment in that zone instead of the org's (an unknown name, `local` and an offset are
    `400`; the answer's `timeZone` names the zone used, `date_trunc ... AT TIME ZONE`). It changes the period keys
    ONLY: the team scope, every filter, the totals and the date filters (`createdFrom` and the others stay UTC days,
    #8) are the same, and nothing is stored. The web sends it from the zone the person CHOSE in Preferences
    (T115, `timeZone`); `auto` sends nothing, so the numbers do not move for a person who never chose a zone. The
    Insights page and its burn-up send it; a dashboard widget made in the web sends none (org zone, a dashboard is shared); a widget
    saved through the API may carry an explicit `timeZone` in its stored query, which every viewer then gets (the
    dashboard FILTERS refuse it). The name is checked against Postgres's own `pg_timezone_names` (Go and Postgres keep
    separate zone databases), so a name Postgres does not know is the same `400`, never a `500`. The web drops a
    stored value that `Intl` rejects. MCP `get_insights` has no `timeZone` parameter (org zone). A period bar still links to the list only when the zone is `UTC` (#21), so a
    person who chose UTC now gets period links in an org whose zone is another. No migration, no event, no MCP
    parameter.
25. Decided (owner, 2026-12-08), not built: (a) the list date filters `after` and `before` stay on UTC dates. There is no
    org-zone or person-zone filter, so a period bar links to the list only when the zone is `UTC` (#21). (b) A saved
    view keeps the T58 config (filters, and for a personal view layout, sort and grouping): it holds no insights
    query and no insights panel. Dashboards (T120) are the place
    for saved insights. Reopen only with a new decision record that amends T58 or the filter date rule.
