package api

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-408 (docs/internal/decisions-T134-workflow-states.md): create, edit, reorder and delete workflow states.

func (e *env) wsList(base string, token string, q string) []tracker.WorkflowState {
	e.t.Helper()
	var p page[tracker.WorkflowState]
	e.must(200, e.do("GET", base+"/states"+q, token, nil)).json(e.t, &p)
	return p.Items
}

func wsFind(items []tracker.WorkflowState, name string) tracker.WorkflowState {
	for _, s := range items {
		if s.Name == name {
			return s
		}
	}
	return tracker.WorkflowState{}
}

func TestWorkflowStates_CRUD(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	// Admin scope only (an agent token with write scope is refused; no write route is open to a member).
	expectCode(t, e.do("POST", base+"/states", e.claude, map[string]any{"name": "X", "type": "started"}), 403, "insufficient_scope")

	before := e.eventCount("team.updated")
	var created tracker.WorkflowState
	e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "QA", "type": "started", "color": "#ABCDEF", "description": "in QA"})).json(t, &created)
	if created.Type != "started" || created.Color != "#abcdef" || created.Description != "in QA" {
		t.Fatalf("created %+v", created)
	}
	if e.eventCount("team.updated") != before+1 {
		t.Fatal("want one team.updated")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload->'changes' ? 'workflowStates'`); n != 1 {
		t.Fatalf("workflowStates events = %d", n)
	}
	// It sits after the last started state and before Done.
	items := e.wsList(base, e.chen, "")
	var names []string
	for _, s := range items {
		names = append(names, s.Name)
	}
	qa, done, testing_ := wsFind(items, "QA"), wsFind(items, "Done"), wsFind(items, "In Testing")
	if !(testing_.Position < qa.Position && qa.Position < done.Position) {
		t.Fatalf("order %v positions %v %v %v", names, testing_.Position, qa.Position, done.Position)
	}

	// Refusals.
	expectCode(t, e.do("POST", base+"/states", e.chen, map[string]any{"name": "qa", "type": "started"}), 409, "conflict")
	expectCode(t, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Z", "type": "nope"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base+"/states", e.chen, map[string]any{"name": "", "type": "started"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Z", "type": "started", "color": "red"}), 400, "validation_failed")

	// Edit; a no-op writes nothing.
	sURL := base + "/states/" + created.ID.String()
	var upd tracker.WorkflowState
	e.must(200, e.do("PATCH", sURL, e.chen, map[string]any{"name": "Quality", "color": "#112233"})).json(t, &upd)
	if upd.Name != "Quality" || upd.Color != "#112233" || upd.Type != "started" {
		t.Fatalf("updated %+v", upd)
	}
	n := e.eventCount("team.updated")
	e.must(200, e.do("PATCH", sURL, e.chen, map[string]any{"name": "Quality"}))
	if e.eventCount("team.updated") != n {
		t.Fatal("event for a no-op")
	}
	expectCode(t, e.do("PATCH", sURL, e.chen, map[string]any{"name": "Done"}), 409, "conflict")
	expectCode(t, e.do("PATCH", sURL, e.chen, map[string]any{"type": "completed"}), 400, "bad_request")

	// Archive hides it from the default list; restore brings it back.
	e.must(200, e.do("PATCH", sURL, e.chen, map[string]any{"archived": true}))
	if wsFind(e.wsList(base, e.chen, ""), "Quality").ID != uuid.Nil {
		t.Fatal("archived state listed")
	}
	if a := wsFind(e.wsList(base, e.chen, "?includeArchived=true"), "Quality"); a.ArchivedAt == nil {
		t.Fatalf("archived state %+v", a)
	}
	e.must(200, e.do("PATCH", sURL, e.chen, map[string]any{"archived": false}))
	if wsFind(e.wsList(base, e.chen, ""), "Quality").ID == uuid.Nil {
		t.Fatal("restored state not listed")
	}

	// Delete an unused state with no history.
	e.must(204, e.do("DELETE", sURL, e.chen, nil))
	expectCode(t, e.do("DELETE", sURL, e.chen, nil), 404, "not_found")
}

func TestWorkflowStates_DeleteRules(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	items := e.wsList(base, e.chen, "")
	// Last active state of a type.
	expectCode(t, e.do("DELETE", base+"/states/"+wsFind(items, "Done").ID.String(), e.chen, nil), 409, "state_last_of_type")
	expectCode(t, e.do("PATCH", base+"/states/"+wsFind(items, "Done").ID.String(), e.chen, map[string]any{"archived": true}), 409, "state_last_of_type")
	// The default state (Backlog) and the git anchors on archive.
	expectCode(t, e.do("DELETE", base+"/states/"+wsFind(items, "Backlog").ID.String(), e.chen, nil), 409, "state_in_use")
	expectCode(t, e.do("PATCH", base+"/states/"+wsFind(items, "In Review").ID.String(), e.chen, map[string]any{"archived": true}), 409, "state_in_use")

	// A state with an issue; then, once the issue is gone, a state with history.
	todo := wsFind(items, "In Progress")
	// Done is the only completed state; make a second started state so In Progress is not the last of its type.
	var extra tracker.WorkflowState
	e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Extra", "type": "started"})).json(t, &extra)
	is := e.createIssue(e.chen, map[string]any{"title": "in progress", "state": todo.ID.String()})
	expectCode(t, e.do("DELETE", base+"/states/"+todo.ID.String(), e.chen, nil), 409, "state_in_use")
	expectCode(t, e.do("PATCH", base+"/states/"+todo.ID.String(), e.chen, map[string]any{"archived": true}), 409, "state_in_use")
	// Move the issue away: the state is now in the history, so a delete is refused but an archive works.
	e.must(200, e.do("PATCH", O+"/issues/"+is.Identifier, e.chen, map[string]any{"state": extra.ID.String()}))
	expectCode(t, e.do("DELETE", base+"/states/"+todo.ID.String(), e.chen, nil), 409, "state_in_use")
	e.must(200, e.do("PATCH", base+"/states/"+todo.ID.String(), e.chen, map[string]any{"archived": true}))

	// A release stage and a git rule block a delete.
	e.exec(`INSERT INTO release_stages (org_id, team_id, name, position, target_state_id) SELECT org_id, team_id, 'S', 0, id FROM workflow_states WHERE id = $1`, extra.ID)
	expectCode(t, e.do("DELETE", base+"/states/"+extra.ID.String(), e.chen, nil), 409, "state_in_use")
}

func TestWorkflowStates_Reorder(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	items := e.wsList(base, e.chen, "")
	ids := func(it []tracker.WorkflowState) []uuid.UUID {
		var out []uuid.UUID
		for _, s := range it {
			out = append(out, s.ID)
		}
		return out
	}
	cur := ids(items)
	// The same order again changes nothing and emits nothing.
	e.must(200, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": cur}))
	before := e.eventCount("team.updated")
	e.must(200, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": cur}))
	if e.eventCount("team.updated") != before {
		t.Fatal("event for an unchanged order")
	}
	// Swap the three started states (In Progress, In Review, In Testing).
	a, b := wsFind(items, "In Progress").ID, wsFind(items, "In Testing").ID
	next := append([]uuid.UUID{}, cur...)
	for i, id := range next {
		if id == a {
			next[i] = b
		} else if id == b {
			next[i] = a
		}
	}
	var out page[tracker.WorkflowState]
	e.must(200, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": next})).json(t, &out)
	got := ids(out.Items)
	for i := range next {
		if got[i] != next[i] {
			t.Fatalf("order %v want %v", got, next)
		}
	}
	if e.eventCount("team.updated") != before+1 {
		t.Fatalf("events = %d, want %d", e.eventCount("team.updated"), before+1)
	}
	// Refusals: a missing id, a repeat, a foreign id, a type out of order.
	expectCode(t, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": next[1:]}), 400, "validation_failed")
	expectCode(t, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": append(append([]uuid.UUID{}, next[1:]...), next[1])}), 400, "validation_failed")
	other := e.mkTeam("OTH")
	os := e.wsList(O+"/teams/"+other.Key, e.chen, "")
	expectCode(t, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": append(append([]uuid.UUID{}, next[1:]...), os[0].ID)}), 400, "validation_failed")
	rev := []uuid.UUID{}
	for i := len(next) - 1; i >= 0; i-- {
		rev = append(rev, next[i])
	}
	expectCode(t, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": rev}), 400, "validation_failed")
}

func TestWorkflowStates_CrossOrg(t *testing.T) {
	e := newEnv(t)
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, e.user("chen").ID, "admin")
	tok, _ := e.newToken(e.user("chen").ID, tokenOpts{})
	const A = "/api/v1/orgs/acme"
	mine := e.wsList(O+"/teams/ORB", e.chen, "")
	theirs := e.wsList(A+"/teams/ACM", tok, "")
	// Another org's team in the path is 404, whatever the member's role in the other org.
	expectCode(t, e.do("POST", A+"/teams/ORB/states", tok, map[string]any{"name": "X", "type": "started"}), 404, "not_found")
	expectCode(t, e.do("PATCH", A+"/teams/ORB/states/"+mine[0].ID.String(), tok, map[string]any{"name": "X"}), 404, "not_found")
	expectCode(t, e.do("DELETE", A+"/teams/ORB/states/"+mine[0].ID.String(), tok, nil), 404, "not_found")
	// Another org's (or another team's) state under my team is 404.
	expectCode(t, e.do("PATCH", O+"/teams/ORB/states/"+theirs[0].ID.String(), e.chen, map[string]any{"name": "X"}), 404, "not_found")
	expectCode(t, e.do("DELETE", O+"/teams/ORB/states/"+theirs[0].ID.String(), e.chen, nil), 404, "not_found")
	other := e.mkTeam("OTH")
	os := e.wsList(O+"/teams/"+other.Key, e.chen, "")
	expectCode(t, e.do("PATCH", O+"/teams/ORB/states/"+os[0].ID.String(), e.chen, map[string]any{"name": "X"}), 404, "not_found")
	// Another org's state ids in a reorder body are 400.
	ids := []uuid.UUID{}
	for _, s := range mine {
		ids = append(ids, s.ID)
	}
	ids[0] = theirs[0].ID
	expectCode(t, e.do("PUT", O+"/teams/ORB/states/order", e.chen, map[string]any{"ids": ids}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM workflow_states WHERE name = 'X'`); n != 0 {
		t.Fatal("a refused write changed a state")
	}
}

