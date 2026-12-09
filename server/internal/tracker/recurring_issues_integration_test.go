package tracker_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/httpx"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Recurring issues (LAUN-263, decisions-T103). The job gets an explicit `now`
// and the service clock is injected, so no test waits. The team's time zone is
// the Orbit default, Europe/London.

func (e *cycEnv) riCreate(now time.Time, in tracker.CreateRecurringIssueInput) tracker.RecurringIssue {
	e.t.Helper()
	e.svc.SetClock(func() time.Time { return now })
	ri, err := e.svc.CreateRecurringIssue(context.Background(), e.org, e.chen, "ORB", in)
	if err != nil {
		e.t.Fatal(err)
	}
	return ri
}

func (e *cycEnv) riRun(now time.Time) tracker.RecurringRun {
	e.t.Helper()
	r, err := e.svc.RunRecurringIssues(context.Background(), now)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *cycEnv) issueTitles(title string) int {
	return e.count(`SELECT count(*) FROM issues WHERE org_id = $1 AND title = $2`, e.org.ID, title)
}

func TestRecurringIssues_JobMakesOneIssuePerDueTime(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Daily check", Frequency: "daily", DueInDays: intp(2)})
	next := time.Date(2026, 11, 21, 0, 1, 0, 0, e.loc)
	if !ri.NextRunAt.Equal(next) {
		t.Fatalf("next run %s, want %s", ri.NextRunAt, next)
	}
	// Not due yet.
	if r := e.riRun(next.Add(-time.Minute)); r.Due != 0 || e.issueTitles("Daily check") != 0 {
		t.Fatalf("early run: %+v", r)
	}
	// Due: one issue, with the schedule's fields, the creator and the due date.
	if r := e.riRun(next); r.Created != 1 {
		t.Fatalf("run: %+v", r)
	}
	if e.issueTitles("Daily check") != 1 {
		t.Fatal("no issue made")
	}
	var due string
	var creator bool
	if err := e.pool.QueryRow(context.Background(),
		`SELECT due_date::text, creator_id = $2 FROM issues WHERE org_id = $1 AND title = 'Daily check'`, e.org.ID, e.chen.UserID).Scan(&due, &creator); err != nil {
		t.Fatal(err)
	}
	if due != "2026-11-23" || !creator {
		t.Fatalf("due %s creator %v", due, creator)
	}
	// The normal issue event, and the state history.
	if e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'issue.created'`, e.org.ID) != 1 {
		t.Fatal("no issue.created event")
	}
	// The same instant again, and a minute later: nothing more.
	for _, at := range []time.Time{next, next.Add(time.Minute), next.Add(23 * time.Hour)} {
		if r := e.riRun(at); r.Created != 0 {
			t.Fatalf("repeat at %s: %+v", at, r)
		}
	}
	if e.issueTitles("Daily check") != 1 {
		t.Fatal("a repeat made a second issue")
	}
	// The next day: one more.
	if r := e.riRun(next.AddDate(0, 0, 1)); r.Created != 1 || e.issueTitles("Daily check") != 2 {
		t.Fatalf("day two: %+v", r)
	}
}

func TestRecurringIssues_MissedDueTimesMakeOneIssue(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Catch up", Frequency: "daily"})
	// The server was down for ten days.
	late := now.AddDate(0, 0, 10)
	if r := e.riRun(late); r.Created != 1 {
		t.Fatalf("run: %+v", r)
	}
	if r := e.riRun(late.Add(time.Hour)); r.Created != 0 || e.issueTitles("Catch up") != 1 {
		t.Fatalf("burst: %+v", r)
	}
}

func TestRecurringIssues_EditsAndPauseDoNotTouchMadeIssues(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Old title", Frequency: "daily"})
	day1 := time.Date(2026, 11, 21, 0, 1, 0, 0, e.loc)
	e.riRun(day1)
	title := "New title"
	if _, err := e.svc.UpdateRecurringIssue(context.Background(), e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if e.issueTitles("Old title") != 1 {
		t.Fatal("the made issue changed")
	}
	e.riRun(day1.AddDate(0, 0, 1))
	if e.issueTitles("New title") != 1 {
		t.Fatal("the next issue has the old title")
	}
	// Paused: nothing. Resume: the paused spell is not caught up.
	yes, no := true, false
	paused, err := e.svc.UpdateRecurringIssue(context.Background(), e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{Paused: &yes})
	if err != nil || !paused.Paused {
		t.Fatalf("pause: %v %+v", err, paused)
	}
	week := day1.AddDate(0, 0, 7)
	if r := e.riRun(week); r.Due != 0 {
		t.Fatalf("paused run: %+v", r)
	}
	e.svc.SetClock(func() time.Time { return week })
	res, err := e.svc.UpdateRecurringIssue(context.Background(), e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{Paused: &no})
	if err != nil || !res.NextRunAt.After(week) {
		t.Fatalf("resume: %v %+v", err, res)
	}
	if r := e.riRun(week); r.Created != 0 {
		t.Fatalf("resume made a burst: %+v", r)
	}
}

func TestRecurringIssues_DeletedCreatorPauses(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Orphan", Frequency: "daily"})
	e.exec(`UPDATE recurring_issues SET creator_id = NULL WHERE id = $1`, ri.ID)
	r := e.riRun(now.AddDate(0, 0, 1))
	if r.Created != 0 || r.Paused != 1 || e.issueTitles("Orphan") != 0 {
		t.Fatalf("run: %+v", r)
	}
	if e.count(`SELECT count(*) FROM recurring_issues WHERE id = $1 AND paused`, ri.ID) != 1 {
		t.Fatal("not paused")
	}
}

func TestRecurringIssues_TeamDeleteCascadesAndNoMakeInArchivedTeam(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Gone", Frequency: "daily"})
	e.exec(`UPDATE teams SET archived_at = now() WHERE id = $1`, e.team.ID)
	if r := e.riRun(now.AddDate(0, 0, 2)); r.Created != 0 {
		t.Fatalf("archived team made an issue: %+v", r)
	}
	e.exec(`UPDATE teams SET archived_at = NULL WHERE id = $1`, e.team.ID)
	e.exec(`DELETE FROM teams WHERE id = $1`, e.team.ID)
	if e.count(`SELECT count(*) FROM recurring_issues`) != 0 {
		t.Fatal("the schedule outlived its team")
	}
}

func TestRecurringIssues_Validation(t *testing.T) {
	e := newCycEnv(t)
	for name, in := range map[string]tracker.CreateRecurringIssueInput{
		"no frequency": {Title: "x"},
		"bad interval": {Title: "x", Frequency: "weekly", Interval: intp(53)},
		"no title":     {Frequency: "daily"},
		"bad due":      {Title: "x", Frequency: "daily", DueInDays: intp(400)},
	} {
		_, err := e.svc.CreateRecurringIssue(context.Background(), e.org, e.chen, "ORB", in)
		if he, ok := err.(*httpx.Error); !ok || he.Status != 400 {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func intp(n int) *int { return &n }

func (e *cycEnv) pausedReason(id uuid.UUID) string {
	e.t.Helper()
	var r *string
	if err := e.pool.QueryRow(context.Background(), `SELECT paused_reason FROM recurring_issues WHERE id = $1`, id).Scan(&r); err != nil {
		e.t.Fatal(err)
	}
	if r == nil {
		return ""
	}
	return *r
}

func (e *cycEnv) recurringEvents() int {
	return e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated' AND payload->'changes' ? 'recurringIssues'`, e.org.ID)
}

