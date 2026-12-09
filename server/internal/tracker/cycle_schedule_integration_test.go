package tracker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-268 (decisions-T70): the cooldown, the planning window and auto-add,
// with the clock injected.

func (e *cycEnv) patchTeam(in tracker.UpdateTeamInput) tracker.Team {
	e.t.Helper()
	tm, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB", in)
	if err != nil {
		e.t.Fatalf("team PATCH: %v", err)
	}
	return tm
}

func optInt(n int) httpx.Opt[int]    { return httpx.Opt[int]{Set: true, V: n} }
func optBool(b bool) httpx.Opt[bool] { return httpx.Opt[bool]{Set: true, V: b} }

func TestCycleSchedule_CooldownLeavesAGapOfWholeDays(t *testing.T) {
	e := newCycEnv(t)
	e.exec(`UPDATE teams SET cycle_cooldown_days = 3 WHERE id = $1`, e.team.ID)
	e.enable(true)
	now := at(e.loc, 2026, 10, 21, 12)
	e.svc.SetClock(func() time.Time { return now })
	e.run(now)
	cs := e.cycles()
	if len(cs) != 2 {
		t.Fatalf("%d cycles, want 2", len(cs))
	}
	if want := at(e.loc, 2026, 10, 18, 0).AddDate(0, 0, 14+3); !cs[1].StartsAt.Equal(want) {
		t.Fatalf("cycle 2 starts %s, want %s (end + 3 days, 00:00 local)", cs[1].StartsAt, want)
	}
	if !cs[1].EndsAt.Equal(at(e.loc, 2026, 10, 18, 0).AddDate(0, 0, 14+3+14)) {
		t.Fatalf("cycle 2 ends %s", cs[1].EndsAt)
	}
	// An open issue in cycle 1 rolls to cycle 2 when cycle 1 ends; during the
	// cooldown there is no current cycle and no new cycle is made yet.
	open := e.issue("open", "Todo", cs[0].ID, 1)
	cool := cs[0].EndsAt.Add(24 * time.Hour)
	if r := e.run(cool); r.Completed != 1 || r.Created != 0 {
		t.Fatalf("cooldown run did %+v, want 1 completed and none created", r)
	}
	if got := e.issueCycle(open.ID); got == nil || *got != cs[1].ID {
		t.Fatalf("open issue is in %v, want cycle 2", got)
	}
	if n := e.count(`SELECT count(*) FROM cycles WHERE team_id = $1 AND starts_at <= $2 AND ends_at > $2`, e.team.ID, cool); n != 0 {
		t.Fatalf("%d cycles are current during the cooldown", n)
	}
	// Once cycle 2 runs, cycle 3 follows after its own cooldown.
	e.run(cs[1].StartsAt.Add(time.Hour))
	cs = e.cycles()
	if len(cs) != 3 || !cs[2].StartsAt.Equal(cs[1].EndsAt.AddDate(0, 0, 3)) {
		t.Fatalf("chain after cooldown: %+v", cs)
	}
	// Cooldown 0 keeps the chain contiguous for the cycles made after it.
	e.patchTeam(tracker.UpdateTeamInput{CycleCooldownDays: optInt(0)})
	e.run(cs[2].StartsAt.Add(time.Hour))
	cs = e.cycles()
	if len(cs) != 4 || !cs[3].StartsAt.Equal(cs[2].EndsAt) {
		t.Fatalf("contiguous again: %+v", cs)
	}
}

