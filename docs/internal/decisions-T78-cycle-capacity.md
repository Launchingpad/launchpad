# T78 decisions (LAUN-270): cycle capacity

A cycle page shows whether the planned load fits the team's recent velocity.
The wire shape is in `server/api/openapi.yaml` (`CycleCapacity`). This note
lists the judgment calls the ticket left open.

1. **Computed on read, no migration, no table, no event.** `GET
   /cycles/{cycle}/capacity` runs ONE query (`GetCycleCapacity`, tag
   `-- scope: team`). It reads `cycles`, `issues` and the final rows of
   `cycle_snapshots`; it writes nothing.
2. **A separate route, not a field on the cycle.** The ticket said "API field
   on the cycle". A field would add a history query to every row of `GET
   /cycles` and change the `Cycle` model that open work (cycle schedule, T70)
   edits. A sub-route next to `/snapshots` keeps that change local. It has the
   same rule as the cycle read: `read` scope, `pathRule("cycle", ...)` in
   `teamrules.go`.
3. **Velocity** = the plain mean of the completed load of the last 3 completed
   cycles (`CapacityHistory`) of the SAME team that held work: completed
   (`completed_at` set), not archived, number below the asked cycle, newest
   numbers first. A cycle's load is its LAST snapshot (`completed_points`,
   `completed_count`), because the rollover leaves only completed issues in a
   finished cycle, and the final snapshot is taken before it. The cycle job
   (and Mark complete, T27) also writes an all-zero final snapshot for a cycle
   with no issues (the aggregate in `UpsertCycleSnapshot` has no `GROUP BY`, so
   it returns a row for zero issues). Such an empty or holiday cycle is NOT a
   velocity sample: a final snapshot with `scope_count = 0` is skipped, and
   the `LIMIT 3` comes AFTER that filter, so the sample reaches back to three
   cycles that held work. A completed cycle with no snapshot at all is skipped
   too. `historyCycles` is the number used (0 to 3); the mean is over them.
4. **Planned** = the issues in the cycle that are not archived and whose state
   is not `canceled` or `triage` (the snapshot's `scope` rule), summed by
   estimate (none counts 0) or counted.
5. **Unit.** `points` when planned points are above 0 and the history has
   points (or there is no history); else `issues`, counting both sides in
   issues. So a team with no estimates, and a team that starts to estimate,
   never compares points with an empty history.
6. **Verdict.** `fits` when planned is at most the velocity (equal fits; the
   test is exact integer math, `planned * n <= sum`, not the rounded average),
   `over` above it, `unknown` with no history or for a completed cycle (the
   numbers are still returned). `velocity` and `remaining` are rounded to one
   decimal for display.
7. **Status** (`upcoming`, `active`, `completed`) comes from the service clock
   (`Service.now`, injected in tests); a cycle past its end that the job has not
   completed yet is `completed`. The pure part, `computeCapacity`, takes the
   clock as an argument.
8. **Access.** A cycle belongs to a team: a caller who sees the team sees all
   its numbers (no per-issue hiding; team access is by team, T20). A hidden team
   or another org's cycle is `404 not_found`. The route has no MCP tool (the
   ticket asks for none) and no `Idempotency-Key` (a GET).
9. **Web.** The cycle page shows a `CapacityBar` for a cycle that is not
   completed: one sentence with the numbers (the verdict is in words, never in
   colour only) and a `meter` role bar. A failed or slow capacity call shows
   nothing (no error box, no spinner): the bar is extra, and the page works
   without it. The query key is `cycle-capacity`, NOT under `cycle-progress`
   (that call writes today's snapshot row, so an issue event must not refetch
   it); `invalidateForEvent` refetches the capacity on every issue and cycle
   event and on a cycle write, and it is in the team-access `MIXED` set (a lost
   team makes the cycle a 404). It also goes stale after 30 seconds.

## Caveats

- Holiday or outlier cycles with work still move the mean: it is a plain mean
  of up to 3 cycles, not a median.
- Partial estimation is silent: in `points` only estimated issues count, so a
  cycle of unestimated done work adds 0 points to the history while it counts
  as a sample.
- A team that has just begun to estimate may see `issues` until one completed
  cycle has points.

## Not built

No MCP tool. No `capacity` field on the cycle (clients call the sub-route). No
per-person capacity. No weighting of points. No forecast beyond the one verdict.
