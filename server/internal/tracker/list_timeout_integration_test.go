package tracker_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"devops/internal/httpx"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-361 (decisions-T131 #6): a list that runs past the statement timeout
// answers 503 overloaded, and the setting ends with the transaction.
func TestListStatementTimeout(t *testing.T) {
	testdb.Require(t)
	e := newCycEnv(t)
	ctx := context.Background()
	if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: testdb.TeamKey, Title: "seed"}); err != nil {
		t.Fatal(err)
	}
	// Many rows with a long description, so three text rules scan far longer than 1 ms.
	testdb.MustExec(t, e.pool, `INSERT INTO issues (org_id, team_id, number, title, description, state_id)
		SELECT i.org_id, i.team_id, i.number + g, 'bulk', repeat('x', 3000), i.state_id
		FROM issues i, generate_series(1, 8000) g WHERE i.title = 'seed'`)
	var before string
	if err := e.pool.QueryRow(ctx, `SHOW statement_timeout`).Scan(&before); err != nil {
		t.Fatal(err)
	}

	raw := `{"or":[{"field":"query","op":"contains","value":"zq1"},{"field":"query","op":"contains","value":"zq2"},{"field":"query","op":"contains","value":"zq3"}]}`
	f, err := tracker.ParseIssueFilter([]byte(raw), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old := tracker.ListStatementTimeout
	tracker.ListStatementTimeout = time.Millisecond
	t.Cleanup(func() { tracker.ListStatementTimeout = old })
	_, err = e.svc.ListIssues(ctx, e.org, e.chen, tracker.ListFilter{Filter: f, Limit: 50})
	var he *httpx.Error
	if !errors.As(err, &he) || he.Status != http.StatusServiceUnavailable || he.Code != httpx.CodeOverloaded {
		t.Fatalf("slow list: %v, want 503 overloaded", err)
	}

	// The setting is LOCAL: no pooled connection keeps it.
	for i := 0; i < 8; i++ {
		var got string
		if err := e.pool.QueryRow(ctx, `SHOW statement_timeout`).Scan(&got); err != nil || got != before {
			t.Fatalf("statement_timeout leaked to the pool: %q (was %q) %v", got, before, err)
		}
	}
	tracker.ListStatementTimeout = old
	if _, err := e.svc.ListIssues(ctx, e.org, e.chen, tracker.ListFilter{Filter: f, Limit: 50}); err != nil {
		t.Fatalf("same list with the normal timeout: %v", err)
	}
}

// LAUN-361 (decisions-T131 #2, #3): the trigger keeps an explicit join time on
// INSERT and on an upsert with the same cycle; a new cycle sets now().
func TestCycleAddedAtTrigger(t *testing.T) {
	testdb.Require(t)
	e := newCycEnv(t)
	ctx := context.Background()
	if _, err := e.svc.CreateIssue(ctx, e.org, e.chen, tracker.CreateIssueInput{Team: testdb.TeamKey, Title: "seed"}); err != nil {
		t.Fatal(err)
	}
	testdb.MustExec(t, e.pool, `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		VALUES ($1, $2, 1, '2026-01-05', '2026-01-19'), ($1, $2, 2, '2026-01-19', '2026-02-02')`, e.org.ID, e.team.ID)
	cyc := func(n int) string {
		var id string
		if err := e.pool.QueryRow(ctx, `SELECT id::text FROM cycles WHERE org_id = $1 AND number = $2`, e.org.ID, n).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	stamp := func(id string) string {
		var s *string
		if err := e.pool.QueryRow(ctx, `SELECT to_char(cycle_added_at AT TIME ZONE 'UTC', 'YYYY-MM-DD HH24:MI') FROM issues WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if s == nil {
			return ""
		}
		return *s
	}
	ins := `INSERT INTO issues (id, org_id, team_id, number, title, state_id, cycle_id, cycle_added_at)
		SELECT $1::uuid, org_id, team_id, number + $4::int, 'x', state_id, $2::uuid, $3::timestamptz FROM issues WHERE title = 'seed'`
	const id = "01a1fec1-51d0-7696-9e36-4018c9473b60"
	testdb.MustExec(t, e.pool, ins, id, cyc(1), "2026-01-07 10:00:00+00", 100)
	if got := stamp(id); got != "2026-01-07 10:00" {
		t.Fatalf("explicit value on insert: %q", got)
	}
	// An upsert with the same cycle (a re-import) keeps the old value.
	testdb.MustExec(t, e.pool, ins+` ON CONFLICT (id) DO UPDATE SET cycle_id = EXCLUDED.cycle_id`, id, cyc(1), nil, 100)
	if got := stamp(id); got != "2026-01-07 10:00" {
		t.Fatalf("same-cycle upsert moved the time: %q", got)
	}
	// Another cycle is a new join: now().
	testdb.MustExec(t, e.pool, `UPDATE issues SET cycle_id = $2 WHERE id = $1`, id, cyc(2))
	if got := stamp(id); got == "2026-01-07 10:00" || got == "" {
		t.Fatalf("new cycle kept the old time: %q", got)
	}
	// No explicit value on insert: now().
	const id2 = "01a1fec1-51d0-7696-9e36-4018c9473b61"
	testdb.MustExec(t, e.pool, ins, id2, cyc(1), nil, 101)
	if got := stamp(id2); got == "" {
		t.Fatal("insert with a cycle and no value left the time NULL")
	}
}
