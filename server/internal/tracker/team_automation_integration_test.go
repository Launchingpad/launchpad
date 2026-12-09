package tracker_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// Team automations (LAUN-257, decisions-T80). The job gets an explicit `now`;
// the rows are aged with SQL, so no test waits.

var autoNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

type autoEnv struct{ *cycEnv }

func newAutoEnv(t *testing.T) *autoEnv {
	e := &autoEnv{newCycEnv(t)}
	e.svc.SetClock(func() time.Time { return autoNow })
	return e
}

func ageOpt(n int) httpx.Opt[int] { return httpx.Opt[int]{Set: true, V: n} }

// settings sets the two automations (0: leave, -1: off).
func (e *autoEnv) settings(closeDays, archiveMonths int) {
	e.t.Helper()
	in := tracker.UpdateTeamInput{}
	for _, f := range []struct {
		v   int
		dst *httpx.Opt[int]
	}{{closeDays, &in.AutoCloseDays}, {archiveMonths, &in.AutoArchiveMonths}} {
		switch {
		case f.v > 0:
			*f.dst = ageOpt(f.v)
		case f.v < 0:
			*f.dst = httpx.Opt[int]{Set: true, Null: true}
		}
	}
	if _, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB", in); err != nil {
		e.t.Fatal(err)
	}
}

func (e *autoEnv) mk(title, state string) tracker.Issue {
	e.t.Helper()
	is, err := e.svc.CreateIssue(context.Background(), e.org, e.chen, tracker.CreateIssueInput{Team: "ORB", Title: title, State: state})
	if err != nil {
		e.t.Fatal(err)
	}
	return is
}

// age makes the issue's last activity `d` ago (updated_at and, for a closed
// one, its closing time).
func (e *autoEnv) age(id uuid.UUID, d time.Duration) {
	e.t.Helper()
	ts := autoNow.Add(-d)
	e.exec(`UPDATE issues SET updated_at = $2, created_at = LEAST(created_at, $2),
		completed_at = CASE WHEN completed_at IS NOT NULL THEN $2 END, canceled_at = CASE WHEN canceled_at IS NOT NULL THEN $2 END WHERE id = $1`, id, ts)
	e.exec(`DELETE FROM issue_activity WHERE issue_id = $1`, id)
	e.exec(`UPDATE comments SET created_at = $2 WHERE issue_id = $1`, id, ts)
}

func (e *autoEnv) runAuto() tracker.AutomationRun {
	e.t.Helper()
	r, err := e.svc.RunTeamAutomations(context.Background(), autoNow)
	if err != nil {
		e.t.Fatal(err)
	}
	return r
}

func (e *autoEnv) stateType(id uuid.UUID) (string, *time.Time) {
	e.t.Helper()
	var typ string
	var arch *time.Time
	if err := e.pool.QueryRow(context.Background(),
		`SELECT s.type, i.archived_at FROM issues i JOIN workflow_states s ON s.id = i.state_id WHERE i.id = $1`, id).Scan(&typ, &arch); err != nil {
		e.t.Fatal(err)
	}
	return typ, arch
}

const day = 24 * time.Hour

