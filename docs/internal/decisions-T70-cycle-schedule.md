# Decisions T70: cycle schedule options (LAUN-268)

Request: the ticket "Cycle schedule options" (Linear alignment, LAUN-254). It asked to check each
item against T3 and T27 and to drop what exists. The project owner left the open choices to the
builder, under the standing rule. Change any of them with a new record.

Built: a cooldown between cycles, a planning window (how many upcoming cycles), auto-add of
started and completed issues, and the web options dialog. Three columns on `teams` (migration
0167), three fields on the team PATCH and answer. No new route, no new event type.

Migration 0167 (renumbered from 0101, then 0150, when develop moved past it).

## The three options

1. **Columns and defaults** keep today's behaviour: `cycle_cooldown_days` 0 (0 to 28),
   `cycle_upcoming_count` 1 (1 to 6), `cycle_auto_add` false. Same names in `PATCH /teams/{team}`
   and in the `Team` answer (`cycleCooldownDays`, `cycleUpcomingCount`, `cycleAutoAdd`). A change
   is `team.updated` with the names in `changes` (no values). Same scope as the rest of the PATCH:
   admin. A bad number is `400 validation_failed`; null is refused like every other field.
2. **Cooldown.** The cycle after one that ends at E starts `cooldown` whole LOCAL days after E, at
   the cadence's time (`Cadence.NextStart`; zero means E itself, so nothing changes for a team
   that does not use it). **The weekday drifts**: the next start is the previous end plus N local
   days, so with a cooldown of 3 days a Sunday cycle is followed by one that starts on a Wednesday,
   then a Saturday, and so on. Only the first cycle and a restart after a long pause (T3 #34) realign
   to the start weekday. Weekends are not skipped. The gap is a time with no current cycle. Like a length change (T3 #7) it
   shapes NEW cycles only; existing cycles keep their dates. The catch-up and the restart (T3 #34)
   use the same `NextStart`.
3. **T27 contiguity with a cooldown.** T27 #4 keeps the chain contiguous by moving the neighbour
   whose end equals the new start. With a cooldown the end of a cycle and the start of the next one
   differ by the gap, so that neighbour test finds nobody and moves nothing; the overlap check
   (T27 #4) still refuses any overlap, and the job reads only the last end. So a manual write can
   never break the chain more than the cooldown already does: it can make a gap, never an overlap
   or a number gap. "Delete" still lets the next cycle absorb the deleted one's time. Every manual
   write still takes the team cycle lock first (T27 #1); no new write path was added, so no new lock.
4. **Rollover and the gap.** The ended cycle completes at its end, and its open issues roll to the
   next cycle, which starts after the gap (T3 #12 and #13 unchanged). Nothing is assigned "to the
   cooldown": it is time, not a cycle. Mark complete (T27 #5) starts the next cycle now, so it is
   also the "start the next cycle today" action: it skips the rest of the cooldown by design. It
   keeps the next cycle's END, so the next cycle can be longer than the cadence length.
5. **Planning window.** After the catch-up the job counts the cycles that start after now
   (`CountUpcomingCycles`) and makes cycles until the count equals `cycle_upcoming_count`. The
   team PATCH runs the job in its transaction, so the new window exists when it answers. Lowering
   the count deletes nothing (no data is deleted by a setting). The cap of 1000 per run (T3 #11)
   applies.
6. **Disabling cycles** is unchanged: the job leaves a team with cycles off alone (T3 #12), and
   every cycle stays with its history. The ticket's "complete the current cycle and remove the
   upcoming ones" is NOT built: it deletes rows (a rule that needs the owner, and the upcoming ones
   may hold issues). An admin has Mark complete and Delete (T27) for that.
7. **Auto-add.** With cycles on and `cycle_auto_add` on, an issue with no cycle whose state TYPE
   changes INTO started or completed joins the team's current cycle (started, not ended, not
   completed; none during a cooldown). A type change means from-type differs from to-type:
   backlog, unstarted or triage to started, started to completed, and completed to started (a
   reopen) all count; started to started (In Progress to In Review) does not, so an issue taken out
   of its cycle on purpose is not put back by a later move. A plain edit never adds. Where: issue
   create (born in such a state; there is no from-type), the issue PATCH (so the batch endpoint and
   the MCP too) and the git workflow move (`moveByRule`). On the PATCH a body that names `cycleId`
   (even null) is the caller's choice and wins. On create the body cannot tell null from absent
   (`CreateIssueInput.CycleID`), so only a named cycle wins there. An issue that has a cycle keeps
   it; archived issues are never changed by a git move (existing rule). The importer and the restore
   never auto-add (they do not use these write paths). The write uses the normal change path:
   `cycleId` in `changes`, a `cycle` activity row, the issue version moves. No lock: it only reads
   the current cycle; the foreign key holds the cycle row like a manual assignment, the same race the
   manual `cycleId` PATCH has had since T3.
8. **Web.** Settings, Teams: an Options button next to each team's Cycles switch (admins only;
   not on the import step) opens a dialog with cooldown, upcoming cycles, auto-add and rollover.
   Only changed fields are sent. Fixed error sentences; no server text reaches the screen.

## Not built (needs an owner decision or a design)

- **Rollover rules by state** ("backlog, triage, canceled and done do not roll"): T3 #13 rolls every
  open issue (any state type but completed and canceled) on purpose. Changing it alters the
  behaviour of every install, so it needs the owner.
- **Unassigned active issues "back to backlog or stay"**: the ticket does not say when an issue
  counts as unassigned or what moves it. Left for a design.
- **Disable completes the current cycle and removes upcoming ones** (#6).
- **A "start next cycle now" action while no cycle runs** (inside a cooldown): Mark complete needs
  a current cycle. A later ticket can add `POST /cycles/{cycle}/start`.
