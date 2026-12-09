package tracker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Cycle capacity against a real database, the clock injected.

// seedCycle makes a cycle by number with a window and an optional final
// snapshot (completed points and count; a count of -1 writes none).
func (e *cycEnv) seedCycle(n int, start time.Time, completed bool, snapPoints, snapCount int) uuid.UUID {
	return e.seedCycleIn(e.team.ID, n, start, completed, snapPoints, snapCount)
}

func (e *cycEnv) seedCycleIn(team uuid.UUID, n int, start time.Time, completed bool, snapPoints, snapCount int) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	var done *time.Time
	if completed {
		d := start.AddDate(0, 0, 14)
		done = &d
	}
	if err := e.pool.QueryRow(context.Background(),
		`INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at, completed_at) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		e.org.ID, team, n, start, start.AddDate(0, 0, 14), done).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	if snapCount >= 0 {
		// An older row must lose to the newer one. scope_count is what the job writes: the cycle's issues.
		e.exec(`INSERT INTO cycle_snapshots (org_id, cycle_id, snapshot_date, scope_count, completed_points, completed_count) VALUES ($1, $2, $3, 1, 1, 1), ($1, $2, $4, $7, $5, $6)`,
			e.org.ID, id, start.AddDate(0, 0, 1), start.AddDate(0, 0, 13), snapPoints, snapCount, max(snapCount, 1))
	}
	return id
}

// The REAL path: the cycle job completes the cycles and writes the final
// snapshots (an empty cycle gets an all-zero one), then Mark complete (T27)
// completes the running cycle. The empty cycle is no velocity sample; the
// sample reaches back past it to three cycles that held work.
func TestCycleCapacity_ThroughTheJobAndMarkComplete(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	e.enable(true)
	cur := func(now time.Time) []dbq.Cycle { e.run(now); return e.cycles() }
	t0 := at(e.loc, 2026, 6, 10, 12)
	cs := cur(t0)
	e.issue("one-a", "Done", cs[0].ID, 10)
	e.issue("one-b", "Done", cs[0].ID, 20)
	t1 := t0.AddDate(0, 0, 14)
	cs = cur(t1) // completes 1
	// Cycle 2 stays empty.
	t2 := t0.AddDate(0, 0, 28)
	cs = cur(t2) // completes 2, empty
	e.issue("three", "Done", cs[2].ID, 30)
	t3 := t0.AddDate(0, 0, 42)
	cs = cur(t3) // completes 3
	e.issue("four", "Done", cs[3].ID, 5)
	t4 := t0.AddDate(0, 0, 56)
	cs = cur(t4) // completes 4; 5 is current, 6 upcoming
	if len(cs) != 6 || cs[3].CompletedAt == nil || cs[4].CompletedAt != nil {
		t.Fatalf("chain %+v", cs)
	}
	// The job really wrote a zero final snapshot for the empty cycle 2.
	if n := e.count(`SELECT count(*) FROM cycle_snapshots WHERE cycle_id = $1 AND scope_count = 0 AND completed_count = 0`, cs[1].ID); n == 0 {
		t.Fatal("the job wrote no zero snapshot for the empty cycle; the test no longer tests the bug")
	}
	e.issue("plan", "Todo", cs[5].ID, 22)
	e.svc.SetClock(func() time.Time { return t4 })
	got, err := e.svc.CycleCapacity(ctx, e.org, cs[5].ID)
	if err != nil {
		t.Fatal(err)
	}
	// Cycles 4 (5), 3 (30), 1 (30): the empty cycle 2 is skipped and the sample reaches back to cycle 1.
	if got.HistoryCycles != 3 || got.Unit != "points" || got.Velocity == nil || *got.Velocity != 21.7 || got.Verdict != tracker.CapacityOver {
		t.Fatalf("after the job: %+v", got)
	}
	// Mark complete (the T27 route) of the running cycle 5, which holds a done issue: it is counted.
	e.issue("five", "Done", cs[4].ID, 11)
	if _, err := e.svc.CompleteCycle(ctx, e.org, e.chen, cs[4].ID); err != nil {
		t.Fatal(err)
	}
	got, _ = e.svc.CycleCapacity(ctx, e.org, cs[5].ID)
	// Cycles 5 (11), 4 (5), 3 (30).
	if got.HistoryCycles != 3 || got.Velocity == nil || *got.Velocity != 15.3 {
		t.Fatalf("after Mark complete: %+v", got)
	}
}

// Seeded final snapshots: the last-three rule, the archived and other-team
// cycles, and a cycle with no estimates among cycles with points.
func TestCycleCapacity_HistoryRules(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	base := time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)
	now := time.Date(2026, 9, 1, 12, 0, 0, 0, time.UTC)
	e.svc.SetClock(func() time.Time { return now })
	win := func(i int) time.Time { return base.AddDate(0, 0, 14*i) }

	e.seedCycle(1, win(0), true, 1000, 1000) // outside the last three
	e.seedCycle(2, win(1), true, 30, 3)
	e.seedCycle(3, win(2), true, 0, 4) // done work with no estimates: counts 0 points
	e.seedCycle(4, win(3), true, 30, 3)
	arch := e.seedCycle(5, win(4), true, 999, 999) // archived, BELOW the target
	e.exec(`UPDATE cycles SET archived_at = now() WHERE id = $1`, arch)
	e.seedCycle(6, win(5), true, 0, -1) // completed, never held an issue: no snapshot
	other, err := e.svc.CreateTeam(ctx, e.org, e.chen, tracker.TeamInput{Key: "OTH", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	e.seedCycleIn(other.ID, 1, win(6), true, 777, 777) // another team, an earlier start
	target := e.seedCycle(7, win(7), false, 0, -1)
	e.issue("plan", "Todo", target, 20)
	e.issue("canceled", "Canceled", target, 50)
	ar := e.issue("archived", "Todo", target, 70)
	e.exec(`UPDATE issues SET archived_at = now() WHERE id = $1`, ar.ID)

	got, err := e.svc.CycleCapacity(ctx, e.org, target)
	if err != nil {
		t.Fatal(err)
	}
	// Cycles 4, 3, 2 (6 has no snapshot, 5 is archived, 1 is the fourth): (30+0+30)/3 = 20.
	if got.HistoryCycles != 3 || got.Planned != 20 || got.Velocity == nil || *got.Velocity != 20 ||
		got.Verdict != tracker.CapacityFits || got.Status != "upcoming" {
		t.Fatalf("%+v", got)
	}
	e.issue("one more", "Todo", target, 1)
	if got, _ = e.svc.CycleCapacity(ctx, e.org, target); got.Verdict != tracker.CapacityOver || got.Planned != 21 {
		t.Fatalf("over: %+v", got)
	}
	// The clock decides the status.
	e.svc.SetClock(func() time.Time { return win(7).Add(time.Hour) })
	if got, _ = e.svc.CycleCapacity(ctx, e.org, target); got.Status != "active" {
		t.Fatalf("status %s", got.Status)
	}
}

func TestCycleCapacity_NoHistory(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)
	e.svc.SetClock(func() time.Time { return now })
	id := e.seedCycle(1, now, false, 0, -1)
	got, err := e.svc.CycleCapacity(context.Background(), e.org, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Verdict != tracker.CapacityUnknown || got.HistoryCycles != 0 || got.Velocity != nil {
		t.Fatalf("one cycle: %+v", got)
	}
}

func TestCycleCapacity_NoEstimatesCountsIssues(t *testing.T) {
	e := newCycEnv(t)
	base := time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)
	e.svc.SetClock(func() time.Time { return base })
	e.seedCycle(1, base.AddDate(0, 0, -28), true, 0, 4)
	e.seedCycle(2, base.AddDate(0, 0, -14), true, 0, 2)
	id := e.seedCycle(3, base, false, 0, -1)
	for i := 0; i < 3; i++ {
		is := e.issue("i", "Todo", id, 0)
		e.exec(`UPDATE issues SET estimate = NULL WHERE id = $1`, is.ID)
	}
	got, err := e.svc.CycleCapacity(context.Background(), e.org, id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Unit != "issues" || got.Planned != 3 || got.Velocity == nil || *got.Velocity != 3 || got.Verdict != tracker.CapacityFits {
		t.Fatalf("%+v", got)
	}
}

func TestCycleCapacity_HiddenTeamAndCrossOrg(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC)
	e.svc.SetClock(func() time.Time { return now })
	id := e.seedCycle(1, now, false, 0, -1)
	ctx := context.Background()

	hidden := *e.org
	hidden.Access = auth.TeamAccess{All: false, IDs: []uuid.UUID{uuid.New()}}
	if _, err := e.svc.CycleCapacity(ctx, &hidden, id); !isNotFound(err) {
		t.Fatalf("hidden team: %v", err)
	}
	seen := *e.org
	seen.Access = auth.TeamAccess{All: false, IDs: []uuid.UUID{e.team.ID}}
	if _, err := e.svc.CycleCapacity(ctx, &seen, id); err != nil {
		t.Fatalf("visible team: %v", err)
	}
	other := *e.org
	other.ID = uuid.New()
	if _, err := e.svc.CycleCapacity(ctx, &other, id); !isNotFound(err) {
		t.Fatalf("cross-org: %v", err)
	}
}

func isNotFound(err error) bool {
	he, ok := err.(*httpx.Error)
	return ok && he.Status == 404
}