func TestAutomation_OffByDefaultAndSettingsValidation(t *testing.T) {
	e := newAutoEnv(t)
	old := e.mk("old", "Backlog")
	e.age(old.ID, 400*day)
	if r := e.runAuto(); r.Teams != 0 || r.Closed != 0 {
		t.Fatalf("a team with both settings off was touched: %+v", r)
	}
	team, _ := e.svc.GetTeam(context.Background(), e.org, "ORB")
	if team.AutoCloseDays != nil || team.AutoArchiveMonths != nil {
		t.Fatal("the settings are not off by default")
	}
	for _, in := range []tracker.UpdateTeamInput{
		{AutoCloseDays: ageOpt(45)}, {AutoCloseDays: ageOpt(0)}, {AutoArchiveMonths: ageOpt(2)}, {AutoArchiveMonths: ageOpt(24)},
	} {
		_, err := e.svc.UpdateTeam(context.Background(), e.org, e.chen, "ORB", in)
		e.mustInvalid(err)
	}
	e.settings(90, 6)
	e.exec(`DELETE FROM events`)
	e.settings(90, 6) // no change: no event
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'team.updated'`); n != 0 {
		t.Fatalf("a no-op PATCH wrote %d event(s)", n)
	}
	e.settings(-1, 0)
	var ev struct{ Payload json.RawMessage }
	if err := e.pool.QueryRow(context.Background(), `SELECT payload FROM events WHERE type = 'team.updated'`).Scan(&ev.Payload); err != nil {
		t.Fatal(err)
	}
	var pl map[string]any
	_ = json.Unmarshal(ev.Payload, &pl)
	if ch, _ := pl["changes"].([]any); len(ch) != 1 || ch[0] != "autoCloseDays" {
		t.Fatalf("payload %s: names the field only", ev.Payload)
	}
	if _, ok := pl["autoCloseDays"]; ok {
		t.Fatal("the payload holds the value")
	}
	if r := e.runAuto(); r.Teams != 1 { // archive still on
		t.Fatalf("%+v", r)
	}
	if typ, _ := e.stateType(old.ID); typ != "backlog" {
		t.Fatalf("closed with the close setting off: %s", typ)
	}
}

func (e *autoEnv) mustInvalid(err error) {
	e.t.Helper()
	he, ok := err.(*httpx.Error)
	if !ok || he.Code != httpx.CodeValidationFailed {
		e.t.Fatalf("error %v, want validation_failed", err)
	}
}

func TestAutomation_CloseBoundariesAndExclusions(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	boundary := e.mk("exactly 30 days", "Backlog")
	e.age(boundary.ID, 30*day)
	justYoung := e.mk("29 days", "Backlog")
	e.age(justYoung.ID, 29*day+23*time.Hour)
	todo := e.mk("todo", "Todo")
	e.age(todo.ID, 100*day)
	triage := e.mk("triage", "Triage")
	e.age(triage.ID, 100*day)
	started := e.mk("started", "In Progress")
	e.age(started.ID, 100*day)
	done := e.mk("done", "Done")
	e.age(done.ID, 100*day)
	commented := e.mk("old but a fresh comment", "Backlog")
	e.age(commented.ID, 100*day)
	if _, err := e.svc.CreateComment(context.Background(), e.org, e.chen, commented.ID.String(), tracker.CommentInput{Body: "still here"}); err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE comments SET created_at = $2 WHERE issue_id = $1`, commented.ID, autoNow.Add(-day))
	// An open sub-issue keeps its parent; the stale child itself is closed.
	parent := e.mk("parent", "Backlog")
	e.age(parent.ID, 100*day)
	child := e.mk("child", "Backlog")
	e.exec(`UPDATE issues SET parent_id = $2 WHERE id = $1`, child.ID, parent.ID)
	e.age(child.ID, 100*day)
	e.exec(`UPDATE issues SET updated_at = $2 WHERE id = $1`, parent.ID, autoNow.Add(-100*day))

	r := e.runAuto()
	// closed: boundary, todo, child. The parent waits for its child.
	if r.Closed != 3 {
		t.Fatalf("closed %d, want 3 (%+v)", r.Closed, r)
	}
	for _, c := range []struct {
		is   tracker.Issue
		want string
	}{{boundary, "canceled"}, {justYoung, "backlog"}, {todo, "canceled"}, {triage, "triage"}, {started, "started"},
		{done, "completed"}, {commented, "backlog"}, {parent, "backlog"}, {child, "canceled"}} {
		if typ, _ := e.stateType(c.is.ID); typ != c.want {
			t.Errorf("%q is %s, want %s", c.is.Title, typ, c.want)
		}
	}
	// The child is closed now, so the parent (stale, no open child) goes on the
	// next run. After that a run changes nothing: the job is idempotent.
	if r := e.runAuto(); r.Closed != 1 {
		t.Fatalf("the parent after its child closed: %+v", r)
	}
	if typ, _ := e.stateType(parent.ID); typ != "canceled" {
		t.Fatalf("the parent is %s", typ)
	}
	if r := e.runAuto(); r.Closed != 0 {
		t.Fatalf("a later run closed %d", r.Closed)
	}
}

