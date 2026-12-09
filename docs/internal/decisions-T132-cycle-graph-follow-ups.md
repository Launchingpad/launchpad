# T132 decisions (LAUN-363): cycle graph follow-ups

T83 (LAUN-307) left five points open. Each is a choice, listed here. The ticket
asked questions; every answer below is the recommended option.

Migration 0175 adds three columns to `teams`, all with a default that keeps
today's behaviour: `default_estimate` (integer, null is off, 1 to 1000),
`cycle_late_hours` (0 to 168, 0 is off) and `cycle_weekend_days` (smallint[],
weekday numbers 0 Sunday to 6 Saturday, default `{0,6}`, at most 6 so one
working day stays). The down drops them (the choices are lost). They are in
`Team` and `PATCH /teams/{team}`: admin scope like the other cycle settings, a
bad value is `400 validation_failed`, null is refused for the last two, and a
change is `team.updated` with the field name in `changes`, never the value.
`UpdateTeamCyclePlanning` is the one write query.

1. **Default estimate (point 1).** An unestimated issue counts the team's
   `defaultEstimate` in the snapshot points (`scope_points`, `started_points`,
   `completed_points`): `UpsertCycleSnapshot` uses `COALESCE(i.estimate, default)`.
   The issue's own `estimate` is never written. The snapshot recount is the
   existing daily refresh: today's row picks the setting up on the next job run
   (the team write itself runs the job); past rows are history and are not
   rewritten, so a change shows from today on. Counts are not affected. The
   capacity bar and velocity of T78 read estimates, not this setting, so they
   still count an unestimated issue as 0 (they are not on this branch).
   `null` turns it off.
2. **Late completions (point 2).** Setting `cycleLateHours` (default 0, off).
   The cycle job, after it completes ended cycles, looks at the cycles of the
   team that ended less than `cycleLateHours` ago. An issue moves back into the
   old cycle when ALL of these hold: it is in the successor cycle; the
   activity log has a `system` cycle row for it from the old cycle to the
   successor (it was rolled over, so an issue planned straight into the
   successor never moves); its state is completed; and it completed after the
   old cycle's end and within the grace of that end. The move is `cycle_id`
   only (version + 1), one activity row (source `system`, no actor) and one
   `issue.updated` event with `reason: "late_completion"` and `changes:
   ["cycleId"]`, emitted last. The old cycle's FINAL snapshot row (its newest row) is UPDATED, never
   recounted: it was written before the rollover, so a recount of the cycle's
   current members would lose the issues that rolled over. `scope_count` and
   `scope_points` stay as they were. `AddLateCompletionToSnapshot` adds 1 to
   `completed_count` and the issue's points (its estimate, else the team default,
   else 0) to `completed_points`, and takes the issue out of the bucket it was in
   when the cycle closed: the state type of its newest state change at or before
   `ends_at`, else the source of its first change after it
   (`LateCompletionStateType`). An issue with no state history, or one whose type
   is not started, unstarted or backlog, is unknown: it leaves the first
   non-empty of started, unstarted, backlog, in that order. A count never goes
   below zero. So 10 issues with 5 done and 4 started, where a started one
   completes late, give 6 done, 3 started, scope 10: 6 of 10. The cycle keeps `completed_at`. T27 #5 holds: the job takes the same team
   cycle lock and runs inside the same transaction as the maintenance. An
   issue completed after the grace stays in the successor; the run is
   idempotent (a moved issue is no longer in the successor). The grace counts
   from `ends_at` (a Mark complete sets it to now). A job that was down for the
   whole grace misses the issue. T3 #13 (rollover) is unchanged: only a later
   move back is new. T78 velocity is not on this branch; it reads the final
   snapshot, which this change makes more complete.
3. **Weekend rule (point 3).** The target line reads the team's
   `cycleWeekendDays` instead of a fixed Saturday and Sunday. The web passes
   the array to `burnModel` and `targetLine` (default `[0, 6]`, the T83
   behaviour). Days are weekday numbers in the team's zone, as the chart's
   days already are. An empty array means every day works. All seven days is
   `400` (the server keeps one working day); the web helper still spreads over
   every day if it ever got such a list (T83 #4). Only the graph reads it: the
   cycle job, the cadence and the snapshots do not.
4. **MCP tool (point 4).** `update_team_cycle_settings` (team, `cycleMeasure`,
   `defaultEstimate`, `cycleLateHours`, `cycleWeekendDays`): a PATCH of those
   four fields only, at least one. It needs admin scope, which an agent token
   never holds (T10), so an agent gets the server's `403`; it is for a human's
   token. The server judges every value. The golden file has the new tool
   (reviewed). `list_teams` already returns the fields. The array parameter
   takes `Items: {"type": "integer"}`: `parseArgs` checks it as integers.
5. **Capacity (point 5).** `cycleMeasure` does NOT drive the capacity bar. The
   capacity bar (T78 #5, LAUN-270) is not merged into the branch this change
   stacks on, so there is no code to change here. The choice is recorded for
   LAUN-270: capacity stays data-driven (points when the cycle and its history
   have estimates, else issues). It answers "can the team take this much", from
   what the team did, and a unit chosen for a graph should not change that
   answer. Every number carries its unit word (T83 #8).
   Confirmed by the owner on 2026-12-08 (LAUN-404, `decisions-T147-token-auth-and-capacity-unit.md`).

## Not built

- The recount of PAST snapshot rows when a setting changes.
- A per-cycle weekend, or a holiday calendar.
- A default estimate for capacity and velocity (T78).
