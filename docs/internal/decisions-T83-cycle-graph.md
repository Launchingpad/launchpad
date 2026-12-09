# T83 decisions (LAUN-307): cycle graph, target line, on-track signal, success score

The burn-up chart (T3 #20 to #25) draws scope and done from the daily
`cycle_snapshots`. This note adds a target line, an on-track verdict, a started
line, a success score for finished cycles, and a team setting for the unit. The
ticket left these points open. Each is a choice, listed here.

1. **Computed on the web, from the snapshot rows that exist.** The snapshot
   already holds counts AND points (`scopePoints`, `startedPoints`,
   `completedPoints`). No new route, no new query, no event. The only server
   change is the team setting (#2).
2. **One stored value: `teams.cycle_measure`** (`issues` or `points`, default
   `issues`, migration 0174). `issues` is today's behaviour, so no team
   changes until an admin chooses. It is in `Team`, in `PATCH /teams/{team}`
   (admin scope like the other cycle settings; a value outside the pair is
   `400 validation_failed`, null is refused like the other cycle fields), and a
   change is `team.updated` with `"cycleMeasure"` in `changes`, never the
   value. The down drops the column (it loses the choice; the default returns).
3. **Points fall back to issues.** In `points` mode a cycle whose scope is 0
   points (no estimates) is drawn and scored in issues, and the chart says so
   ("in issues"). A team that has not started to estimate never sees an empty
   chart (the same rule as T78 #5).
4. **Target line.** Drawn for EVERY cycle with scope above 0 (current, past,
   and a past cycle that ended early), from the cycle's first local day to its
   last (the days of the chart). Saturday and Sunday in the team's zone are
   flat days. Each working day closes an equal share of what is left:
   `target[i] = target[i-1] + (scope[i] - target[i-1]) / workdaysLeft(i)`,
   where `scope[i]` is the scope of that day's snapshot row (the last known row
   carries to days with none). So the line KEEPS ITS PAST SLOPE when the scope
   changes and steepens (or flattens) only from the day of the change; with a
   constant scope it is the even spread. A cycle with no working day spreads
   over every day. The weekend is Saturday and Sunday by default; a per-team weekend
   rule was added later (see T132 #3, `decisions-T132-cycle-graph-follow-ups.md`).
5. **On-track verdict.** For the CURRENT cycle only (never a past, ended or
   completed one, even when completed early): `done` of the newest row (today's
   row, the server refreshes it) at or above the target at the START of today
   (the end of yesterday; 0 on the first day) is `on track`, below is
   `behind`. The start-of-day target means a team is not called behind in the
   morning for work that is due by tonight. A cycle with scope 0 has no verdict.
   The verdict is words in the chart header and on the cycles list, never
   colour alone, with a tooltip that gives the numbers compared. The list builds
   the SAME model as the chart (`burnModel`) from the same rows, so the page and
   the list agree on the days, the unit and the verdict.
6. **Started line.** A third line at `done + started`, drawn above done. It is
   one extra series, not an area. Table and tooltip carry it.
7. **Cycle success** = `(done + 0.25 * started) / scope`, as a rounded whole
   percent, from the LAST snapshot row of a completed cycle (10 issues, 5 done,
   4 started, 1 untouched: 60). Scope 0 shows no score. Shown in the chart header
   of the cycle page and on the cycles list for past cycles, in the team's
   measure, with the formula as a tooltip.
8. **The unit is always visible.** The chart header says `in issues` or
   `in points` (or `in issues (no estimates in this cycle)` after a fallback),
   and the cycle page header and the list write the unit word after the
   numbers. **Capacity (T78 #5) stays data-driven and ignores `cycleMeasure`**:
   it picks points or issues from the estimates of the cycle and its history.
   Because every number carries its unit word, a page never shows two unmarked
   units. Whether the setting should also drive capacity is a follow-up for the
   project owner; T78 is not changed here.
9. **Table fallback.** The screen reader table gains Started and Target
   columns and its caption names the unit. The chart summary line says the
   verdict. All colours are existing theme tokens (`--muted`, `--accent`,
   `--text`), so every theme is covered by the existing contrast tests.
10. **Clock.** `now` is passed in (the page's `useNow`); tests fix it.

## Not built

The first three points and the MCP tool were built later: see
`decisions-T132-cycle-graph-follow-ups.md`.

- "Unestimated issues use a team default estimate" (built later: see T132 #1): no default estimate. An
  unestimated issue counts 0 points (T78 #3 and the snapshot rule). Adding one
  needs a snapshot recount and a second setting.
- "Issues completed shortly after a cycle closes count in the old cycle": the
  final snapshot and the rollover (T3 #13) are server rules that other work
  (T27, T78) reads; changing them here would move velocity. Not changed.
- A per-team weekend rule.
- The weekend is not read from the team: a target line that follows a team's
  own weekend days is a follow-up. No MCP tool (the team tools do not carry cycle
  settings).