func TestAutomation_CloseWritesTheRowsOfASystemMove(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	is := e.mk("stale", "Todo")
	e.age(is.ID, 60*day)
	var before int32
	_ = e.pool.QueryRow(context.Background(), `SELECT version FROM issues WHERE id = $1`, is.ID).Scan(&before)
	e.exec(`DELETE FROM events`)
	e.runAuto()
	var version int32
	var canceledAt *time.Time
	var stateName string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT i.version, i.canceled_at, s.name FROM issues i JOIN workflow_states s ON s.id = i.state_id WHERE i.id = $1`, is.ID).Scan(&version, &canceledAt, &stateName); err != nil {
		t.Fatal(err)
	}
	first, err := e.q.FirstStateOfType(context.Background(), dbq.FirstStateOfTypeParams{OrgID: e.org.ID, TeamID: e.team.ID, Type: "canceled"})
	if err != nil {
		t.Fatal(err)
	}
	if version != before+1 || canceledAt == nil || !canceledAt.Equal(autoNow) || stateName != first.Name {
		t.Fatalf("version %d (was %d), canceledAt %v, state %q (want %q)", version, before, canceledAt, stateName, first.Name)
	}
	var src string
	var actor *uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT source, actor_id FROM issue_state_changes WHERE issue_id = $1 ORDER BY created_at DESC LIMIT 1`, is.ID).Scan(&src, &actor); err != nil {
		t.Fatal(err)
	}
	if src != "system" || actor != nil {
		t.Fatalf("history row source %q actor %v", src, actor)
	}
	var typ string
	var actorID *uuid.UUID
	var raw []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT type, actor_id, payload FROM events WHERE entity_id = $1`, is.ID).Scan(&typ, &actorID, &raw); err != nil {
		t.Fatal(err)
	}
	if typ != events.IssueUpdated || actorID != nil {
		t.Fatalf("event %s actor %v", typ, actorID)
	}
	var pl map[string]any
	_ = json.Unmarshal(raw, &pl)
	if pl["reason"] != "auto_close" || pl["source"] != "system" {
		t.Fatalf("payload %s", raw)
	}
	if _, has := pl["title"]; has {
		t.Fatal("the payload holds the title")
	}
	if n := e.count(`SELECT count(*) FROM events WHERE entity_id = $1`, is.ID); n != 1 {
		t.Fatalf("%d events", n)
	}
}

func TestAutomation_CapPerRunAndNoCancelState(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	e.svc.SetMaxAutomationPerRun(2)
	for i := 0; i < 5; i++ {
		is := e.mk("stale", "Backlog")
		e.age(is.ID, 60*day)
	}
	for want, left := range []int{2, 2, 1, 0} {
		if r := e.runAuto(); r.Closed != left {
			t.Fatalf("run %d closed %d, want %d", want, r.Closed, left)
		}
	}
	// A team with no active canceled state is left alone.
	is := e.mk("stuck", "Backlog")
	e.age(is.ID, 60*day)
	e.exec(`UPDATE workflow_states SET archived_at = now() WHERE team_id = $1 AND type = 'canceled'`, e.team.ID)
	if r := e.runAuto(); r.Closed != 0 {
		t.Fatalf("%+v", r)
	}
}

func TestAutomation_ArchiveRules(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(0, 3)
	cutoff := autoNow.AddDate(0, -3, 0)
	ago := func(t time.Time) time.Duration { return autoNow.Sub(t) }
	old := e.mk("closed long ago", "Done")
	e.age(old.ID, ago(cutoff))
	young := e.mk("closed recently", "Done")
	e.age(young.ID, ago(cutoff)-time.Hour*24)
	young2 := e.mk("closed just inside", "Canceled")
	e.age(young2.ID, ago(cutoff)-time.Minute)
	open := e.mk("open and ancient", "Backlog")
	e.age(open.ID, 900*day)
	parent := e.mk("closed parent, open child", "Done")
	e.age(parent.ID, 400*day)
	openChild := e.mk("open child", "Todo")
	e.exec(`UPDATE issues SET parent_id = $2 WHERE id = $1`, openChild.ID, parent.ID)
	e.age(openChild.ID, 1*day)
	closedParent := e.mk("closed parent, closed child", "Done")
	e.age(closedParent.ID, 400*day)
	closedChild := e.mk("closed child", "Done")
	e.exec(`UPDATE issues SET parent_id = $2 WHERE id = $1`, closedChild.ID, closedParent.ID)
	e.age(closedChild.ID, 400*day)

	e.exec(`DELETE FROM events`)
	r := e.runAuto()
	for _, c := range []struct {
		is   tracker.Issue
		want bool
	}{{old, true}, {young, false}, {young2, false}, {open, false}, {parent, false}, {openChild, false}, {closedParent, true}, {closedChild, true}} {
		_, arch := e.stateType(c.is.ID)
		if (arch != nil) != c.want {
			t.Errorf("%q archived=%v, want %v", c.is.Title, arch != nil, c.want)
		}
	}
	if r.Archived != 3 {
		t.Fatalf("archived %d, want 3", r.Archived)
	}
	if r := e.runAuto(); r.Archived != 0 {
		t.Fatalf("second run archived %d", r.Archived)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND payload->>'reason' = 'auto_archive' AND actor_id IS NULL AND payload->'changes' = '["archivedAt"]'::jsonb`); n != 3 {
		t.Fatalf("%d archive events", n)
	}
	if n := e.count(`SELECT count(*) FROM issue_activity WHERE kind = 'archived' AND source = 'system' AND actor_id IS NULL`); n != 3 {
		t.Fatalf("%d archived timeline rows", n)
	}
	// The open child closes; the parent waits for the next run and then goes.
	e.exec(`UPDATE issues SET state_id = (SELECT id FROM workflow_states WHERE team_id = $2 AND name = 'Done'), completed_at = $3, updated_at = $3 WHERE id = $1`,
		openChild.ID, e.team.ID, autoNow.Add(-400*day))
	if r := e.runAuto(); r.Archived != 2 {
		t.Fatalf("parent and child after the child closed: %+v", r)
	}
}

