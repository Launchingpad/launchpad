package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-256 (docs/internal/decisions-T93-move-issue-team.md): move an issue to
// another team; the old identifier keeps resolving.

func (e *env) moveIssue(token, ref string, body map[string]any, headers ...string) (tracker.MoveResult, resp) {
	e.t.Helper()
	r := e.do("POST", "/api/v1/orgs/orbit/issues/"+ref+"/move", token, body, headers...)
	var out tracker.MoveResult
	if r.status == http.StatusOK {
		r.json(e.t, &out)
	}
	return out, r
}

func (e *env) mvTeam(key string) {
	e.t.Helper()
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": key, "name": key + " team"}))
}

func (e *env) mvLabel(team, name string) uuid.UUID {
	e.t.Helper()
	body := map[string]any{"name": name, "color": "#aabbcc"}
	if team != "" {
		body["team"] = team
	}
	var l tracker.Label
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/labels", e.chen, body)).json(e.t, &l)
	return l.ID
}

func (e *env) getIssue(token, ref string) (tracker.Issue, resp) {
	e.t.Helper()
	r := e.do("GET", "/api/v1/orgs/orbit/issues/"+ref, token, nil)
	var is tracker.Issue
	if r.status == http.StatusOK {
		r.json(e.t, &is)
	}
	return is, r
}

type movedEvent struct {
	teams []uuid.UUID
	scope string
	pl    map[string]any
}

// movedEvents reads the issue.moved rows of one issue, oldest first.
func (e *env) movedEvents(issue uuid.UUID) []movedEvent {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(),
		`SELECT scope, team_ids, payload FROM events WHERE type = 'issue.moved' AND entity_id = $1 ORDER BY seq`, issue)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []movedEvent
	for rows.Next() {
		var m movedEvent
		var raw []byte
		if err := rows.Scan(&m.scope, &m.teams, &raw); err != nil {
			e.t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &m.pl); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, m)
	}
	return out
}