// The creator's access is re-checked at run time (decisions-T103 #16): a creator who lost the
// team pauses the schedule, and nothing is made.
func TestRecurringIssues_CreatorLosesTeamAccessPauses(t *testing.T) {
	e := newCycEnv(t)
	rid := testdb.AddMember(t, e.pool, e.org.ID, "rita", "member")
	testdb.MakeRestricted(t, e.pool, e.org.ID, rid, e.team.ID)
	rorg := &auth.Org{ID: e.org.ID, Slug: e.org.Slug, Role: "member", Access: auth.NewTeamAccess("member", "selected", []uuid.UUID{e.team.ID})}
	rita := &auth.Principal{UserID: rid, Username: "rita"}
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.svc.SetClock(func() time.Time { return now })
	ri, err := e.svc.CreateRecurringIssue(context.Background(), rorg, rita, "ORB", tracker.CreateRecurringIssueInput{Title: "Lost", Frequency: "daily"})
	if err != nil {
		t.Fatal(err)
	}
	// Still has the team: one issue, made as rita with her own access.
	day1 := now.AddDate(0, 0, 1)
	if r := e.riRun(day1); r.Created != 1 {
		t.Fatalf("run: %+v", r)
	}
	// Access removed (team access 'selected', no team rows).
	e.exec(`DELETE FROM team_members WHERE org_id = $1 AND user_id = $2`, e.org.ID, rid)
	before, events := e.issueTitles("Lost"), e.recurringEvents()
	r := e.riRun(day1.AddDate(0, 0, 1))
	if r.Created != 0 || r.Paused != 1 || e.issueTitles("Lost") != before {
		t.Fatalf("run: %+v", r)
	}
	if e.pausedReason(ri.ID) != "access" || e.recurringEvents() != events+1 {
		t.Fatalf("reason %q, events %d", e.pausedReason(ri.ID), e.recurringEvents())
	}
	// A paused schedule is not due again.
	if r := e.riRun(day1.AddDate(0, 0, 9)); r.Due != 0 {
		t.Fatalf("paused run: %+v", r)
	}
}