func TestAutomation_RestoreStartsTheWaitAgainAndManualArchive(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(0, 1)
	is := e.mk("done", "Done")
	e.age(is.ID, 90*day)
	e.runAuto()
	if _, arch := e.stateType(is.ID); arch == nil {
		t.Fatal("not archived")
	}
	got, err := e.svc.SetIssueArchived(context.Background(), e.org, e.chen, is.Identifier, false)
	if err != nil || got.ArchivedAt != nil {
		t.Fatalf("restore: %v %v", err, got.ArchivedAt)
	}
	if r := e.runAuto(); r.Archived != 0 {
		t.Fatalf("a restored issue was archived again at once: %+v", r)
	}
	// A repeat is a no-op: no version bump, no event.
	before := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated'`)
	again, err := e.svc.SetIssueArchived(context.Background(), e.org, e.chen, is.Identifier, false)
	if err != nil || again.Version != got.Version || e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated'`) != before {
		t.Fatalf("repeat restore: %v", err)
	}
	// Manual archive: a closed issue only.
	open := e.mk("open", "Todo")
	_, err = e.svc.SetIssueArchived(context.Background(), e.org, e.chen, open.Identifier, true)
	e.mustInvalid(err)
	arch, err := e.svc.SetIssueArchived(context.Background(), e.org, e.chen, is.Identifier, true)
	if err != nil || arch.ArchivedAt == nil {
		t.Fatalf("archive: %v", err)
	}
	if n := e.count(`SELECT count(*) FROM issue_activity WHERE issue_id = $1 AND kind IN ('archived','unarchived') AND actor_id IS NOT NULL AND source = 'api'`, is.ID); n != 2 {
		t.Fatalf("%d manual timeline rows", n)
	}
}

func TestAutomation_OtherTeamsAndOrgsAreUntouched(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	// A second team in the same org with both settings off.
	if _, err := e.svc.CreateTeam(context.Background(), e.org, e.chen, tracker.TeamInput{Key: "OFF", Name: "Off"}); err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.CreateIssue(context.Background(), e.org, e.chen, tracker.CreateIssueInput{Team: "OFF", Title: "stale elsewhere", State: "Backlog"})
	if err != nil {
		t.Fatal(err)
	}
	e.age(other.ID, 500*day)
	mine := e.mk("stale here", "Backlog")
	e.age(mine.ID, 500*day)
	if r := e.runAuto(); r.Closed != 1 {
		t.Fatalf("%+v", r)
	}
	if typ, _ := e.stateType(other.ID); typ != "backlog" {
		t.Fatalf("a team with the setting off was changed: %s", typ)
	}
	// The job never changes a row of another org: the issue's org and its
	// state's org are the org of the team (the composite foreign keys).
	if n := e.count(`SELECT count(*) FROM issues i JOIN teams t ON t.id = i.team_id WHERE i.org_id <> t.org_id`); n != 0 {
		t.Fatalf("%d cross-org issues", n)
	}
}