func TestMoveIssue_Basic(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	bug := e.mvLabel("", "mvbug") // org label: stays
	e.mvLabel("ORB", "orb-only")
	e.mvLabel("ORB", "shared") // a team label with a namesake in WEB
	web := e.mvLabel("WEB", "shared")

	is := e.createIssue(e.chen, map[string]any{"title": "move me", "state": "In Progress", "priority": 2,
		"labels": []string{"mvbug", "orb-only", "shared"}})
	orbID := is.Identifier
	other := e.createIssue(e.chen, map[string]any{"title": "other"})
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues/"+orbID+"/relations", e.chen,
		map[string]any{"type": "related", "issue": other.Identifier}))
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues/"+orbID+"/comments", e.chen, map[string]any{"body": "hello"}))
	child := e.createIssue(e.chen, map[string]any{"title": "child", "parent": orbID})

	res, r := e.moveIssue(e.chen, orbID, map[string]any{"team": "WEB"})
	if r.status != http.StatusOK {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	if !res.Moved || res.Issue.Identifier != "WEB-1" || res.FromIdentifier != orbID || res.Issue.Team.Key != "WEB" {
		t.Fatalf("result: %+v", res)
	}
	if res.Issue.State.Name != "In Progress" || res.Issue.Priority != 2 || res.Issue.Version != is.Version+1 {
		t.Errorf("state/priority/version: %+v", res.Issue)
	}
	// Labels: the org label stays, the namesake replaces the team label, the rest is dropped.
	var got []uuid.UUID
	for _, l := range res.Issue.Labels {
		got = append(got, l.ID)
	}
	if len(got) != 2 || !slices.Contains(got, bug) || !slices.Contains(got, web) {
		t.Errorf("labels %v, want bug %s and WEB shared %s", got, bug, web)
	}
	if len(res.Dropped.Labels) != 1 || res.Dropped.Labels[0].Name != "orb-only" || res.Dropped.Cycle != nil {
		t.Errorf("dropped: %+v", res.Dropped)
	}
	if res.Previous.TeamID == uuid.Nil || len(res.Previous.LabelIDs) != 3 {
		t.Errorf("previous: %+v", res.Previous)
	}

	// The old identifier resolves, the new one too, by id as well.
	for _, ref := range []string{orbID, "WEB-1", "web-1", is.ID.String()} {
		g, r := e.getIssue(e.chen, ref)
		if r.status != http.StatusOK || g.ID != is.ID || g.Identifier != "WEB-1" {
			t.Errorf("GET %s: %d %s", ref, r.status, r.body)
		}
	}
	// Comments, relations and the sub-issue stay.
	var comments page[tracker.Comment]
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+orbID+"/comments", e.chen, nil)).json(t, &comments)
	if len(comments.Items) != 1 {
		t.Errorf("comments: %d", len(comments.Items))
	}
	var rels tracker.Relations
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/WEB-1/relations", e.chen, nil)).json(t, &rels)
	if len(rels.Related) != 1 || rels.Related[0].Issue.Identifier != other.Identifier {
		t.Errorf("relations: %+v", rels)
	}
	ch, _ := e.getIssue(e.chen, child.Identifier)
	if ch.Parent == nil || ch.Parent.Identifier != "WEB-1" {
		t.Errorf("child parent: %+v", ch.Parent)
	}
	// The old identifier works as a reference in a body and a filter.
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "ORB", "title": "new child", "parent": orbID}))
	var listed page[tracker.Issue]
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues?parent="+orbID, e.chen, nil)).json(t, &listed)
	if len(listed.Items) != 2 {
		t.Errorf("children by old identifier: %d", len(listed.Items))
	}
	// Search shorthand: the old identifier sorts the issue first.
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues?query="+orbID, e.chen, nil)).json(t, &listed)
	if len(listed.Items) == 0 || listed.Items[0].ID != is.ID {
		t.Errorf("search %s: %v", orbID, identifiers(listed.Items))
	}
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues?query=%23"+orbID, e.chen, nil)).json(t, &listed)
	if len(listed.Items) == 0 || listed.Items[0].ID != is.ID {
		t.Errorf("search #%s: %v", orbID, identifiers(listed.Items))
	}
	// The new number is not in the old team any more: a new issue there gets a fresh one.
	fresh := e.createIssue(e.chen, map[string]any{"title": "fresh"})
	if fresh.Identifier == orbID {
		t.Errorf("the old number was reused by a new issue: %s", fresh.Identifier)
	}
	// Activity row and state history.
	acts := e.activity("/api/v1/orgs/orbit/issues/WEB-1/activity")
	var team *tracker.Activity
	for i := range acts.Items {
		if acts.Items[i].Kind == tracker.ActTeam {
			team = &acts.Items[i]
		}
	}
	if team == nil || string(team.From) == "null" || string(team.To) == "null" {
		t.Fatalf("no team activity row: %+v", acts.Items)
	}
	// Both events, one per team, ids and the identifier only.
	evs := e.movedEvents(is.ID)
	if len(evs) != 2 {
		t.Fatalf("events: %+v", evs)
	}
	out, in := evs[0], evs[1]
	if out.pl["direction"] != "out" || in.pl["direction"] != "in" || out.pl["identifier"] != orbID || in.pl["identifier"] != "WEB-1" {
		t.Errorf("payloads: %v %v", out.pl, in.pl)
	}
	if out.scope != events.ScopeKindAny || len(out.teams) != 1 || len(in.teams) != 1 || out.teams[0] == in.teams[0] {
		t.Errorf("scopes: %+v %+v", out, in)
	}
	for _, ev := range evs {
		for k := range ev.pl {
			if !slices.Contains([]string{"id", "identifier", "teamId", "version", "direction"}, k) {
				t.Errorf("payload key %q", k)
			}
		}
	}

	// A move back reuses the old number and the old identifier is the live one again.
	back, r := e.moveIssue(e.chen, "WEB-1", map[string]any{"team": "ORB"})
	if r.status != http.StatusOK || back.Issue.Identifier != orbID {
		t.Fatalf("back: %d %s", r.status, r.body)
	}
	g, r := e.getIssue(e.chen, "WEB-1") // the alias now
	if r.status != http.StatusOK || g.ID != is.ID || g.Identifier != orbID {
		t.Errorf("GET WEB-1 after the move back: %d %s", r.status, r.body)
	}
	var aliases int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM issue_aliases WHERE issue_id = $1`, is.ID).Scan(&aliases); err != nil || aliases != 1 {
		t.Errorf("aliases %d %v, want 1 (the WEB one)", aliases, err)
	}
}

func TestMoveIssue_StateMappingAndUndo(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	ctx := context.Background()
	// WEB has no "In Progress" (renamed) and no "Duplicate".
	if _, err := e.pool.Exec(ctx, `UPDATE workflow_states SET name = 'Doing' WHERE team_id = (SELECT id FROM teams WHERE key = 'WEB') AND name = 'In Progress'`); err != nil {
		t.Fatal(err)
	}
	a := e.createIssue(e.chen, map[string]any{"title": "a", "state": "In Progress"})
	b := e.createIssue(e.chen, map[string]any{"title": "b", "state": "Todo"})
	ra, r := e.moveIssue(e.chen, a.Identifier, map[string]any{"team": "WEB"})
	if r.status != http.StatusOK || ra.Issue.State.Name != "Doing" || ra.Issue.State.Type != "started" {
		t.Fatalf("a: %d %s", r.status, r.body)
	}
	if ra.Issue.StartedAt == nil {
		t.Errorf("startedAt lost")
	}
	rb, _ := e.moveIssue(e.chen, b.Identifier, map[string]any{"team": "WEB"})
	if rb.Issue.State.Name != "Todo" {
		t.Errorf("b state %q", rb.Issue.State.Name)
	}
	// A state override is a state of the target team.
	rc, r := e.moveIssue(e.chen, "WEB-2", map[string]any{"team": "ORB", "state": "Done"})
	if r.status != http.StatusOK || rc.Issue.State.Name != "Done" || rc.Issue.CompletedAt == nil {
		t.Fatalf("override: %d %s", r.status, r.body)
	}
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/WEB-1/move", e.chen, map[string]any{"team": "ORB", "state": ra.Issue.State.ID.String()}))

	// Undo with the response's previous: team, state, labels.
	lab := e.mvLabel("ORB", "keepme")
	c := e.createIssue(e.chen, map[string]any{"title": "c", "state": "In Progress", "labels": []string{"keepme"}})
	fwd, _ := e.moveIssue(e.chen, c.Identifier, map[string]any{"team": "WEB"})
	if len(fwd.Dropped.Labels) != 1 {
		t.Fatalf("dropped: %+v", fwd.Dropped)
	}
	undo, r := e.moveIssue(e.chen, fwd.Issue.Identifier, map[string]any{
		"team": fwd.Previous.TeamID.String(), "state": fwd.Previous.StateID.String(), "labels": fwd.Previous.LabelIDs,
	})
	if r.status != http.StatusOK || undo.Issue.Identifier != c.Identifier || undo.Issue.State.Name != "In Progress" ||
		len(undo.Issue.Labels) != 1 || undo.Issue.Labels[0].ID != lab {
		t.Fatalf("undo: %d %s", r.status, r.body)
	}
}

func TestMoveIssue_NoOpVersionArchivedAndErrors(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	before := e.countEvents("issue.moved")
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "ORB"})
	if r.status != http.StatusOK || res.Moved || res.Issue.Version != is.Version || e.countEvents("issue.moved") != before {
		t.Errorf("same team: %d %s", r.status, r.body)
	}
	// 400s: no team, unknown team, a stale version is 409.
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{}))
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "NOPE"}))
	e.must(http.StatusNotFound, e.do("POST", "/api/v1/orgs/orbit/issues/ORB-999/move", e.chen, map[string]any{"team": "WEB"}))
	r = e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB", "version": is.Version + 5})
	if r.status != http.StatusConflict {
		t.Errorf("stale version: %d %s", r.status, r.body)
	}
	// An archived issue and an archived team.
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET archived_at = now() WHERE id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	r = e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB"})
	if r.status != http.StatusConflict {
		t.Errorf("archived: %d %s", r.status, r.body)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET archived_at = NULL WHERE id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE teams SET archived_at = now() WHERE key = 'WEB'`); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB"}))
	// No auth, and a read token.
	e.must(http.StatusUnauthorized, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", "", map[string]any{"team": "WEB"}))
}