// An issue write that sets a state holds it FOR KEY SHARE; an archive that commits while the write waits makes the
// write a 400 and leaves the issue where it was (decisions-T134 #6).
func TestWorkflowStates_ArchiveRaceWithIssueWrite(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	for _, kind := range []string{"update", "create"} {
		var st tracker.WorkflowState
		e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Race " + kind, "type": "started"})).json(t, &st)
		is := e.createIssue(e.chen, map[string]any{"title": "racer " + kind})
		ctx := context.Background()
		// The admin's archive: the state row locked FOR UPDATE, the archive not yet committed.
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT id FROM workflow_states WHERE id = $1 FOR UPDATE`, st.ID); err != nil {
			t.Fatal(err)
		}
		done := make(chan resp, 1)
		go func() {
			if kind == "update" {
				done <- e.do("PATCH", O+"/issues/"+is.Identifier, e.chen, map[string]any{"state": st.ID.String()})
			} else {
				done <- e.do("POST", O+"/issues", e.chen, map[string]any{"team": "ORB", "title": "created in " + kind, "state": st.ID.String()})
			}
		}()
		// Wait until the write is blocked on the row lock (no sleep longer than a poll).
		deadline := time.Now().Add(2 * time.Minute)
		for e.count(`SELECT count(*) FROM pg_stat_activity WHERE wait_event_type = 'Lock' AND query ILIKE '%workflow_states%FOR KEY SHARE%'`) == 0 {
			if time.Now().After(deadline) {
				t.Fatal("the issue write never waited on the state lock")
			}
			select {
			case r := <-done:
				t.Fatalf("the write finished while the state was locked: %d", r.status)
			case <-time.After(10 * time.Millisecond):
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE workflow_states SET archived_at = now() WHERE id = $1`, st.ID); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		r := <-done
		expectCode(t, r, 400, "validation_failed")
		if n := e.countRows(`SELECT count(*) FROM issues WHERE state_id = $1`, st.ID); n != 0 {
			t.Fatalf("%s: %d issue(s) in the archived state", kind, n)
		}
	}
}