func TestRecurringIssues_CreatorBecomesAgentOrLeavesPauses(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	agent := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "By agent", Frequency: "daily"})
	left := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "By leaver", Frequency: "daily"})
	e.exec(`UPDATE users SET is_agent = true, email = NULL WHERE id = $1`, e.chen.UserID)
	r := e.riRun(now.AddDate(0, 0, 1))
	if r.Created != 0 || r.Paused != 2 || e.pausedReason(agent.ID) != "creator" || e.pausedReason(left.ID) != "creator" {
		t.Fatalf("run %+v reasons %q %q", r, e.pausedReason(agent.ID), e.pausedReason(left.ID))
	}
	// Left the org.
	e.exec(`UPDATE users SET is_agent = false WHERE id = $1`, e.chen.UserID)
	e.exec(`UPDATE recurring_issues SET paused = false, paused_reason = NULL, next_run_at = $1`, now)
	e.exec(`DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.org.ID, e.chen.UserID)
	if r := e.riRun(now.AddDate(0, 0, 1)); r.Created != 0 || r.Paused != 2 {
		t.Fatalf("left the org: %+v", r)
	}
}

// A poison schedule backs off, pauses after five failures in a row, stores only a fixed word,
// and never starves a healthy one behind it.
func TestRecurringIssues_PoisonBacksOffAndPauses(t *testing.T) {
	e := newCycEnv(t)
	e.exec(`CREATE FUNCTION poison_issue() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.title LIKE 'poison%' THEN RAISE EXCEPTION 'secret detail of the failure'; END IF; RETURN NEW; END $$`)
	e.exec(`CREATE TRIGGER poison_issue BEFORE INSERT ON issues FOR EACH ROW EXECUTE FUNCTION poison_issue()`)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	p1 := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "poison one", Frequency: "daily"})
	p2 := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "poison two", Frequency: "daily"})
	e.riCreate(now.Add(time.Hour), tracker.CreateRecurringIssueInput{Title: "healthy", Frequency: "daily"})
	// The poison schedules are due first; with a cap of 2 the healthy one waits behind them.
	e.exec(`UPDATE recurring_issues SET next_run_at = $1 WHERE title LIKE 'poison%'`, now.Add(-time.Hour))
	e.exec(`UPDATE recurring_issues SET next_run_at = $1 WHERE title = 'healthy'`, now.Add(-time.Minute))
	e.svc.SetMaxRecurringPerRun(2)
	at := now
	if _, err := e.svc.RunRecurringIssues(context.Background(), at); err == nil {
		t.Fatal("no error from a poison run")
	}
	if e.issueTitles("healthy") != 0 {
		t.Fatal("healthy ran in the same capped run")
	}
	// The same instant again: the poison ones are pushed out, so the healthy one runs now.
	r, err := e.svc.RunRecurringIssues(context.Background(), at)
	if err != nil || r.Created != 1 || e.issueTitles("healthy") != 1 {
		t.Fatalf("starved: %+v %v", r, err)
	}
	var fails int
	var lastErr *string
	var next time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT fail_count, last_error, next_run_at FROM recurring_issues WHERE id = $1`, p1.ID).Scan(&fails, &lastErr, &next); err != nil {
		t.Fatal(err)
	}
	if fails != 1 || lastErr == nil || *lastErr != "failed" || !next.Equal(at.Add(10*time.Minute)) {
		t.Fatalf("after one failure: %d %v %s", fails, lastErr, next)
	}
	// Four more failures: the fifth pauses it with the reason errors and one event.
	events := e.recurringEvents()
	e.svc.SetMaxRecurringPerRun(100)
	for i := 1; i < 5; i++ {
		at = at.AddDate(0, 0, 3*i) // past any backoff
		_, _ = e.svc.RunRecurringIssues(context.Background(), at)
	}
	if e.pausedReason(p1.ID) != "errors" || e.pausedReason(p2.ID) != "errors" || e.recurringEvents() != events+2 {
		t.Fatalf("reasons %q %q events %d", e.pausedReason(p1.ID), e.pausedReason(p2.ID), e.recurringEvents())
	}
	// No error text was stored anywhere on the row.
	if e.count(`SELECT count(*) FROM recurring_issues WHERE row_to_json(recurring_issues)::text LIKE '%secret detail%'`) != 0 {
		t.Fatal("an error text was stored")
	}
}