func TestMoveIssue_Idempotent(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	a, ra := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "WEB"}, "Idempotency-Key", "k-1")
	b, rb := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "WEB"}, "Idempotency-Key", "k-1")
	if ra.status != http.StatusOK || rb.status != http.StatusOK || !b.Moved || b.Issue.Identifier != a.Issue.Identifier {
		t.Fatalf("replay: %d %d %s", ra.status, rb.status, rb.body)
	}
	if n := e.countEvents("issue.moved"); n != 2 {
		t.Errorf("events %d, want 2", n)
	}
}

func TestMoveIssue_CrossOrg(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	other := e.newOrg("elsewhere", "ELS")
	oid := testdb.AddMember(t, e.pool, other, "otto", "admin")
	tok, _ := e.newToken(oid, tokenOpts{})
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	// Another org's issue is 404 by its path; our team in the other org's body is a 400.
	r := e.do("POST", "/api/v1/orgs/elsewhere/issues/"+is.Identifier+"/move", tok, map[string]any{"team": "ELS"})
	if r.status != http.StatusNotFound {
		t.Errorf("cross-org issue: %d %s", r.status, r.body)
	}
	els := e.do("POST", "/api/v1/orgs/elsewhere/issues", tok, map[string]any{"team": "ELS", "title": "e"})
	var eis tracker.Issue
	els.json(t, &eis)
	r = e.do("POST", "/api/v1/orgs/elsewhere/issues/"+eis.Identifier+"/move", tok, map[string]any{"team": "WEB"})
	if r.status != http.StatusBadRequest {
		t.Errorf("cross-org team: %d %s", r.status, r.body)
	}
	// An old identifier of an issue of another org does not resolve either.
	e.must(http.StatusOK, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB"}))
	if g := e.do("GET", "/api/v1/orgs/elsewhere/issues/"+is.Identifier, tok, nil); g.status != http.StatusNotFound {
		t.Errorf("old identifier across orgs: %d", g.status)
	}
}

func TestMoveIssue_TeamAccess(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	// rita sees ORB only. A move into HID is a 400 as a made-up team; moving the hidden issue is 404.
	is := e.createIssue(e.chen, map[string]any{"title": "mine"})
	r := e.do("POST", f.orgPath("/issues/"+is.Identifier+"/move"), f.restricted, map[string]any{"team": "HID"})
	if r.status != http.StatusBadRequest {
		t.Errorf("move into hidden team: %d %s", r.status, r.body)
	}
	r = e.do("POST", f.orgPath("/issues/"+f.hidden["issue"]+"/move"), f.restricted, map[string]any{"team": "ORB"})
	if r.status != http.StatusNotFound {
		t.Errorf("move hidden issue: %d %s", r.status, r.body)
	}
	if _, rr := e.getIssue(f.restricted, is.Identifier); rr.status != http.StatusOK {
		t.Fatalf("still visible: %d", rr.status)
	}

	// An admin moves ORB -> HID: rita loses the issue (404 by both identifiers), reads only the "out" event.
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "HID"})
	if r.status != http.StatusOK {
		t.Fatalf("admin move: %d %s", r.status, r.body)
	}
	for _, ref := range []string{is.Identifier, res.Issue.Identifier} {
		if _, rr := e.getIssue(f.restricted, ref); rr.status != http.StatusNotFound {
			t.Errorf("rita GET %s: %d", ref, rr.status)
		}
	}
	evs := e.movedEvents(is.ID)
	if len(evs) != 2 {
		t.Fatalf("events: %+v", evs)
	}
	for _, ev := range evs {
		if len(ev.teams) != 1 {
			t.Errorf("scope teams: %v", ev.teams)
		}
		switch ev.pl["direction"] {
		case "out":
			if ev.teams[0] != f.orbID || ev.pl["teamId"] != f.orbID.String() {
				t.Errorf("out event: %+v", ev)
			}
		case "in":
			if ev.teams[0] != f.hidID {
				t.Errorf("in event: %+v", ev)
			}
		}
	}
	if feed := e.eventsOfType(f.restricted, "issue.moved"); len(feed) != 1 {
		t.Errorf("rita reads %d issue.moved events, want 1 (out)", len(feed))
	}
	// Back to ORB by an admin: rita sees the issue again; the activity shows the
	// old hidden team as null and the new one.
	res2, _ := e.moveIssue(e.chen, res.Issue.Identifier, map[string]any{"team": "ORB"})
	if res2.Issue.Identifier != is.Identifier {
		t.Fatalf("back: %+v", res2.Issue.Identifier)
	}
	hid := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "from hidden"})
	moved, _ := e.moveIssue(e.chen, hid.Identifier, map[string]any{"team": "ORB"})
	var pg page[tracker.Activity]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+moved.Issue.Identifier+"/activity"), f.restricted, nil)).json(t, &pg)
	found := false
	for _, a := range pg.Items {
		if a.Kind == tracker.ActTeam {
			found = true
			if string(a.From) != "null" || string(a.To) == "null" {
				t.Errorf("team activity for rita: from %s to %s", a.From, a.To)
			}
		}
	}
	if !found {
		t.Errorf("no team activity row for rita: %+v", pg.Items)
	}
	// The old (HID) identifier of an issue rita can see resolves for her, as
	// it names the issue she can see; a hidden issue's does not.
	if _, rr := e.getIssue(f.restricted, hid.Identifier); rr.status != http.StatusOK {
		t.Errorf("old identifier of a now-visible issue: %d", rr.status)
	}
}