func TestCycleSchedule_UpcomingCountKeepsAWindowAndNeverDeletes(t *testing.T) {
	e := newCycEnv(t)
	e.enable(true)
	now := at(e.loc, 2026, 10, 21, 12)
	e.svc.SetClock(func() time.Time { return now })
	e.patchTeam(tracker.UpdateTeamInput{CycleUpcomingCount: optInt(3)})
	cs := e.cycles()
	if len(cs) != 4 { // the current cycle and three upcoming ones
		t.Fatalf("%d cycles, want 4", len(cs))
	}
	e.checkChain(cs)
	if r := e.run(now); r.Created != 0 {
		t.Fatalf("second run created %d", r.Created)
	}
	// A week later nothing new is needed; two weeks on, one more.
	e.run(now.AddDate(0, 0, 14))
	if n := len(e.cycles()); n != 5 {
		t.Fatalf("%d cycles after one boundary, want 5", n)
	}
	e.patchTeam(tracker.UpdateTeamInput{CycleUpcomingCount: optInt(1)})
	if n := len(e.cycles()); n != 5 {
		t.Fatalf("lowering the count deleted cycles: %d left", n)
	}
	for _, bad := range []int{0, 7, -1} {
		if _, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB",
			tracker.UpdateTeamInput{CycleUpcomingCount: optInt(bad)}); err == nil {
			t.Fatalf("cycleUpcomingCount %d accepted", bad)
		}
	}
	for _, bad := range []int{-1, 29} {
		if _, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB",
			tracker.UpdateTeamInput{CycleCooldownDays: optInt(bad)}); err == nil {
			t.Fatalf("cycleCooldownDays %d accepted", bad)
		}
	}
}

func TestCycleSchedule_AutoAddJoinsTheCurrentCycle(t *testing.T) {
	e := newCycEnv(t)
	e.enable(true)
	now := at(e.loc, 2026, 10, 21, 12)
	e.svc.SetClock(func() time.Time { return now })
	e.run(now)
	cur := e.cycles()[0]
	ctx := context.Background()
	mk := func(state string) tracker.Issue {
		is, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "t " + state, State: state})
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	// Off by default: nothing joins.
	a := mk("Todo")
	if _, err := e.svc.UpdateIssue(ctx, e.org, e.chen, a.Identifier, tracker.UpdateIssueInput{State: optString("In Progress")}); err != nil {
		t.Fatal(err)
	}
	if e.issueCycle(a.ID) != nil {
		t.Fatal("auto-add is off but the issue joined a cycle")
	}
	e.patchTeam(tracker.UpdateTeamInput{CycleAutoAdd: optBool(true)})
	// A state change into started joins; so does a create in Done.
	b := mk("Todo")
	if _, err := e.svc.UpdateIssue(ctx, e.org, e.chen, b.Identifier, tracker.UpdateIssueInput{State: optString("In Progress")}); err != nil {
		t.Fatal(err)
	}
	if got := e.issueCycle(b.ID); got == nil || *got != cur.ID {
		t.Fatalf("started issue is in %v, want the current cycle", got)
	}
	if got := e.issueCycle(mk("Done").ID); got == nil || *got != cur.ID {
		t.Fatalf("an issue born Done is in %v, want the current cycle", got)
	}
	// Unstarted states and a body that names cycleId (null) do not join.
	if e.issueCycle(mk("Todo").ID) != nil {
		t.Fatal("a Todo issue joined a cycle")
	}
	c := mk("Todo")
	if _, err := e.svc.UpdateIssue(ctx, e.org, e.chen, c.Identifier, tracker.UpdateIssueInput{
		State: optString("In Progress"), CycleID: httpx.Opt[uuid.UUID]{Set: true, Null: true}}); err != nil {
		t.Fatal(err)
	}
	if e.issueCycle(c.ID) != nil {
		t.Fatal("an explicit null cycleId was overridden")
	}
	// An issue that already has a cycle keeps it.
	next := e.cycles()[1]
	d := e.issue("has cycle", "Todo", next.ID, 1)
	if _, err := e.svc.UpdateIssue(ctx, e.org, e.chen, d.Identifier, tracker.UpdateIssueInput{State: optString("In Progress")}); err != nil {
		t.Fatal(err)
	}
	if got := e.issueCycle(d.ID); got == nil || *got != next.ID {
		t.Fatalf("an issue with a cycle moved to %v", got)
	}
}