// A PATCH that waits for a job run reads what the run wrote: it does not put back the stale
// next_run_at, so the due time is not made twice.
func TestRecurringIssues_PatchWaitsForRunAndKeepsItsAdvance(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Race", Frequency: "daily"})
	due := ri.NextRunAt
	// A "job run" holds the row lock.
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM recurring_issues WHERE id = $1 FOR UPDATE`, ri.ID); err != nil {
		t.Fatal(err)
	}
	title := "Race renamed"
	type res struct {
		ri  tracker.RecurringIssue
		err error
	}
	done := make(chan res, 1)
	go func() {
		out, err := e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{Title: &title})
		done <- res{out, err}
	}()
	select {
	case <-done:
		t.Fatal("the PATCH did not wait for the row lock")
	case <-time.After(400 * time.Millisecond):
	}
	// The run advances the schedule and commits.
	advanced := due.AddDate(0, 0, 1)
	if _, err := tx.Exec(ctx, `UPDATE recurring_issues SET next_run_at = $2, last_run_at = $3 WHERE id = $1`, ri.ID, advanced, due); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	if !got.ri.NextRunAt.Equal(advanced) || got.ri.Title != title || got.ri.LastRunAt == nil {
		t.Fatalf("the PATCH wrote a stale copy: %+v", got.ri)
	}
	// The due time that was already run is not made again.
	if r := e.riRun(due); r.Created != 0 || e.issueTitles("Race") != 0 {
		t.Fatalf("run at the old due time: %+v", r)
	}
}

// Two runs (two instances) never make a second issue for one due time, and a run skips a
// schedule another run holds.
func TestRecurringIssues_TwoInstancesMakeOneIssuePerDueTime(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	var first tracker.RecurringIssue
	for i := 0; i < 6; i++ {
		ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Twin", Frequency: "daily"})
		if i == 0 {
			first = ri
		}
	}
	at := first.NextRunAt
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := e.svc.RunRecurringIssues(ctx, at)
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			total += r.Created
			mu.Unlock()
		}()
	}
	wg.Wait()
	if total != 6 || e.issueTitles("Twin") != 6 {
		t.Fatalf("created %d, issues %d, want 6", total, e.issueTitles("Twin"))
	}
	// A locked schedule is skipped, then made once the lock is released without an advance.
	e.exec(`UPDATE recurring_issues SET next_run_at = $1 WHERE id = $2`, at.AddDate(0, 0, -1), first.ID)
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM recurring_issues WHERE id = $1 FOR UPDATE`, first.ID); err != nil {
		t.Fatal(err)
	}
	if r := e.riRun(at); r.Created != 0 {
		t.Fatalf("a held schedule was run: %+v", r)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if r := e.riRun(at); r.Created != 1 {
		t.Fatalf("after the lock: %+v", r)
	}
}

