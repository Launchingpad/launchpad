package api

import (
	"testing"

	"devops/internal/tracker"
)

// LAUN-406 (docs/internal/decisions-T134-issue-label-edit.md): rename,
// recolour and delete an issue label.

func TestLabels_UpdateAndDelete(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "WEB", "name": "Web"}))
	org := e.mkLabel(e.chen, map[string]any{"name": "Triage-me"})
	team := e.mkLabel(e.chen, map[string]any{"name": "Flaky", "team": "ORB"})
	e.mkLabel(e.chen, map[string]any{"name": "Taken", "team": "ORB"})
	e.mkLabel(e.chen, map[string]any{"name": "Flaky", "team": "WEB"}) // same name, other team: allowed
	iss := e.createIssue(e.chen, map[string]any{"title": "a", "labels": []string{"Flaky", "Triage-me"}})
	op := O + "/labels/" + org.ID.String()
	tp := O + "/labels/" + team.ID.String()

	// Scope: admin only (an agent with write scope and a read token are 403).
	expectCode(t, e.do("PATCH", tp, e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", tp, e.claude, nil), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", O+"/labels/not-a-uuid", e.chen, map[string]any{"name": "x"}), 404, "not_found")

	// Rename, recolour, describe a team label; the answer carries the count and the team.
	var up tracker.Label
	e.must(200, e.do("PATCH", tp, e.chen, map[string]any{"name": "Unstable", "color": "#abcdef", "description": "d"})).json(t, &up)
	if up.Name != "Unstable" || up.Color != "#abcdef" || up.Description != "d" || up.IssueCount != 1 ||
		up.TeamKey == nil || *up.TeamKey != "ORB" || up.TeamID == nil || *up.TeamID != *team.TeamID {
		t.Fatalf("updated %+v", up)
	}
	// Validation and conflicts (409 inside the scope only).
	expectCode(t, e.do("PATCH", tp, e.chen, map[string]any{"name": "taken"}), 409, "conflict")
	e.must(200, e.do("PATCH", op, e.chen, map[string]any{"name": "Unstable"})) // an org label may share a team label's name
	expectCode(t, e.do("PATCH", tp, e.chen, map[string]any{"color": "blue"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", tp, e.chen, map[string]any{"name": nil}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", tp, e.chen, map[string]any{"name": "a,b"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", tp, e.chen, map[string]any{"team": "WEB"}), 400, "bad_request") // unknown field
	// A no-op emits nothing; a change emits one event, ids and field names only.
	before := e.eventCount("label.updated")
	e.must(200, e.do("PATCH", tp, e.chen, map[string]any{"name": "Unstable"}))
	if e.eventCount("label.updated") != before || before != 2 {
		t.Fatalf("label.updated events %d then %d", before, e.eventCount("label.updated"))
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'label.updated' AND payload::text LIKE '%Unstable%'`); n != 0 {
		t.Fatal("label.updated carries the name")
	}

	// Delete: the label leaves its issues, which are not touched.
	verBefore, _ := e.getIssue(e.chen, iss.Identifier)
	e.must(204, e.do("DELETE", tp, e.chen, nil))
	expectCode(t, e.do("DELETE", tp, e.chen, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", tp, e.chen, map[string]any{"name": "x"}), 404, "not_found")
	got, _ := e.getIssue(e.chen, iss.Identifier)
	if len(got.Labels) != 1 || got.Version != verBefore.Version || got.UpdatedAt != verBefore.UpdatedAt {
		t.Fatalf("issue after label delete: labels %v version %d (was %d)", got.Labels, got.Version, verBefore.Version)
	}
	if e.eventCount("label.deleted") != 1 {
		t.Fatal("want one label.deleted")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE seq > (SELECT max(seq) FROM events WHERE type = 'label.deleted')`); n != 0 {
		t.Fatal("label.deleted is not the last event")
	}
}

func TestLabels_UpdateDeleteCrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{}) // unpinned: a member of both orgs
	const A = "/api/v1/orgs/acme"
	var theirs tracker.Label
	e.must(201, e.do("POST", A+"/labels", tok, map[string]any{"name": "Theirs"})).json(t, &theirs)
	p := O + "/labels/" + theirs.ID.String()
	expectCode(t, e.do("PATCH", p, tok, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", p, tok, nil), 404, "not_found")
	var still tracker.Label
	e.must(200, e.do("PATCH", A+"/labels/"+theirs.ID.String(), tok, map[string]any{"color": "#000000"})).json(t, &still)
	if still.Name != "Theirs" {
		t.Fatalf("other org's label changed: %+v", still)
	}
}
