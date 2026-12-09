package tracker_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// LAUN-191: DeleteTeam, DeleteProject and CountTeamIssues never cross an org.
func TestDelete_CrossOrg(t *testing.T) {
	e := newCycEnv(t) // org orbit with team ORB
	ctx := context.Background()
	other, err := e.q.InsertOrg(ctx, dbq.InsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.CreateTeamTx(ctx, e.q, other.ID, "ACM", "Acme", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := tracker.CreateTeamTx(ctx, e.q, other.ID, "ACN", "Acme 2", ""); err != nil {
		t.Fatal(err)
	}
	acme := &auth.Org{ID: other.ID, Slug: "acme", Name: "Acme", Role: "admin", Access: auth.TeamAccess{All: true}}
	acmeTeam, err := e.q.GetTeamByKeySystem(ctx, dbq.GetTeamByKeySystemParams{OrgID: other.ID, Key: "ACN"})
	if err != nil {
		t.Fatal(err)
	}
	// ACN is empty and not the default: from its own org it could be deleted.
	proj, err := e.svc.CreateProject(ctx, acme, e.chen, tracker.CreateProjectInput{Name: "acme project"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateIssue(ctx, acme, e.chen, tracker.CreateIssueInput{Team: "ACM", Title: "acme issue"}); err != nil {
		t.Fatal(err)
	}
	acmeTeamM, err := e.q.GetTeamByKeySystem(ctx, dbq.GetTeamByKeySystemParams{OrgID: other.ID, Key: "ACM"})
	if err != nil {
		t.Fatal(err)
	}

	notFound := func(name string, err error) {
		t.Helper()
		var api *httpx.Error
		if !errors.As(err, &api) || api.Status != http.StatusNotFound {
			t.Fatalf("%s: %v, want 404", name, err)
		}
	}
	// Called with the ORBIT org, every acme id and key is "not found".
	notFound("team by key", dropInt(e.svc.DeleteTeam(ctx, e.org, e.chen, "ACN")))
	notFound("team by id", dropInt(e.svc.DeleteTeam(ctx, e.org, e.chen, acmeTeam.ID.String())))
	notFound("project", e.svc.DeleteProject(ctx, e.org, e.chen, proj.ID))

	count := func(sql string, args ...any) int {
		var n int
		if err := e.pool.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if count(`SELECT count(*) FROM teams WHERE org_id = $1`, other.ID) != 2 ||
		count(`SELECT count(*) FROM projects WHERE id = $1`, proj.ID) != 1 {
		t.Fatal("a delete crossed the org")
	}
	// The issue count is per org too: acme's issue is not visible from orbit.
	n, err := e.q.CountTeamIssues(ctx, dbq.CountTeamIssuesParams{OrgID: e.org.ID, TeamID: acmeTeamM.ID})
	if err != nil || n != 0 {
		t.Fatalf("CountTeamIssues across orgs: %d %v", n, err)
	}
	n, err = e.q.CountTeamIssues(ctx, dbq.CountTeamIssuesParams{OrgID: other.ID, TeamID: acmeTeamM.ID})
	if err != nil || n != 1 {
		t.Fatalf("CountTeamIssues in its own org: %d %v", n, err)
	}
}

// dropInt keeps the error of a call that also returns a count.
func dropInt(_ int, err error) error { return err }

// LAUN-418: the recurring job holds a schedule row and then takes the rank lock.
// The team delete must not hold the rank lock while it waits for that row (40P01).
// The test plays the job: it holds the schedule row, waits until the delete is
// blocked, then asks for the rank lock. Before the fix the delete already holds
// the rank lock and Postgres aborts one side with a deadlock.
func TestDeleteTeam_NoDeadlockWithRecurringJob(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	team, err := tracker.CreateTeamTx(ctx, e.q, e.org.ID, "ZZZ", "Zed", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.svc.SetClock(func() time.Time { return now })
	ri, err := e.svc.CreateRecurringIssue(ctx, e.org, e.chen, "ZZZ", tracker.CreateRecurringIssueInput{Title: "Due", Frequency: "daily"})
	if err != nil {
		t.Fatal(err)
	}
	job, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = job.Rollback(ctx) }()
	if _, err := job.Exec(ctx, `SELECT 1 FROM recurring_issues WHERE id = $1 FOR UPDATE`, ri.ID); err != nil {
		t.Fatal(err)
	}
	del := make(chan error, 1)
	go func() {
		_, err := e.svc.DeleteTeam(ctx, e.org, e.chen, "ZZZ")
		del <- err
	}()
	// Wait until the delete waits on a lock.
	deadline := time.Now().Add(5 * time.Second)
	for {
		var n int
		if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()
			AND (query ILIKE '%recurring_issues%' OR query ILIKE '%DELETE FROM teams%')`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the delete never waited")
		}
		time.Sleep(20 * time.Millisecond)
	}
	// The job's next step: the rank lock.
	if _, err := job.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:issue-rank:' || $1::text, 0))`, team.ID); err != nil {
		t.Fatalf("the job's rank lock: %v", err)
	}
	if err := job.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-del; err != nil {
		t.Fatalf("delete: %v", err)
	}
}

// LAUN-418 (review): the delete holds the team's schedule rows and then wants the team row.
// A schedule PATCH must therefore take its schedule row BEFORE the team row. The test holds
// the rank lock so the delete stops after its early locks, starts the PATCH, then lets the
// delete go on. If the PATCH took the team row first, it would hold it while it waits for the
// schedule the delete holds, and Postgres would abort one side (40P01).
func TestDeleteTeam_NoDeadlockWithSchedulePatch(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	team, err := tracker.CreateTeamTx(ctx, e.q, e.org.ID, "ZZZ", "Zed", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.svc.SetClock(func() time.Time { return now })
	ri, err := e.svc.CreateRecurringIssue(ctx, e.org, e.chen, "ZZZ", tracker.CreateRecurringIssueInput{Title: "Due", Frequency: "daily"})
	if err != nil {
		t.Fatal(err)
	}
	gate, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = gate.Rollback(ctx) }()
	rank := `SELECT pg_advisory_xact_lock(hashtextextended('devops:issue-rank:' || $1::text, 0))`
	if _, err := gate.Exec(ctx, rank, team.ID); err != nil {
		t.Fatal(err)
	}
	waiting := func(want int) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			var n int
			if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND datname = current_database()`).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if n >= want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("expected %d waiting sessions, have %d", want, n)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	del := make(chan error, 1)
	go func() {
		_, err := e.svc.DeleteTeam(ctx, e.org, e.chen, "ZZZ")
		del <- err
	}()
	waiting(1) // the delete waits for the rank lock
	title := "Renamed"
	patch := make(chan error, 1)
	go func() {
		_, err := e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ZZZ", ri.ID.String(), tracker.UpdateRecurringIssueInput{Title: &title})
		patch <- err
	}()
	// The PATCH waits for the schedule row the delete holds.
	waiting(2)
	if err := gate.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-del; err != nil {
		t.Fatalf("delete: %v", err)
	}
	// The team is gone: the PATCH is a plain 404, never a deadlock answer.
	var api *httpx.Error
	if err := <-patch; !errors.As(err, &api) || api.Status != http.StatusNotFound {
		t.Fatalf("patch: %v, want 404", err)
	}
}