func TestRecurringIssues_StartDateBounds(t *testing.T) {
	e := newCycEnv(t)
	for _, d := range []string{"0000-01-01", "1999-12-31", "2101-01-01", "9999-12-31"} {
		_, err := e.svc.CreateRecurringIssue(context.Background(), e.org, e.chen, "ORB", tracker.CreateRecurringIssueInput{Title: "x", Frequency: "daily", StartDate: d})
		if he, ok := err.(*httpx.Error); !ok || he.Status != 400 {
			t.Errorf("%s: %v", d, err)
		}
	}
	ri, err := e.svc.CreateRecurringIssue(context.Background(), e.org, e.chen, "ORB", tracker.CreateRecurringIssueInput{Title: "x", Frequency: "daily", StartDate: "2000-01-01"})
	if err != nil {
		t.Fatal(err)
	}
	sd := "2101-01-01"
	_, err = e.svc.UpdateRecurringIssue(context.Background(), e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{StartDate: &sd})
	if he, ok := err.(*httpx.Error); !ok || he.Status != 400 {
		t.Errorf("patch: %v", err)
	}
}

// --- LAUN-392 options (decisions-T125) ---

func (e *cycEnv) label(name string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	if err := e.pool.QueryRow(context.Background(),
		`INSERT INTO labels (org_id, name) VALUES ($1, $2) RETURNING id`, e.org.ID, name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func TestRecurringIssues_LabelsRunTimeAndLastIssue(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ops, gone := e.label("ops-rec"), e.label("gone-rec")
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{
		Title: "Labelled", Frequency: "daily", RunTime: "09:30", Labels: []string{"ops-rec", gone.String()},
	})
	if ri.RunTime != "09:30" || len(ri.LabelIDs) != 2 || ri.LastIssueID != nil {
		t.Fatalf("created: %+v", ri)
	}
	next := time.Date(2026, 11, 21, 9, 30, 0, 0, e.loc)
	if !ri.NextRunAt.Equal(next) {
		t.Fatalf("next run %s, want %s", ri.NextRunAt, next)
	}
	// One label is archived before the run: it drops out, the run still works.
	e.exec(`UPDATE labels SET archived_at = now() WHERE id = $1`, gone)
	if r := e.riRun(next); r.Created != 1 {
		t.Fatalf("run: %+v", r)
	}
	if n := e.count(`SELECT count(*) FROM issue_labels il JOIN issues i ON i.id = il.issue_id WHERE i.title = 'Labelled' AND il.label_id = $1`, ops); n != 1 {
		t.Fatalf("label on the made issue: %d", n)
	}
	if n := e.count(`SELECT count(*) FROM issue_labels il JOIN issues i ON i.id = il.issue_id WHERE i.title = 'Labelled'`); n != 1 {
		t.Fatalf("labels on the made issue: %d", n)
	}
	list, err := e.svc.ListRecurringIssues(ctx, e.org, "ORB")
	if err != nil || len(list.Items) != 1 {
		t.Fatal(err, list)
	}
	got := list.Items[0]
	if got.LastIssueID == nil || got.LastIssueIdentifier == nil || *got.LastIssueIdentifier == "" {
		t.Fatalf("last issue not linked: %+v", got)
	}
	// An unknown label is 400; a null clears the set.
	if _, err := e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{
		Labels: httpx.Opt[[]string]{Set: true, V: []string{"nope-rec"}}}); !isBadRequest(err) {
		t.Fatalf("unknown label: %v", err)
	}
	cleared, err := e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{
		Labels: httpx.Opt[[]string]{Set: true, Null: true}})
	if err != nil || len(cleared.LabelIDs) != 0 {
		t.Fatalf("clear: %v %+v", err, cleared)
	}
	// A deleted last issue clears the link.
	e.exec(`DELETE FROM issues WHERE id = $1`, *got.LastIssueID)
	list, _ = e.svc.ListRecurringIssues(ctx, e.org, "ORB")
	if list.Items[0].LastIssueID != nil {
		t.Fatal("link kept after the issue was deleted")
	}
}