func TestWorkflowStates_CommaAndTriage(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	expectCode(t, e.do("POST", base+"/states", e.chen, map[string]any{"name": "a,b", "type": "started"}), 400, "validation_failed")
	var st tracker.WorkflowState
	e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Fine", "type": "started"})).json(t, &st)
	expectCode(t, e.do("PATCH", base+"/states/"+st.ID.String(), e.chen, map[string]any{"name": "x,y"}), 400, "validation_failed")

	// Triage on needs an active Triage state.
	e.must(200, e.do("PUT", base+"/triage", e.chen, map[string]any{"enabled": false}))
	items := e.wsList(base, e.chen, "")
	tri := wsFind(items, "Triage")
	e.must(200, e.do("PATCH", base+"/states/"+tri.ID.String(), e.chen, map[string]any{"archived": true}))
	expectCode(t, e.do("PUT", base+"/triage", e.chen, map[string]any{"enabled": true}), 400, "validation_failed")
	e.must(200, e.do("PATCH", base+"/states/"+tri.ID.String(), e.chen, map[string]any{"archived": false}))
	e.must(200, e.do("PUT", base+"/triage", e.chen, map[string]any{"enabled": true}))
	// With Triage on, its last active state cannot go.
	expectCode(t, e.do("PATCH", base+"/states/"+tri.ID.String(), e.chen, map[string]any{"archived": true}), 409, "state_last_of_type")
}