func TestCycleSchedule_AutoAddDoesNothingDuringACooldown(t *testing.T) {
	e := newCycEnv(t)
	e.exec(`UPDATE teams SET cycle_cooldown_days = 3, cycle_auto_add = true WHERE id = $1`, e.team.ID)
	e.enable(true)
	now := at(e.loc, 2026, 10, 21, 12)
	e.run(now)
	cs := e.cycles()
	e.svc.SetClock(func() time.Time { return cs[0].EndsAt.Add(24 * time.Hour) }) // inside the gap
	ctx := context.Background()
	is, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "gap", State: "Todo"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.UpdateIssue(ctx, e.org, e.chen, is.Identifier, tracker.UpdateIssueInput{State: optString("In Progress")}); err != nil {
		t.Fatal(err)
	}
	if e.issueCycle(is.ID) != nil {
		t.Fatal("an issue joined a cycle during the cooldown")
	}
}

// T3 #34 with a cooldown: turned back on after a long pause, the chain restarts
// at the current cadence boundary, never before the last end plus the cooldown.
func TestCycleSchedule_RestartWithCooldown(t *testing.T) {
	e := newCycEnv(t)
	e.exec(`UPDATE teams SET cycle_cooldown_days = 3 WHERE id = $1`, e.team.ID)
	e.enable(true)
	t0 := at(e.loc, 2026, 1, 7, 12)
	e.svc.SetClock(func() time.Time { return t0 })
	e.run(t0)
	last := e.cycles()[1]
	e.exec(`UPDATE teams SET cycles_enabled = false WHERE id = $1`, e.team.ID)
	later := at(e.loc, 2026, 10, 21, 12) // months on
	e.svc.SetClock(func() time.Time { return later })
	e.patchTeam(tracker.UpdateTeamInput{CyclesEnabled: optBool(true)})
	cs := e.cycles()
	n := len(cs)
	if n != 4 { // two old ones, then the current and the next
		t.Fatalf("%d cycles after the restart, want 4", n)
	}
	cur := cs[2]
	if cur.StartsAt.Before(last.EndsAt.AddDate(0, 0, 3)) || cur.StartsAt.After(later) || !cur.EndsAt.After(later) {
		t.Fatalf("restart cycle %s - %s is not current at %s", cur.StartsAt, cur.EndsAt, later)
	}
	if !cs[3].StartsAt.Equal(cur.EndsAt.AddDate(0, 0, 3)) {
		t.Fatalf("next starts %s, want %s", cs[3].StartsAt, cur.EndsAt.AddDate(0, 0, 3))
	}
}

// The job after a long outage, with a cooldown and three upcoming cycles: the
// catch-up makes every missed cycle with its gap, then the window.
func TestCycleSchedule_LongOutageWithCooldownAndWindow(t *testing.T) {
	e := newCycEnv(t)
	e.exec(`UPDATE teams SET cycle_cooldown_days = 2, cycle_upcoming_count = 3 WHERE id = $1`, e.team.ID)
	e.enable(true)
	t0 := at(e.loc, 2026, 9, 2, 12)
	e.run(t0)
	if n := len(e.cycles()); n != 4 {
		t.Fatalf("%d cycles at the start, want 4 (current + 3)", n)
	}
	later := t0.AddDate(0, 0, 100)
	e.run(later)
	cs := e.cycles()
	var upcoming int
	for i, c := range cs {
		if i > 0 && !c.StartsAt.Equal(cs[i-1].EndsAt.AddDate(0, 0, 2)) {
			t.Fatalf("cycle %d starts %s, want previous end + 2 days", c.Number, c.StartsAt)
		}
		if c.StartsAt.After(later) {
			upcoming++
		}
		if c.Number != int32(i+1) {
			t.Fatalf("number gap at %d", i)
		}
	}
	if upcoming != 3 {
		t.Fatalf("%d upcoming cycles, want 3", upcoming)
	}
	for _, c := range cs {
		if !c.EndsAt.After(later) {
			if c.CompletedAt == nil {
				t.Fatalf("ended cycle %d not completed", c.Number)
			}
		}
	}
}