func TestRecurringIssues_WaitForDone(t *testing.T) {
	e := newCycEnv(t)
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Wait for me", Frequency: "daily", WaitForDone: true})
	day1 := time.Date(2026, 11, 21, 0, 1, 0, 0, e.loc)
	if r := e.riRun(day1); r.Created != 1 {
		t.Fatalf("first: %+v", r)
	}
	ctx := context.Background()
	before, err := e.svc.ListRecurringIssues(ctx, e.org, "ORB")
	if err != nil || before.Items[0].LastRunAt == nil {
		t.Fatalf("list: %v %+v", err, before)
	}
	// Still open: the next due time makes nothing, and the schedule moves on.
	if r := e.riRun(day1.AddDate(0, 0, 1)); r.Created != 0 || r.Due != 1 || e.issueTitles("Wait for me") != 1 {
		t.Fatalf("open: %+v", r)
	}
	// A skip moves only the next due time; last_run_at stays the last issue made.
	after, _ := e.svc.ListRecurringIssues(ctx, e.org, "ORB")
	if !after.Items[0].LastRunAt.Equal(*before.Items[0].LastRunAt) || !after.Items[0].NextRunAt.After(before.Items[0].NextRunAt) {
		t.Fatalf("skip: lastRunAt %v -> %v, next %v -> %v", before.Items[0].LastRunAt, after.Items[0].LastRunAt, before.Items[0].NextRunAt, after.Items[0].NextRunAt)
	}
	// Done: the following due time makes one.
	e.exec(`UPDATE issues SET state_id = (SELECT id FROM workflow_states WHERE org_id = $1 AND type = 'completed' LIMIT 1) WHERE title = 'Wait for me'`, e.org.ID)
	if r := e.riRun(day1.AddDate(0, 0, 2)); r.Created != 1 || e.issueTitles("Wait for me") != 2 {
		t.Fatalf("done: %+v", r)
	}
}

func TestRecurringIssues_WeekdaysOrgCapAndValidation(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc) // a Friday
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "MWF", Frequency: "weekly", Weekdays: []int{1, 3, 5}})
	if want := time.Date(2026, 11, 23, 0, 1, 0, 0, e.loc); !ri.NextRunAt.Equal(want) {
		t.Fatalf("next %s, want %s", ri.NextRunAt, want)
	}
	if len(ri.Weekdays) != 3 {
		t.Fatalf("weekdays %v", ri.Weekdays)
	}
	// Weekdays on a daily schedule, a bad run time: 400.
	for _, in := range []tracker.CreateRecurringIssueInput{
		{Title: "x", Frequency: "daily", Weekdays: []int{1}},
		{Title: "x", Frequency: "daily", RunTime: "25:00"},
	} {
		if _, err := e.svc.CreateRecurringIssue(ctx, e.org, e.chen, "ORB", in); !isBadRequest(err) {
			t.Fatalf("%+v: %v", in, err)
		}
	}
	// A new run time reschedules; going daily drops the weekdays.
	rt, daily := "08:00", "daily"
	up, err := e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{RunTime: &rt})
	if err != nil || up.RunTime != "08:00" || !up.NextRunAt.Equal(time.Date(2026, 11, 23, 8, 0, 0, 0, e.loc)) {
		t.Fatalf("run time: %v %+v", err, up)
	}
	up, err = e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ORB", ri.ID.String(), tracker.UpdateRecurringIssueInput{Frequency: &daily})
	if err != nil || len(up.Weekdays) != 0 {
		t.Fatalf("daily: %v %+v", err, up)
	}
	// The org cap: fill it with rows, then one more is 400.
	e.fillOrg(199)
	if _, err := e.svc.CreateRecurringIssue(ctx, e.org, e.chen, "ORB", tracker.CreateRecurringIssueInput{Title: "over", Frequency: "daily"}); !isBadRequest(err) {
		t.Fatalf("org cap: %v", err)
	}
}