// A restored state goes to the end of its type group, not back to its stale position.
func TestWorkflowStates_RestoreKeepsTypeGroups(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	var qa tracker.WorkflowState
	e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "In QA", "type": "started"})).json(t, &qa)
	e.must(200, e.do("PATCH", base+"/states/"+qa.ID.String(), e.chen, map[string]any{"archived": true}))
	// Archive another started state (no issues in it) and renumber the rest 0..n: the later states move up, so the
	// stale position of In QA would now sit after Done.
	prog := wsFind(e.wsList(base, e.chen, ""), "In Progress")
	e.must(200, e.do("PATCH", base+"/states/"+prog.ID.String(), e.chen, map[string]any{"archived": true}))
	var ids []uuid.UUID
	for _, s := range e.wsList(base, e.chen, "") {
		ids = append(ids, s.ID)
	}
	e.must(200, e.do("PUT", base+"/states/order", e.chen, map[string]any{"ids": ids}))
	e.must(200, e.do("PATCH", base+"/states/"+qa.ID.String(), e.chen, map[string]any{"archived": false}))
	rank := map[string]int{"triage": 0, "backlog": 1, "unstarted": 2, "started": 3, "completed": 4, "canceled": 5}
	items := e.wsList(base, e.chen, "")
	last, lastStarted := -1, ""
	for _, s := range items {
		if rank[s.Type] < last {
			t.Fatalf("types not grouped at %q: %+v", s.Name, items)
		}
		last = rank[s.Type]
		if s.Type == "started" {
			lastStarted = s.Name
		}
	}
	if lastStarted != "In QA" {
		t.Fatalf("restored state is not last of its type: %q", lastStarted)
	}
}

// A name that already has a comma (imported) stays editable; a rename to another comma name is refused.
func TestWorkflowStates_ExistingCommaNameStays(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	var st tracker.WorkflowState
	e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Plain", "type": "started"})).json(t, &st)
	e.exec(`UPDATE workflow_states SET name = 'Ready, to ship' WHERE id = $1`, st.ID)
	var out tracker.WorkflowState
	e.must(200, e.do("PATCH", base+"/states/"+st.ID.String(), e.chen, map[string]any{"name": "Ready, to ship", "color": "#abc123"})).json(t, &out)
	if out.Name != "Ready, to ship" || out.Color != "#abc123" {
		t.Fatalf("updated %+v", out)
	}
	expectCode(t, e.do("PATCH", base+"/states/"+st.ID.String(), e.chen, map[string]any{"name": "Other, name"}), 400, "validation_failed")
}

// A state admin write takes the team's rank lock first (the order of every issue writer), so it waits for a held
// rank lock and never holds a state row while an issue cascade needs one.
func TestWorkflowStates_TakesRankLockFirst(t *testing.T) {
	e := newEnv(t)
	base := O + "/teams/ORB"
	var st tracker.WorkflowState
	e.must(201, e.do("POST", base+"/states", e.chen, map[string]any{"name": "Ranked", "type": "started"})).json(t, &st)
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// The key of rankLock in internal/tracker/rank.go.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:issue-rank:' || id::text, 0)) FROM teams WHERE org_id = $1 AND key = 'ORB'`, e.orgID); err != nil {
		t.Fatal(err)
	}
	done := make(chan resp, 1)
	go func() {
		done <- e.do("PATCH", base+"/states/"+st.ID.String(), e.chen, map[string]any{"name": "Ranked 2"})
	}()
	deadline := time.Now().Add(2 * time.Minute)
	for e.count(`SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a ON a.pid = l.pid WHERE l.locktype = 'advisory' AND NOT l.granted AND a.query ILIKE '%issue-rank%'`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the state write never waited on the rank lock")
		}
		select {
		case r := <-done:
			t.Fatalf("the write finished while the rank lock was held: %d", r.status)
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.status != 200 {
		t.Fatalf("status %d", r.status)
	}
}
