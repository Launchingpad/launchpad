package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/tracker"
)

// LAUN-280 (decisions-T71): edit by the author, delete by the author or an
// org admin, editedAt, events with ids only.
func TestProjectUpdateEditDelete_Rules(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/updates"
	var mine, theirs tracker.ProjectUpdate
	e.must(201, e.do("POST", base, e.chen, map[string]any{"health": "on_track", "body": "first words"})).json(t, &mine)
	e.must(201, e.do("POST", base, e.claude, map[string]any{"health": "at_risk", "body": "agent words"})).json(t, &theirs)
	if mine.EditedAt != nil {
		t.Fatal("a new update is not edited")
	}

	// A no-op edit writes nothing and emits nothing.
	var got tracker.ProjectUpdate
	e.must(200, e.do("PATCH", base+"/"+mine.ID.String(), e.chen, map[string]any{"body": "first words"})).json(t, &got)
	if got.EditedAt != nil || e.eventCount("project_update.updated") != 0 {
		t.Fatalf("no-op edit: %+v", got)
	}
	// A real edit sets editedAt, keeps createdAt, emits ids and field names.
	e.must(200, e.do("PATCH", base+"/"+mine.ID.String(), e.chen, map[string]any{"health": "off_track", "body": "second secret words"})).json(t, &got)
	if got.EditedAt == nil || got.Health != "off_track" || got.Body != "second secret words" || !got.CreatedAt.Equal(mine.CreatedAt) {
		t.Fatalf("edit: %+v", got)
	}
	if !got.EditedHealthChanged {
		t.Fatal("a health change must set editedHealthChanged")
	}
	if e.eventCount("project_update.updated") != 1 {
		t.Fatal("event count")
	}
	if e.countRows(`SELECT count(*) FROM events WHERE type = 'project_update.updated' AND payload::text LIKE '%secret%'`) != 0 {
		t.Fatal("body leaked into the event")
	}
	if e.countRows(`SELECT count(*) FROM events WHERE type = 'project_update.updated' AND payload->'changes' = '["health","body"]'::jsonb`) != 1 {
		t.Fatal("changes not named")
	}

	// Validation.
	expectCode(t, e.do("PATCH", base+"/"+mine.ID.String(), e.chen, map[string]any{}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+mine.ID.String(), e.chen, map[string]any{"health": "great"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+mine.ID.String(), e.chen, map[string]any{"body": strings.Repeat("x", 50001)}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+uuid.NewString(), e.chen, map[string]any{"body": "x"}), 404, "not_found")

	// Only the author edits: even an org admin cannot edit another's words.
	expectCode(t, e.do("PATCH", base+"/"+theirs.ID.String(), e.chen, map[string]any{"body": "x"}), 403, "forbidden")
	expectCode(t, e.do("PATCH", base+"/"+mine.ID.String(), e.claude, map[string]any{"body": "x"}), 403, "forbidden")

	// A body-only edit sets editedAt but not editedHealthChanged.
	var bodyOnly tracker.ProjectUpdate
	e.must(200, e.do("PATCH", base+"/"+theirs.ID.String(), e.claude, map[string]any{"body": "agent edit"})).json(t, &bodyOnly)
	if bodyOnly.EditedAt == nil || bodyOnly.EditedHealthChanged {
		t.Fatalf("body-only edit: %+v", bodyOnly)
	}

	// A read-only token cannot edit or delete.
	n, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("PATCH", base+"/"+mine.ID.String(), n, map[string]any{"body": "x"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", base+"/"+mine.ID.String(), n, nil), 403, "insufficient_scope")

	// Delete: a non-author without the admin role is refused; the author may; an admin may.
	e.must(204, e.do("DELETE", base+"/"+mine.ID.String(), e.chen, nil))
	expectCode(t, e.do("GET", base+"/"+mine.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", base+"/"+mine.ID.String(), e.chen, nil), 404, "not_found")
	e.must(204, e.do("DELETE", base+"/"+theirs.ID.String(), e.claude, nil))
	if e.eventCount("project_update.deleted") != 2 {
		t.Fatal("delete events")
	}
	if e.countRows(`SELECT count(*) FROM events WHERE type = 'project_update.deleted' AND payload::text LIKE '%words%'`) != 0 {
		t.Fatal("body leaked into the delete event")
	}
}

// An org admin deletes another member's update; its reactions go with it.
func TestProjectUpdateEditDelete_AdminDeletesAndReactionsGo(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/updates"
	var u tracker.ProjectUpdate
	e.must(201, e.do("POST", base, e.claude, map[string]any{"health": "on_track"})).json(t, &u)
	e.must(200, e.do("POST", base+"/"+u.ID.String()+"/reactions", e.chen, map[string]any{"emoji": thumbs}))
	if e.countRows(`SELECT count(*) FROM reactions WHERE project_update_id = $1`, u.ID) != 1 {
		t.Fatal("reaction missing")
	}
	e.must(204, e.do("DELETE", base+"/"+u.ID.String(), e.chen, nil))
	if e.countRows(`SELECT count(*) FROM reactions WHERE project_update_id = $1`, u.ID) != 0 {
		t.Fatal("reaction outlived the update")
	}
}

func TestProjectUpdateEditDelete_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	op := e.createProject(tok, map[string]any{"name": "orbit"})
	var ou tracker.ProjectUpdate
	e.must(201, e.do("POST", O+"/projects/"+op.ID.String()+"/updates", tok, map[string]any{"health": "on_track", "body": "secret"})).json(t, &ou)
	A := "/api/v1/orgs/acme"
	var ap tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "acme"})).json(t, &ap)
	for _, proj := range []string{op.ID.String(), ap.ID.String()} {
		path := A + "/projects/" + proj + "/updates/" + ou.ID.String()
		expectCode(t, e.do("PATCH", path, tok, map[string]any{"body": "x"}), 404, "not_found")
		expectCode(t, e.do("DELETE", path, tok, nil), 404, "not_found")
	}
	if e.countRows(`SELECT count(*) FROM project_updates WHERE id = $1 AND edited_at IS NULL`, ou.ID) != 1 {
		t.Fatal("the orbit update changed")
	}
}

// A restricted member cannot edit or delete an update of a hidden project (404),
// and the new events carry the hidden team's scope.
func TestProjectUpdateEditDelete_HiddenTeam(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	base := "/projects/" + f.hidden["project"] + "/updates/" + f.hidden["update"]
	expectCode(t, e.do("PATCH", f.orgPath(base), f.restricted, map[string]any{"body": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", f.orgPath(base), f.restricted, nil), 404, "not_found")
	e.must(200, e.do("PATCH", f.orgPath(base), e.chen, map[string]any{"body": "edited"}))
	e.must(204, e.do("DELETE", f.orgPath(base), e.chen, nil))
	seen := map[string]int{}
	for _, r := range f.eventRows() {
		if r.typ != events.ProjectUpdateEdited && r.typ != events.ProjectUpdateDeleted {
			continue
		}
		seen[r.typ]++
		if r.scope != events.ScopeKindAny || r.visibleTo(f.orbID) {
			t.Errorf("event %d %s scope %s %v is visible to the restricted member", r.seq, r.typ, r.scope, r.teams)
		}
	}
	if seen[events.ProjectUpdateEdited] != 1 || seen[events.ProjectUpdateDeleted] != 1 {
		t.Fatalf("events %v", seen)
	}
}

// LAUN-280 #6/#7: the overdue flag and the staleUpdates filter.
func TestProjectUpdateOverdue_FlagAndFilter(t *testing.T) {
	e := newEnv(t)
	sched := map[string]any{"frequency": "weekly", "weekday": 1, "hour": 9}
	scheduled := e.createProject(e.chen, map[string]any{"name": "Scheduled"})
	plain := e.createProject(e.chen, map[string]any{"name": "Plain"})
	e.must(200, e.do("PATCH", O+"/projects/"+scheduled.ID.String(), e.chen, map[string]any{"updateSchedule": sched}))
	read := func(path string) []tracker.Project {
		var pg page[tracker.Project]
		e.must(200, e.do("GET", path, e.chen, nil)).json(t, &pg)
		return pg.Items
	}
	// No update was ever posted: the scheduled project is overdue, the plain one never.
	var one tracker.Project
	e.must(200, e.do("GET", O+"/projects/"+scheduled.ID.String(), e.chen, nil)).json(t, &one)
	if !one.UpdateOverdue {
		t.Fatal("scheduled project with no update must be overdue")
	}
	items := read(O + "/projects?staleUpdates=true")
	if len(items) != 1 || items[0].ID != scheduled.ID {
		t.Fatalf("stale filter: %+v", items)
	}
	for _, p := range read(O + "/projects") {
		if p.ID == plain.ID && p.UpdateOverdue {
			t.Fatal("a project with no schedule is never overdue")
		}
	}
	// An update now clears it.
	e.must(201, e.do("POST", O+"/projects/"+scheduled.ID.String()+"/updates", e.chen, map[string]any{"health": "on_track"}))
	if items := read(O + "/projects?staleUpdates=true"); len(items) != 0 {
		t.Fatalf("after an update: %+v", items)
	}
	expectCode(t, e.do("GET", O+"/projects?staleUpdates=maybe", e.chen, nil), 400, "validation_failed")
}

// The overdue boundary with a real past update: the previous due time of a
// weekly schedule is 7 to 14 days ago, so an update 20 days ago is before it
// and one 3 days ago is after it.
func TestProjectUpdateOverdue_PastUpdateBoundary(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	e.must(200, e.do("PATCH", O+"/projects/"+p.ID.String(), e.chen, map[string]any{"updateSchedule": map[string]any{"frequency": "weekly", "weekday": 3, "hour": 9}}))
	var u tracker.ProjectUpdate
	e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", e.chen, map[string]any{"health": "on_track"})).json(t, &u)
	overdue := func() bool {
		var one tracker.Project
		e.must(200, e.do("GET", O+"/projects/"+p.ID.String(), e.chen, nil)).json(t, &one)
		return one.UpdateOverdue
	}
	set := func(interval string) {
		if _, err := e.pool.Exec(context.Background(), `UPDATE project_updates SET created_at = now() - $1::interval WHERE id = $2`, interval, u.ID); err != nil {
			t.Fatal(err)
		}
	}
	set("20 days")
	if !overdue() {
		t.Fatal("an update 20 days ago must leave the project overdue")
	}
	set("3 days")
	if overdue() {
		t.Fatal("an update 3 days ago must clear the overdue flag")
	}
}

// The staleUpdates scan is bounded: with the budget spent the page holds what
// was kept and a cursor from the last scanned project; the next call goes on.
func TestProjectUpdateOverdue_StaleScanBudgetAndCursor(t *testing.T) {
	e := newEnv(t)
	ids := make([]uuid.UUID, 6)
	for i := range ids {
		ids[i] = e.createProject(e.chen, map[string]any{"name": fmt.Sprintf("P%d", i)}).ID
		// p0 is the newest in the list order (updated_at desc).
		if _, err := e.pool.Exec(context.Background(), `UPDATE projects SET updated_at = now() - $1::interval WHERE id = $2`, fmt.Sprintf("%d minutes", i+1), ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	stale := func(idx ...int) {
		if _, err := e.pool.Exec(context.Background(), `UPDATE projects SET update_frequency = 'none' WHERE org_id = $1`, e.orgID); err != nil {
			t.Fatal(err)
		}
		for _, i := range idx {
			if _, err := e.pool.Exec(context.Background(), `UPDATE projects SET update_frequency = 'weekly', update_weekday = 1, update_hour = 9 WHERE id = $1`, ids[i]); err != nil {
				t.Fatal(err)
			}
		}
	}
	list := func(cursor string) page[tracker.Project] {
		var pg page[tracker.Project]
		path := O + "/projects?staleUpdates=true&limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		e.must(200, e.do("GET", path, e.chen, nil)).json(t, &pg)
		return pg
	}
	names := func(pg page[tracker.Project]) string {
		var out []string
		for _, p := range pg.Items {
			out = append(out, p.Name)
		}
		return strings.Join(out, ",")
	}

	// The stale ones are on the last page: found in one request within the budget.
	stale(4, 5)
	if pg := list(""); names(pg) != "P4,P5" || pg.NextCursor != nil {
		t.Fatalf("stale on page 3: %q %v", names(pg), pg.NextCursor)
	}
	// A page that needs more than Limit stale items: cursor after the last kept one, then the rest.
	stale(1, 3, 5)
	pg := list("")
	if names(pg) != "P1,P3" || pg.NextCursor == nil {
		t.Fatalf("filled page: %q %v", names(pg), pg.NextCursor)
	}
	if pg = list(*pg.NextCursor); names(pg) != "P5" || pg.NextCursor != nil {
		t.Fatalf("second page: %q %v", names(pg), pg.NextCursor)
	}
	// A budget of two batches (4 projects) on stale projects that are further down:
	// empty items with a cursor from the last scanned project; the next call goes on.
	old := tracker.StaleScanBatches
	tracker.StaleScanBatches = 2
	defer func() { tracker.StaleScanBatches = old }()
	stale(4, 5)
	pg = list("")
	if len(pg.Items) != 0 || pg.NextCursor == nil {
		t.Fatalf("budget spent: %q %v", names(pg), pg.NextCursor)
	}
	if pg = list(*pg.NextCursor); names(pg) != "P4,P5" || pg.NextCursor != nil {
		t.Fatalf("after the budget: %q %v", names(pg), pg.NextCursor)
	}
	// No stale project: empty and no cursor at the real end.
	tracker.StaleScanBatches = 10
	stale()
	if pg = list(""); len(pg.Items) != 0 || pg.NextCursor != nil {
		t.Fatalf("no stale: %q %v", names(pg), pg.NextCursor)
	}
}