func isBadRequest(err error) bool {
	he, ok := err.(*httpx.Error)
	return ok && he.Status == 400
}

// A last issue that moved to another team is not named: neither id nor identifier (LAUN-392 review).
func TestRecurringIssues_MovedLastIssueIsNotNamed(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Mover", Frequency: "daily"})
	e.riRun(time.Date(2026, 11, 21, 0, 1, 0, 0, e.loc))
	list, _ := e.svc.ListRecurringIssues(ctx, e.org, "ORB")
	if list.Items[0].LastIssueID == nil || list.Items[0].LastIssueIdentifier == nil {
		t.Fatalf("not linked: %+v", list.Items[0])
	}
	e.exec(`INSERT INTO teams (org_id, key, name) VALUES ($1, 'ELSE', 'Else')`, e.org.ID)
	e.exec(`INSERT INTO workflow_states (org_id, team_id, name, type) SELECT $1, id, 'Todo', 'unstarted' FROM teams WHERE org_id = $1 AND key = 'ELSE'`, e.org.ID)
	e.exec(`UPDATE issues SET team_id = t.id, state_id = (SELECT id FROM workflow_states WHERE team_id = t.id), number = 999
	        FROM teams t WHERE t.org_id = $1 AND t.key = 'ELSE' AND issues.title = 'Mover'`, e.org.ID)
	list, _ = e.svc.ListRecurringIssues(ctx, e.org, "ORB")
	if list.Items[0].LastIssueID != nil || list.Items[0].LastIssueIdentifier != nil {
		t.Fatalf("a moved issue is named: %+v", list.Items[0])
	}
}

// The org cap is exact under concurrent creates (the org advisory lock, then the team lock).
func TestRecurringIssues_OrgCapExactUnderConcurrency(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	e.fillOrg(198)
	var wg sync.WaitGroup
	errs := make([]error, 6)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.svc.CreateRecurringIssue(ctx, e.org, e.chen, "ORB", tracker.CreateRecurringIssueInput{Title: "race", Frequency: "daily"})
		}()
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		} else if !isBadRequest(err) {
			t.Fatal(err)
		}
	}
	if ok != 2 || e.count(`SELECT count(*) FROM recurring_issues WHERE org_id = $1`, e.org.ID) != 200 {
		t.Fatalf("created %d, want exactly 2 up to the cap of 200", ok)
	}
}

// fillOrg adds n schedules to a second team, so the per-team cap of the first team is not the limit under test.
func (e *cycEnv) fillOrg(n int) {
	e.t.Helper()
	e.exec(`INSERT INTO teams (org_id, key, name) VALUES ($1, 'FILL', 'Fill')`, e.org.ID)
	e.exec(`INSERT INTO recurring_issues (org_id, team_id, title, frequency, start_date, next_run_at)
	        SELECT $1, (SELECT id FROM teams WHERE org_id = $1 AND key = 'FILL'), 'fill', 'daily', '2026-11-20', now() + interval '1 day'
	        FROM generate_series(1, $2::int)`, e.org.ID, n)
}