func TestAutomation_RecentActivityAndOtherSignalsDecide(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	edited := e.mk("edited yesterday", "Backlog")
	e.age(edited.ID, 200*day)
	e.exec(`UPDATE issues SET updated_at = $2 WHERE id = $1`, edited.ID, autoNow.Add(-day))
	acted := e.mk("activity row yesterday", "Backlog")
	e.age(acted.ID, 200*day)
	e.exec(`INSERT INTO issue_activity (org_id, issue_id, kind, created_at) VALUES ($1, $2, 'title', $3)`, e.org.ID, acted.ID, autoNow.Add(-day))
	muted := e.mk("muted and subscribed", "Backlog")
	e.age(muted.ID, 200*day)
	e.exec(`INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'muted', 'manual')`, e.org.ID, muted.ID, e.chen.UserID)
	withMR := e.mk("open merge request", "Backlog")
	e.age(withMR.ID, 200*day)
	mergedMR := e.mk("merged merge request", "Backlog")
	e.age(mergedMR.ID, 200*day)
	for _, c := range []struct {
		id    uuid.UUID
		state string
	}{{withMR.ID, "opened"}, {mergedMR.ID, "merged"}} {
		tx, err := e.pool.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// The link's integration row is not the subject here: skip its foreign key for this insert.
		if _, err := tx.Exec(context.Background(), `SET LOCAL session_replication_role = replica`); err != nil {
			t.Skipf("cannot relax foreign keys: %v", err)
		}
		if _, err := tx.Exec(context.Background(), `INSERT INTO mr_links (org_id, issue_id, repo_key, number, url, state, integration_id) VALUES ($1, $2, 'r', 1, 'https://example.com/r/1', $3, uuidv7())`,
			e.org.ID, c.id, c.state); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	r := e.runAuto()
	if r.Closed != 2 {
		t.Fatalf("closed %d, want 2 (muted, merged MR)", r.Closed)
	}
	for _, c := range []struct {
		is   tracker.Issue
		want string
	}{{edited, "backlog"}, {acted, "backlog"}, {muted, "canceled"}, {withMR, "backlog"}, {mergedMR, "canceled"}} {
		if typ, _ := e.stateType(c.is.ID); typ != c.want {
			t.Errorf("%q is %s, want %s", c.is.Title, typ, c.want)
		}
	}
}

// LAUN-424: a file import that wrote an old updated date also set imported_at;
// the close job counts it as last activity, so the issue waits autoCloseDays
// from the import (injected clock), and an issue with no marker is unchanged.
func TestAutomation_ImportedAtCountsAsActivity(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	fresh := e.mk("imported yesterday", "Backlog")
	e.age(fresh.ID, 400*day)
	e.exec(`UPDATE issues SET imported_at = $2 WHERE id = $1`, fresh.ID, autoNow.Add(-day))
	edge := e.mk("imported 29 days ago", "Todo")
	e.age(edge.ID, 400*day)
	e.exec(`UPDATE issues SET imported_at = $2 WHERE id = $1`, edge.ID, autoNow.Add(-29*day))
	old := e.mk("imported 31 days ago", "Backlog")
	e.age(old.ID, 400*day)
	e.exec(`UPDATE issues SET imported_at = $2 WHERE id = $1`, old.ID, autoNow.Add(-31*day))
	plain := e.mk("never imported", "Backlog")
	e.age(plain.ID, 400*day)
	if r := e.runAuto(); r.Closed != 2 {
		t.Fatalf("closed %d, want 2 (31 days after import, no marker)", r.Closed)
	}
	for _, c := range []struct {
		is   tracker.Issue
		want string
	}{{fresh, "backlog"}, {edge, "unstarted"}, {old, "canceled"}, {plain, "canceled"}} {
		if typ, _ := e.stateType(c.is.ID); typ != c.want {
			t.Errorf("%q is %s, want %s", c.is.Title, typ, c.want)
		}
	}
}

func TestAutomation_TwoRunsAtOnceCloseOnce(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	var ids []uuid.UUID
	for i := 0; i < 6; i++ {
		is := e.mk("stale", "Backlog")
		e.age(is.ID, 60*day)
		ids = append(ids, is.ID)
	}
	var wg sync.WaitGroup
	closed := make([]int, 2)
	for i := range closed {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := e.svc.RunTeamAutomations(context.Background(), autoNow)
			if err != nil {
				t.Error(err)
			}
			closed[i] = r.Closed
		}()
	}
	wg.Wait()
	if closed[0]+closed[1] != 6 {
		t.Fatalf("two runs closed %v, want 6 in all", closed)
	}
	for _, id := range ids {
		if n := e.count(`SELECT count(*) FROM issue_state_changes WHERE issue_id = $1 AND source = 'system'`, id); n != 1 {
			t.Fatalf("issue %s has %d system moves", id, n)
		}
		if n := e.count(`SELECT count(*) FROM events WHERE entity_id = $1 AND payload->>'reason' = 'auto_close'`, id); n != 1 {
			t.Fatalf("issue %s has %d close events", id, n)
		}
	}
}
