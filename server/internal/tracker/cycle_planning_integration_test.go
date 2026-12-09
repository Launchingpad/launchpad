package tracker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-363, decisions-T132: the three team settings, their validation and
// the change event (names only).
func TestTeamCyclePlanningSettings(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	patch := func(in tracker.UpdateTeamInput) (tracker.Team, error) {
		return e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", in)
	}
	tm, err := patch(tracker.UpdateTeamInput{})
	if err != nil || tm.DefaultEstimate != nil || tm.CycleLateHours != 0 || len(tm.CycleWeekendDays) != 2 || tm.CycleWeekendDays[0] != 0 || tm.CycleWeekendDays[1] != 6 {
		t.Fatalf("defaults %+v, err %v", tm, err)
	}
	tm, err = patch(tracker.UpdateTeamInput{DefaultEstimate: optInt(3), CycleLateHours: optInt(12),
		CycleWeekendDays: httpx.Opt[[]int]{Set: true, V: []int{5, 6, 5}}})
	if err != nil || tm.DefaultEstimate == nil || *tm.DefaultEstimate != 3 || tm.CycleLateHours != 12 ||
		len(tm.CycleWeekendDays) != 2 || tm.CycleWeekendDays[0] != 5 || tm.CycleWeekendDays[1] != 6 {
		t.Fatalf("after set %+v, err %v", tm, err)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload->'changes' @> '["defaultEstimate","cycleLateHours","cycleWeekendDays"]'::jsonb`); n != 1 {
		t.Fatalf("%d change events, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload::text LIKE '%12%' AND payload->'changes' ? 'cycleLateHours' AND payload->>'key' <> 'ORB'`); n != 0 {
		t.Fatal("a value leaked into the event")
	}
	// A no-op writes no event.
	if _, err = patch(tracker.UpdateTeamInput{DefaultEstimate: optInt(3), CycleWeekendDays: httpx.Opt[[]int]{Set: true, V: []int{6, 5}}}); err != nil {
		t.Fatal(err)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload->'changes' ? 'defaultEstimate'`); n != 1 {
		t.Fatalf("%d events after a no-op", n)
	}
	// null turns the default estimate off.
	tm, err = patch(tracker.UpdateTeamInput{DefaultEstimate: httpx.Opt[int]{Set: true, Null: true}})
	if err != nil || tm.DefaultEstimate != nil {
		t.Fatalf("null: %+v, %v", tm.DefaultEstimate, err)
	}
	for name, in := range map[string]tracker.UpdateTeamInput{
		"estimate 0":    {DefaultEstimate: optInt(0)},
		"estimate 1001": {DefaultEstimate: optInt(1001)},
		"late -1":       {CycleLateHours: optInt(-1)},
		"late 169":      {CycleLateHours: optInt(169)},
		"late null":     {CycleLateHours: httpx.Opt[int]{Set: true, Null: true}},
		"weekend 7":     {CycleWeekendDays: httpx.Opt[[]int]{Set: true, V: []int{7}}},
		"weekend all":   {CycleWeekendDays: httpx.Opt[[]int]{Set: true, V: []int{0, 1, 2, 3, 4, 5, 6}}},
		"weekend null":  {CycleWeekendDays: httpx.Opt[[]int]{Set: true, Null: true}},
		"weekend -1":    {CycleWeekendDays: httpx.Opt[[]int]{Set: true, V: []int{-1}}},
	} {
		if _, err := patch(in); err == nil {
			t.Fatalf("%s accepted", name)
		} else {
			wantInvalid(t, err)
		}
	}
	// No weekend at all is allowed (every day works).
	tm, err = patch(tracker.UpdateTeamInput{CycleWeekendDays: httpx.Opt[[]int]{Set: true, V: []int{}}})
	if err != nil || len(tm.CycleWeekendDays) != 0 || tm.CycleWeekendDays == nil {
		t.Fatalf("empty weekend: %+v, %v", tm.CycleWeekendDays, err)
	}
}

type snapPoints struct{ scope, started, done int64 }

func (e *cycEnv) lastSnap(cycleID any) snapPoints {
	e.t.Helper()
	var s snapPoints
	if err := e.pool.QueryRow(context.Background(), `SELECT scope_points, started_points, completed_points
		FROM cycle_snapshots WHERE cycle_id = $1 ORDER BY snapshot_date DESC LIMIT 1`, cycleID).Scan(&s.scope, &s.started, &s.done); err != nil {
		e.t.Fatal(err)
	}
	return s
}

// Decision #1: an unestimated issue counts the team's default estimate in the
// snapshot points; an estimated issue keeps its own; null is 0 again.
func TestCycleSnapshot_DefaultEstimate(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	e.enable(true)
	now := at(e.loc, 2026, 11, 4, 9)
	var clock time.Time // the team write runs the job's maintenance at the service clock
	e.svc.SetClock(func() time.Time { return clock })
	clock = now
	e.run(now)
	c1 := e.cycles()[0]
	e.issue("estimated", "Todo", c1.ID, 5)
	if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "plain", State: "In Progress", CycleID: &c1.ID}); err != nil {
		t.Fatal(err)
	}
	e.run(now.Add(time.Hour))
	if s := e.lastSnap(c1.ID); s.scope != 5 || s.started != 0 {
		t.Fatalf("no default: %+v", s)
	}
	clock = now.Add(90 * time.Minute)
	if _, err := e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", tracker.UpdateTeamInput{DefaultEstimate: optInt(2)}); err != nil {
		t.Fatal(err)
	}
	clock = now.Add(2 * time.Hour)
	e.run(clock)
	if s := e.lastSnap(c1.ID); s.scope != 7 || s.started != 2 {
		t.Fatalf("default 2: %+v, want scope 7 started 2", s)
	}
	clock = now.Add(150 * time.Minute)
	if _, err := e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", tracker.UpdateTeamInput{DefaultEstimate: httpx.Opt[int]{Set: true, Null: true}}); err != nil {
		t.Fatal(err)
	}
	clock = now.Add(3 * time.Hour)
	e.run(clock)
	if s := e.lastSnap(c1.ID); s.scope != 5 {
		t.Fatalf("default off: %+v", s)
	}
}

// Decision #2: a rolled-over issue that completes within the grace after the
// close goes back to the old cycle and the final snapshot counts it; one
// completed after the grace, one planned straight into the successor, and any
// issue when the setting is 0, stay where they are.
func TestCycleJob_LateCompletionsCountInTheOldCycle(t *testing.T) {
	for _, grace := range []int{0, 12} {
		e := newCycEnv(t)
		ctx := context.Background()
		e.enable(true)
		t0 := at(e.loc, 2026, 11, 4, 9)
		e.svc.SetClock(func() time.Time { return t0 })
		e.run(t0)
		c1, c2 := e.cycles()[0], e.cycles()[1]
		late := e.issue("late", "In Progress", c1.ID, 3)
		slow := e.issue("slow", "In Progress", c1.ID, 2)
		open := e.issue("open", "In Progress", c1.ID, 1)
		direct := e.issue("direct", "Todo", c2.ID, 4)
		if grace > 0 {
			if _, err := e.svc.UpdateTeam(ctx, e.org, e.chen, "ORB", tracker.UpdateTeamInput{CycleLateHours: optInt(grace)}); err != nil {
				t.Fatal(err)
			}
		}
		e.run(c1.EndsAt.Add(time.Minute))
		done := func(id uuid.UUID, at time.Time) {
			e.exec(`UPDATE issues SET state_id = (SELECT id FROM workflow_states WHERE team_id = $3 AND name = 'Done'), completed_at = $2 WHERE id = $1`, id, at, e.team.ID)
		}
		// The history says it was started when the cycle closed.
		e.exec(`INSERT INTO issue_state_changes (org_id, issue_id, to_state_id, created_at)
			SELECT $1, $2, id, $3 FROM workflow_states WHERE team_id = $4 AND name = 'In Progress'`, e.org.ID, late.ID, t0, e.team.ID)
		done(late.ID, c1.EndsAt.Add(3*time.Hour))
		done(direct.ID, c1.EndsAt.Add(3*time.Hour))
		done(slow.ID, c1.EndsAt.Add(30*time.Hour))
		e.run(c1.EndsAt.Add(4 * time.Hour))
		inCycle := func(id, want uuid.UUID) bool { g := e.issueCycle(id); return g != nil && *g == want }
		wantLate := grace > 0
		if inCycle(late.ID, c1.ID) != wantLate || inCycle(late.ID, c2.ID) == wantLate {
			t.Fatalf("grace %d: late issue in cycle 1 = %v, want %v", grace, inCycle(late.ID, c1.ID), wantLate)
		}
		if !inCycle(direct.ID, c2.ID) || !inCycle(open.ID, c2.ID) {
			t.Fatalf("grace %d: a planned or open issue moved", grace)
		}
		// Past the grace: nothing moves, and the run is idempotent.
		e.run(c1.EndsAt.Add(5 * time.Hour)) // a repeat run changes nothing
		e.run(c1.EndsAt.Add(40 * time.Hour))
		e.run(c1.EndsAt.Add(41 * time.Hour))
		if !inCycle(slow.ID, c2.ID) {
			t.Fatalf("grace %d: an issue completed after the grace moved back", grace)
		}
		// The final row is updated, not recounted: the scope stays 3 issues and
		// 6 points; the late issue moves from started to completed (3 of 6).
		var sc, st, dn, sp, stp, dp int64
		if err := e.pool.QueryRow(ctx, `SELECT scope_count, started_count, completed_count, scope_points, started_points, completed_points
			FROM cycle_snapshots WHERE cycle_id = $1 ORDER BY snapshot_date DESC LIMIT 1`, c1.ID).Scan(&sc, &st, &dn, &sp, &stp, &dp); err != nil {
			t.Fatal(err)
		}
		want := [6]int64{3, 3, 0, 6, 6, 0}
		if wantLate {
			want = [6]int64{3, 2, 1, 6, 3, 3}
		}
		if got := [6]int64{sc, st, dn, sp, stp, dp}; got != want {
			t.Fatalf("grace %d: final row (scope, started, done, scope pts, started pts, done pts) = %v, want %v", grace, got, want)
		}
		moved := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND payload->>'reason' = 'late_completion'`)
		acts := e.count(`SELECT count(*) FROM issue_activity WHERE kind = 'cycle' AND source = 'system' AND ("to"->>'id')::uuid = $1`, c1.ID)
		if (moved == 1) != wantLate || (acts == 1) != wantLate {
			t.Fatalf("grace %d: %d events, %d activity rows", grace, moved, acts)
		}
		// The cycle stays complete and keeps its completion time.
		if cs := e.cycles(); cs[0].CompletedAt == nil {
			t.Fatalf("grace %d: cycle 1 lost its completion", grace)
		}
	}
}