// LAUN-415: the PATCH takes the team row lock (NO KEY UPDATE), then the schedule row. The job
// takes the schedule row, then the rank advisory lock and the issue counter, and never waits on
// the team row lock (the issue insert takes only KEY SHARE on it). So the two cannot form a
// cycle. Here a "PATCH" holds the team lock; the job must finish without waiting, and the
// "PATCH" must then still get the row.
func TestRecurringIssues_JobAndPatchLockOrderCannotDeadlock(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Order", Frequency: "daily"})
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM teams WHERE id = $1 FOR NO KEY UPDATE`, ri.TeamID); err != nil {
		t.Fatal(err)
	}
	type res struct {
		r   tracker.RecurringRun
		err error
	}
	done := make(chan res, 1)
	go func() {
		r, err := e.svc.RunRecurringIssues(ctx, ri.NextRunAt)
		done <- res{r, err}
	}()
	select {
	case got := <-done:
		if got.err != nil || got.r.Created != 1 {
			t.Fatalf("run: %+v %v", got.r, got.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the job waited on the team lock a PATCH holds")
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM recurring_issues WHERE id = $1 FOR UPDATE`, ri.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if e.issueTitles("Order") != 1 {
		t.Fatal("no issue made")
	}
}

// LAUN-415: labels null and [] both clear the set; absent keeps it (decoded from JSON, as the
// route does).
func TestRecurringIssues_PatchLabelsNullAndEmptyClear(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	e.label("keep-a")
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Lab", Frequency: "daily", Labels: []string{"keep-a"}})
	patch := func(body string) tracker.RecurringIssue {
		t.Helper()
		var in tracker.UpdateRecurringIssueInput
		if err := json.Unmarshal([]byte(body), &in); err != nil {
			t.Fatal(err)
		}
		out, err := e.svc.UpdateRecurringIssue(ctx, e.org, e.chen, "ORB", ri.ID.String(), in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := patch(`{"title":"Lab2"}`); len(got.LabelIDs) != 1 {
		t.Fatalf("absent changed the labels: %v", got.LabelIDs)
	}
	if got := patch(`{"labels":null}`); len(got.LabelIDs) != 0 {
		t.Fatalf("null did not clear: %v", got.LabelIDs)
	}
	if got := patch(`{"labels":["keep-a"]}`); len(got.LabelIDs) != 1 {
		t.Fatalf("set: %v", got.LabelIDs)
	}
	if got := patch(`{"labels":[]}`); len(got.LabelIDs) != 0 {
		t.Fatalf("[] did not clear: %v", got.LabelIDs)
	}
	if n := e.count(`SELECT count(*) FROM recurring_issue_labels WHERE recurring_id = $1`, ri.ID); n != 0 {
		t.Fatalf("rows left: %d", n)
	}
}

// LAUN-420: an issue delete must take the schedule row (last_issue_id is ON DELETE SET NULL)
// BEFORE the rank lock, the job's order. Here a "job" holds the schedule row; the delete must
// wait on it WITHOUT holding the rank lock, or the job's next step (the rank lock) deadlocks.
func TestRecurringIssues_IssueDeleteTakesScheduleBeforeRankLock(t *testing.T) {
	e := newCycEnv(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, e.loc)
	ri := e.riCreate(now, tracker.CreateRecurringIssueInput{Title: "Del", Frequency: "daily"})
	if r := e.riRun(ri.NextRunAt); r.Created != 1 {
		t.Fatalf("run: %+v", r)
	}
	var issueID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT i.id FROM issues i JOIN recurring_issues r ON r.last_issue_id = i.id WHERE r.id = $1`, ri.ID).Scan(&issueID); err != nil {
		t.Fatal(err)
	}
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM recurring_issues WHERE id = $1 FOR UPDATE`, ri.ID); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- e.svc.DeleteIssue(ctx, e.org, e.chen, issueID.String()) }()
	time.Sleep(500 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("the delete finished while the schedule row was held: %v", err)
	default:
	}
	var free bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtextextended('devops:issue-rank:' || $1::text, 0))`, ri.TeamID).Scan(&free); err != nil {
		t.Fatal(err)
	}
	if !free {
		t.Fatal("the delete holds the rank lock while it waits for the schedule row (deadlock with the job)")
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the delete did not finish")
	}
	if n := e.count(`SELECT count(*) FROM recurring_issues WHERE id = $1 AND last_issue_id IS NULL`, ri.ID); n != 1 {
		t.Fatal("last_issue_id not cleared")
	}
}
