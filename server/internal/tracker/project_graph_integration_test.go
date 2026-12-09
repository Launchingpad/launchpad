package tracker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// The project graph against a real database (LAUN-306). The clock is
// injected: SnapshotProjects gets `now`, the service gets SetClock.

func TestProjectGraphSnapshotsAndHiddenTeam(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	hid, err := e.svc.CreateTeam(ctx, e.org, e.chen, tracker.TeamInput{Key: "HID", Name: "Hidden"})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Graph", State: "started"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(team, state string, est *int32) tracker.Issue {
		is, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: team, Title: "i", State: state, ProjectID: &pr.ID, Estimate: est})
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	three := int32(3)
	a := mk("ORB", "Todo", &three) // 3 points
	mk("ORB", "Done", nil)         // 1 point (no estimate)
	mk(hid.Key, "In Progress", &three)
	mk("ORB", "Canceled", &three) // out of scope

	d1 := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	d2 := d1.AddDate(0, 0, 1)
	run, err := e.svc.SnapshotProjects(ctx, d1)
	if err != nil || run.Projects != 1 || run.Written != 2 {
		t.Fatalf("run1 = %+v, %v", run, err)
	}
	// A repeat the same day writes nothing.
	if run, err = e.svc.SnapshotProjects(ctx, d1); err != nil || run.Written != 0 {
		t.Fatalf("repeat = %+v, %v", run, err)
	}
	// Day 2: an issue is deleted, so scope drops.
	if err := e.svc.DeleteIssue(ctx, e.org, e.chen, a.Identifier); err != nil {
		t.Fatal(err)
	}
	e.svc.SetClock(func() time.Time { return d2 })
	g, err := e.svc.ProjectGraph(ctx, e.org, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Points) != 2 {
		t.Fatalf("points = %+v", g.Points)
	}
	p1, p2 := g.Points[0], g.Points[1]
	if p1.ScopePoints != 7 || p1.StartedPoints != 3 || p1.CompletedPoints != 1 || p1.ScopeDrop != 0 {
		t.Fatalf("day 1 = %+v", p1)
	}
	if p2.ScopePoints != 4 || p2.ScopeDrop != 3 {
		t.Fatalf("day 2 = %+v", p2)
	}
	if g.Prediction.Status != tracker.PredictionNotEnoughData {
		t.Fatalf("prediction = %+v", g.Prediction)
	}
	if len(g.Breakdown.Assignees) != 1 || g.Breakdown.Assignees[0].Scope != 2 || g.Breakdown.Assignees[0].Percent != 50 {
		t.Fatalf("assignees = %+v", g.Breakdown.Assignees)
	}

	// A viewer who sees only ORB: the HID points are not in the sums.
	var orbID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE key = 'ORB' AND org_id = $1`, e.org.ID).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	restricted := &auth.Org{ID: e.org.ID, Slug: e.org.Slug, Name: e.org.Name, Role: "member", Access: auth.TeamAccess{IDs: []uuid.UUID{orbID}}}
	rg, err := e.svc.ProjectGraph(ctx, restricted, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rg.Points[0].ScopePoints != 4 || rg.Points[0].StartedPoints != 0 {
		t.Fatalf("restricted day 1 = %+v", rg.Points[0])
	}

	// Another org's project, and a project of a hidden team, are 404.
	other := &auth.Org{ID: uuid.New(), Slug: "x", Role: "admin", Access: auth.TeamAccess{All: true}}
	if _, err := e.svc.ProjectGraph(ctx, other, pr.ID); err == nil {
		t.Fatal("cross-org graph was served")
	}
	hp, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "Hidden", State: "started", Teams: []string{hid.Key}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.ProjectGraph(ctx, restricted, hp.ID); err == nil {
		t.Fatal("hidden project graph was served")
	}

	// A team with no issue left keeps a zero row, so the line falls.
	e.svc.SetClock(func() time.Time { return d2.AddDate(0, 0, 1) })
	if _, err := e.svc.SnapshotProjects(ctx, d2.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	n := e.count(`SELECT count(*) FROM project_snapshots WHERE project_id = $1`, pr.ID)
	if n != 6 {
		t.Fatalf("rows = %d, want 6 (2 teams x 3 days)", n)
	}
}

func TestProjectGraphJobStatesAndZones(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	mkProject := func(name, state string) tracker.Project {
		pr, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: name, State: state})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: name, ProjectID: &pr.ID}); err != nil {
			t.Fatal(err)
		}
		return pr
	}
	started := mkProject("S", "started")
	paused := mkProject("P", "paused")
	archived := mkProject("A", "started")
	planned := mkProject("L", "planned")
	e.exec(`UPDATE projects SET archived_at = now() WHERE id = $1`, archived.ID)
	e.exec(`UPDATE orgs SET time_zone = 'Pacific/Auckland' WHERE id = $1`, e.org.ID)

	// 2026-11-02 20:00 UTC is 3 November in Auckland.
	run, err := e.svc.SnapshotProjects(ctx, time.Date(2026, 11, 2, 20, 0, 0, 0, time.UTC))
	if err != nil || run.Projects != 2 || run.Written != 2 {
		t.Fatalf("run = %+v, %v", run, err)
	}
	for id, want := range map[uuid.UUID]int{started.ID: 1, paused.ID: 1, archived.ID: 0, planned.ID: 0} {
		if n := e.count(`SELECT count(*) FROM project_snapshots WHERE project_id = $1 AND snapshot_date = '2026-11-03'`, id); n != want {
			t.Fatalf("project %s rows on 2026-11-03 = %d, want %d", id, n, want)
		}
	}

	// An invalid zone fails the run for its projects, with an error, and reads fail too.
	e.exec(`UPDATE orgs SET time_zone = 'Not/AZone' WHERE id = $1`, e.org.ID)
	if _, err := e.svc.SnapshotProjects(ctx, time.Now()); err == nil {
		t.Fatal("invalid zone: no error")
	}
	if _, err := e.svc.ProjectGraph(ctx, e.org, started.ID); err == nil {
		t.Fatal("invalid zone: graph served")
	}
	e.exec(`UPDATE orgs SET time_zone = 'UTC' WHERE id = $1`, e.org.ID)

	// A completed project gets one final refresh on the first read, and its prediction is complete.
	e.svc.SetClock(func() time.Time { return time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC) })
	if _, err := e.svc.UpdateProject(ctx, e.org, e.chen, paused.ID, tracker.UpdateProjectInput{State: httpx.Opt[string]{Set: true, V: "completed"}}); err != nil {
		t.Fatal(err)
	}
	// The database clock is real time; the test clock is not. Put the completion after the rows.
	e.exec(`UPDATE projects SET completed_at = now() + interval '1 hour' WHERE id = $1`, paused.ID)
	g, err := e.svc.ProjectGraph(ctx, e.org, paused.ID)
	if err != nil {
		t.Fatal(err)
	}
	if g.Prediction.Status != tracker.PredictionComplete {
		t.Fatalf("prediction = %+v", g.Prediction)
	}
	if last := g.Points[len(g.Points)-1]; last.Date != "2026-11-10" {
		t.Fatalf("final point = %+v", last)
	}
	// Archived: read only, inactive.
	ga, err := e.svc.ProjectGraph(ctx, e.org, archived.ID)
	if err != nil || ga.Prediction.Status != tracker.PredictionInactive || len(ga.Points) != 0 {
		t.Fatalf("archived = %+v, %v", ga, err)
	}
}

func TestProjectGraphRefreshGuard(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	pr, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "G", State: "started"})
	if err != nil {
		t.Fatal(err)
	}
	add := func() {
		if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: "i", ProjectID: &pr.ID}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	e.svc.SetClock(func() time.Time { return now })
	add()
	read := func() int64 {
		g, err := e.svc.ProjectGraph(ctx, e.org, pr.ID)
		if err != nil {
			t.Fatal(err)
		}
		return g.Points[len(g.Points)-1].ScopePoints
	}
	if got := read(); got != 1 {
		t.Fatalf("first read = %d", got)
	}
	add()
	now = now.Add(30 * time.Second)
	if got := read(); got != 1 {
		t.Fatalf("a read inside the minute refreshed: %d", got)
	}
	now = now.Add(2 * time.Minute)
	if got := read(); got != 2 {
		t.Fatalf("a read after the minute did not refresh: %d", got)
	}
}

func TestProjectGraphBreakdownHidesHiddenTeam(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	hid, err := e.svc.CreateTeam(ctx, e.org, e.chen, tracker.TeamInput{Key: "HID", Name: "Hidden"})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"orbit-label", "secret-label"} {
		if _, err := e.svc.CreateLabel(ctx, e.org, e.chen, tracker.LabelInput{Name: name}); err != nil {
			t.Fatal(err)
		}
	}
	pr, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "X", State: "started"})
	if err != nil {
		t.Fatal(err)
	}
	mk := func(team, label, assignee string) {
		if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: team, Title: "i", ProjectID: &pr.ID, Labels: []string{label}, Assignee: assignee}); err != nil {
			t.Fatal(err)
		}
	}
	mk("ORB", "orbit-label", "")
	mk(hid.Key, "secret-label", "chen")
	var orbID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE key = 'ORB' AND org_id = $1`, e.org.ID).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	restricted := &auth.Org{ID: e.org.ID, Slug: e.org.Slug, Name: e.org.Name, Role: "member", Access: auth.TeamAccess{IDs: []uuid.UUID{orbID}}}
	g, err := e.svc.ProjectGraph(ctx, restricted, pr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Breakdown.Labels) != 1 || g.Breakdown.Labels[0].Name != "orbit-label" {
		t.Fatalf("labels = %+v", g.Breakdown.Labels)
	}
	if len(g.Breakdown.Assignees) != 1 || g.Breakdown.Assignees[0].Username != nil {
		t.Fatalf("assignees leak the hidden team: %+v", g.Breakdown.Assignees)
	}
	full, err := e.svc.ProjectGraph(ctx, e.org, pr.ID)
	if err != nil || len(full.Breakdown.Labels) != 2 || len(full.Breakdown.Assignees) != 2 {
		t.Fatalf("admin breakdown = %+v, %v", full.Breakdown, err)
	}
}