func TestMoveIssue_SubscribersWithoutAccessAreDropped(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	is := e.createIssue(e.chen, map[string]any{"title": "watched"})
	ctx := context.Background()
	for _, uid := range []uuid.UUID{f.restrictedID} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'subscribed', 'manual')`, e.orgID, is.ID, uid); err != nil {
			t.Fatal(err)
		}
	}
	var mona uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM users WHERE username = 'mona'`).Scan(&mona); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'subscribed', 'manual')`, e.orgID, is.ID, mona); err != nil {
		t.Fatal(err)
	}
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "HID"})
	if r.status != http.StatusOK || res.Dropped.Subscribers != 1 {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	var left []uuid.UUID
	rows, _ := e.pool.Query(ctx, `SELECT user_id FROM issue_subscriptions WHERE issue_id = $1`, is.ID)
	for rows.Next() {
		var u uuid.UUID
		_ = rows.Scan(&u)
		left = append(left, u)
	}
	rows.Close()
	if len(left) != 1 || left[0] != mona {
		t.Errorf("subscribers left: %v, want mona", left)
	}
}

func TestMoveIssue_CycleIsDropped(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	is := e.createIssue(e.chen, map[string]any{"title": "cycled"})
	ctx := context.Background()
	var team uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE key = 'ORB'`).Scan(&team); err != nil {
		t.Fatal(err)
	}
	var cyc uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at) VALUES ($1, $2, 1, now(), now() + interval '14 days') RETURNING id`, e.orgID, team).Scan(&cyc); err != nil {
		t.Fatalf("cycle: %v", err)
	}
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+is.Identifier, e.chen, map[string]any{"cycleId": cyc}))
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "WEB"})
	if r.status != http.StatusOK || res.Issue.CycleID != nil || res.Dropped.Cycle == nil || res.Dropped.Cycle.ID != cyc || res.Previous.CycleID == nil {
		t.Fatalf("cycle: %d %s", r.status, r.body)
	}
	// Undo names the cycle again.
	back, r := e.moveIssue(e.chen, res.Issue.Identifier, map[string]any{"team": "ORB", "cycleId": cyc})
	if r.status != http.StatusOK || back.Issue.CycleID == nil || *back.Issue.CycleID != cyc {
		t.Fatalf("undo cycle: %d %s", r.status, r.body)
	}
	// A cycle of another team is a 400.
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB", "cycleId": cyc}))
}

func TestMoveIssue_ConcurrentMovesGetDistinctNumbers(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	const n = 8
	var issues []tracker.Issue
	for i := 0; i < n; i++ {
		issues = append(issues, e.createIssue(e.chen, map[string]any{"title": "c"}))
	}
	var wg sync.WaitGroup
	for _, is := range issues {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// A create into WEB runs alongside the moves.
			_, _ = e.request("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "WEB", "title": "side"})
			_, _ = e.request("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB"})
		}()
	}
	wg.Wait()
	var dup int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM (SELECT team_id, number FROM issues GROUP BY 1, 2 HAVING count(*) > 1) d`).Scan(&dup); err != nil || dup != 0 {
		t.Fatalf("duplicate numbers %d %v", dup, err)
	}
	var moved int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM issues i JOIN teams t ON t.id = i.team_id WHERE t.key = 'WEB' AND i.title = 'c'`).Scan(&moved); err != nil || moved != n {
		t.Fatalf("moved %d %v, want %d", moved, err, n)
	}
}

func TestBulkMove(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	b := e.createIssue(e.chen, map[string]any{"title": "b"})
	w := e.createIssue(e.chen, map[string]any{"team": "WEB", "title": "already"})
	r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-move", e.chen, map[string]any{"issues": []string{a.Identifier, w.Identifier, "ORB-999", b.ID.String()}, "team": "WEB"})
	if r.status != http.StatusOK {
		t.Fatalf("bulk: %d %s", r.status, r.body)
	}
	var out tracker.BulkMoveResult
	r.json(t, &out)
	want := []string{tracker.BatchMoved, tracker.BatchUnchanged, tracker.BatchFailed, tracker.BatchMoved}
	for i, it := range out.Items {
		if it.Status != want[i] {
			t.Errorf("item %d: %+v", i, it)
		}
	}
	if out.Items[2].Code != "not_found" || out.Items[0].Result.Issue.Team.Key != "WEB" {
		t.Errorf("items: %+v", out.Items)
	}
	// Refused whole: no issues, an unknown team, too many.
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/bulk-move", e.chen, map[string]any{"issues": []string{}, "team": "WEB"}))
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/bulk-move", e.chen, map[string]any{"issues": []string{a.Identifier}, "team": "NOPE"}))
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/orbit/issues/bulk-move", e.chen, map[string]any{"issues": []string{a.Identifier}}))
}

// A merge or pull request that names the OLD identifier links the issue
// (decisions-T93 #25): the candidate query matches an alias.
func TestMoveIssue_GitCandidateByOldIdentifier(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	is := e.createIssue(e.chen, map[string]any{"title": "branchy"})
	e.must(http.StatusOK, e.do("POST", "/api/v1/orgs/orbit/issues/"+is.Identifier+"/move", e.chen, map[string]any{"team": "WEB"}))
	rows, err := e.q.FindIssuesByKeyNumber(context.Background(), dbq.FindIssuesByKeyNumberParams{OrgID: e.orgID, Keys: []string{"ORB"}, Numbers: []int32{is.Number}})
	if err != nil || len(rows) != 1 {
		t.Fatalf("%v %v", err, rows)
	}
	if rows[0].ID != is.ID || rows[0].TeamKey != "WEB" || rows[0].RefKey != "ORB" || rows[0].RefNumber != is.Number {
		t.Errorf("row: %+v", rows[0])
	}
}

// A pull request that names the OLD identifier links and moves the issue in
// its new team (decisions-T93 #25), and a close finds it by the old name.
func TestMoveIssue_GitHubPullRequestNamesOldIdentifier(t *testing.T) {
	g := newGHEnv(t, 0, 0, true, envOpts{})
	g.setup()
	g.mvTeam("WEB")
	a := g.createIssue(g.chen, map[string]any{"title": "moved then linked"})
	g.setState(a.Identifier, "Todo")
	res, r := g.moveIssue(g.chen, a.Identifier, map[string]any{"team": "WEB"})
	if r.status != http.StatusOK {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	out := g.ghSend("pr_opened.json", ghMut(a.Identifier, 1)) // names the OLD identifier
	if len(out.Linked) != 1 {
		t.Fatalf("outcome %+v, want the moved issue linked by its old identifier", out)
	}
	crs := g.changeRequests(res.Issue.Identifier)
	if len(crs) != 1 {
		t.Fatalf("change requests on %s: %+v", res.Issue.Identifier, crs)
	}
	var got tracker.Issue
	g.must(http.StatusOK, g.do("GET", "/api/v1/orgs/orbit/issues/"+res.Issue.Identifier, g.chen, nil)).json(t, &got)
	if got.Team.Key != "WEB" || got.State.Name != "In Review" {
		t.Errorf("after the PR: team %s state %s", got.Team.Key, got.State.Name)
	}
}

// LAUN-389: a bulk move clears the delegate that cannot see the target team, per issue.
func TestBulkMove_ClearsBlindDelegate(t *testing.T) {
	a := newAccessEnv(t)
	e := a.env
	a.set("claude", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}})
	x := e.createIssue(e.chen, map[string]any{"title": "x", "delegate": "claude"})
	y := e.createIssue(e.chen, map[string]any{"title": "y", "assignee": "chen"})
	e.must(http.StatusOK, e.do("POST", "/api/v1/orgs/orbit/issues/bulk-move", e.chen, map[string]any{"issues": []string{x.Identifier, y.Identifier}, "team": "HID"}))
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM issues WHERE id = $1 AND delegate_id IS NOT NULL`, x.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("delegate still set: %d %v", n, err)
	}
}
