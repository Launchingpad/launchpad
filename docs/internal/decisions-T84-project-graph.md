# Decisions T84: the project graph (LAUN-306)

Status: built. Migration 0176 (renumbered from 0054, then 0074, then 0153, when develop moved past them).

## Why a snapshot table

1. **History is not enough to compute the series.** An issue keeps `created_at`, `started_at`,
   `completed_at` and `canceled_at`, and `issue_activity` records project and estimate changes. But a
   deleted issue (T32, hard delete) leaves nothing, and a reopened issue loses its first completion
   time. The ticket wants "scope drops when issues are deleted, removed or canceled", so a series
   computed from today's rows cannot be correct. A daily snapshot is the recommendation, as for
   `cycle_snapshots` (T3).
2. **No backfill.** A project has no rows before its first snapshot. The graph starts then; the
   prediction needs 7 days of rows. Rebuilding an approximate past from issue timestamps was left
   out on purpose: it would draw a past that never was.

## The table `project_snapshots` (0176)

3. One row per project, per TEAM of the issues, per day (`UNIQUE (project_id, team_id, snapshot_date)`).
   Per team because T20 #37 says a viewer counts only issues of teams they see; the API sums the
   rows of the viewer's teams. A hidden team's numbers never reach a restricted viewer.
4. Composite FKs `(org_id, project_id)` and `(org_id, team_id)`, both `ON DELETE CASCADE`. Columns:
   `scope_count`, `started_count`, `completed_count`, `canceled_count`, `scope_points`,
   `started_points`, `completed_points` (points are bigint, counts integer), CHECKs for >= 0.
5. **Counts** use the cycle rules: archived issues are out; scope is every issue whose state is not
   `canceled` or `triage`. **Points**: an issue's estimate, and 1 when it has none, so a team with
   no estimates counts each issue as 1 (the ticket): `COALESCE(estimate, 1)`. An explicit estimate of 0 stays 0.
   This differs from `cycle_snapshots`, where a null estimate counts as 0.
6. A team whose issues all left the project still gets a zero row while earlier rows exist, so the
   scope line falls instead of freezing.

## Who writes

7. **The job** `SnapshotProjects`, hourly with the cycle job (boot run first), clock injected.
   It writes today's rows (org time zone, `orgs.time_zone`) for every project that is not archived
   and has state `started` or `paused` (`paused` keeps the series whole). An org with an invalid zone
   is an error for its projects only; the run goes on.
8. **The read refreshes today's rows** (as `GET /cycles/{id}/snapshots` does) for a started or paused
   project, so the last point is current. A refresh that changes nothing writes nothing. This is a
   derived write behind a read-scoped GET: no user data changes and no event. A guard in memory skips
   the refresh when this process refreshed the project less than a minute ago, so a burst of reads
   aggregates once a minute.
9. **A completed or canceled project** gets ONE last refresh, on the first read after the change
   (no row updated since `completed_at` or `canceled_at`); after that it is only read. Its prediction
   is `complete`. An archived project is not written and its prediction is `inactive`. No event, no
   `Idempotency-Key` (no mutation route).

## The route

10. `GET /projects/{project}/graph`, read scope, rule `pathRule("project","project","5")`. A hidden or
    other-org project is `404`. It returns `points` (daily, summed over the viewer's teams),
    `weeks` (completed points per Monday-start week, from the daily points; never below 0),
    `breakdown.assignees` and `breakdown.labels` (live counts of the viewer's issues: scope,
    completed, percent), the project `startDate` and `targetDate`, and `prediction`.
11. **Scope drop**: each point carries `scopeDrop` = max(0, previous scope points - scope points),
    the points that left scope since the previous point. Added scope shows as the line going up.
12. **Breakdown** counts non-archived, non-triage, non-canceled issues of teams the viewer sees;
    `percent` = completed / scope, whole number. Label rows are per issue label (an issue with two
    labels is in both); an issue with no assignee or no label is one "none" row (`null` id).
    Counts, not points (simple and the same for every team). The web "filter" link opens the issue
    list with `project` and `assignee` or `label`.

## The prediction

13. Needs at least 7 days between the first and last point. Otherwise `status: "not_enough_data"`.
14. **Velocity** = weighted mean of completed points per week over the last 4 weeks that have
    rows, weights by position, 1 (oldest) to 4 (newest): recent weeks weigh more. A week with fewer
    than 3 days of data (the first one, or the newest on a Monday morning) is left out, so a short
    week scaled to 7 days cannot swing the number. A longer part-week is scaled to 7 days.
15. **Remaining** = scope points - completed points - 0.25 x started points: a started issue counts
    as a quarter done (the reading of the ticket's "started issues at a quarter": Linear counts them
    as 25 percent complete). Judgment call; change it with a new record.
16. Weeks = remaining / velocity. `expected` is that many weeks from today (org date), `optimistic`
    is 0.6 x the weeks and `pessimistic` is 1.4 x (plus and minus 40 percent). `status`: `ready`,
    `not_enough_data`, `no_velocity` (no completed work in the window), `complete` (remaining <= 0, or the project is completed or canceled), `inactive` (archived).
17. Velocity and dates are computed on read, never stored.

## Other rules

18. `internal/move/registry.go`: `project_snapshots` is `ModeCopy`. It is derived, but it is the only
    record of removed and deleted scope, and it costs a few rows per day. (The drift test forces the choice.)
19. Not built (follow-up tickets): "Project graph: one-time backfill from issue_state_changes",
    "Project graph: link for unassigned and unlabeled rows",
    "Project graph: on-track signal against the target date". Also not built: initiative graph,
    project timeline (LAUN-301).
20. Web: a Graph section on the project page: scope, started and completed lines, completed bars per
    week, the target date as a vertical line (the range widens to hold it on either side), the two
    breakdown tables with a filter link, the prediction text with "N days late or early against the
    target". The chart is plain SVG (no new dependency) with a minimum width and a horizontal scroll
    on a narrow screen, and a visually hidden table (date, scope, started, completed) for screen
    readers. States: no issues, "Add issues to start the graph."; fewer than 2 points, "The graph
    needs at least two days."; a failed read shows an error with a retry.
21. **MCP tool (LAUN-364):** `get_project_graph` (read only, so in the `readonly` profile) is one GET of
    `/projects/{project}/graph` and returns the JSON as is. The route's team rules apply: a hidden project is `404`.
    Still not built: the link for unlabeled rows (the flat `label` filter has no `none` value; needs a server change),
    and the one-time backfill.
