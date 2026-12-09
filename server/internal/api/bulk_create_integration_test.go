package api

import (
	"net/http"
	"testing"

	"devops/internal/tracker"
)

// LAUN-267: POST /issues/bulk-create.

func (e *env) bulkCreate(token string, body map[string]any, headers ...string) (tracker.BulkCreateResult, resp) {
	e.t.Helper()
	r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-create", token, body, headers...)
	var out tracker.BulkCreateResult
	if r.status == http.StatusCreated {
		r.json(e.t, &out)
	}
	return out, r
}

func titles(ts ...string) []map[string]any {
	out := make([]map[string]any, len(ts))
	for i, t := range ts {
		out[i] = map[string]any{"title": t}
	}
	return out
}

// Shared properties apply to every issue, a parentIndex nests, one event per issue.
func TestBulkCreate_SharedAndNested(t *testing.T) {
	e := newEnv(t)
	before := e.countEvents("issue.created")
	res, r := e.bulkCreate(e.chen, map[string]any{
		"team": "ORB", "priority": 2, "assignee": "me",
		"issues": []map[string]any{
			{"title": "parent"},
			{"title": "child a", "parentIndex": 0, "description": "d"},
			{"title": "child b", "parentIndex": 0},
		},
	})
	if r.status != http.StatusCreated || len(res.Items) != 3 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	for i, it := range res.Items {
		if it.Priority != 2 || it.Assignee == nil || it.Identifier == "" {
			t.Errorf("item %d: %+v", i, it)
		}
	}
	if res.Items[0].Parent != nil || res.Items[1].Parent == nil || res.Items[1].Parent.ID != res.Items[0].ID || res.Items[2].Parent == nil {
		t.Errorf("nesting: %+v", res.Items)
	}
	if res.Items[1].Description != "d" {
		t.Errorf("description %q", res.Items[1].Description)
	}
	if n := e.countEvents("issue.created") - before; n != 3 {
		t.Errorf("events: %d, want 3", n)
	}
	// A shared parent: every issue is its sub-issue.
	res, r = e.bulkCreate(e.chen, map[string]any{"team": "ORB", "parent": res.Items[0].Identifier, "issues": titles("x", "y")})
	if r.status != http.StatusCreated || res.Items[0].Parent == nil || res.Items[1].Parent == nil {
		t.Fatalf("shared parent: %d %s", r.status, r.body)
	}
}

// One bad item refuses all: nothing is written, the message names the position.
func TestBulkCreate_AllOrNothing(t *testing.T) {
	e := newEnv(t)
	n := e.countEvents("issue.created")
	for name, issues := range map[string][]map[string]any{
		"empty title":    titles("ok", " "),
		"forward parent": {{"title": "a", "parentIndex": 1}, {"title": "b"}},
		"self parent":    {{"title": "a", "parentIndex": 0}},
		"negative":       {{"title": "a"}, {"title": "b", "parentIndex": -1}},
	} {
		r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-create", e.chen, map[string]any{"team": "ORB", "issues": issues})
		if r.status != http.StatusBadRequest || r.errCode(t) != "validation_failed" {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// A bad shared value fails inside the transaction, after the first insert: still nothing.
	r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-create", e.chen, map[string]any{"team": "ORB", "state": "no-such", "issues": titles("a", "b")})
	if r.status != http.StatusBadRequest {
		t.Errorf("bad state: %d %s", r.status, r.body)
	}
	if e.countEvents("issue.created") != n {
		t.Error("a refused request wrote an event")
	}
}

func TestBulkCreate_CapAndShape(t *testing.T) {
	e := newEnv(t)
	many := make([]string, tracker.MaxBulkCreateIssues+1)
	for i := range many {
		many[i] = "t"
	}
	for name, body := range map[string]map[string]any{
		"none":       {"team": "ORB", "issues": []map[string]any{}},
		"too many":   {"team": "ORB", "issues": titles(many...)},
		"no team":    {"issues": titles("a")},
		"unknown":    {"team": "ORB", "issues": titles("a"), "title": "x"},
		"bad due":    {"team": "ORB", "dueDate": "nope", "issues": titles("a")},
		"bad number": {"team": "ORB", "priority": 9, "issues": titles("a")},
	} {
		if r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-create", e.chen, body); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	res, r := e.bulkCreate(e.chen, map[string]any{"team": "ORB", "issues": titles(many[:tracker.MaxBulkCreateIssues]...)})
	if r.status != http.StatusCreated || len(res.Items) != tracker.MaxBulkCreateIssues {
		t.Errorf("at the cap: %d", r.status)
	}
	// Identifiers are distinct.
	seen := map[string]bool{}
	for _, it := range res.Items {
		seen[it.Identifier] = true
	}
	if len(seen) != len(res.Items) {
		t.Error("duplicate identifiers")
	}
}

func TestBulkCreate_Scope(t *testing.T) {
	e := newEnv(t)
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	if _, r := e.bulkCreate(ro, map[string]any{"team": "ORB", "issues": titles("a")}); r.status != http.StatusForbidden {
		t.Errorf("read token: %d", r.status)
	}
	if _, r := e.bulkCreate("", map[string]any{"team": "ORB", "issues": titles("a")}); r.status != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", r.status)
	}
}

// A hidden team or parent is 400 (a body reference), another org's issue as a
// parent too, and another org's admin cannot reach the route.
func TestBulkCreate_HiddenAndCrossOrg(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	path := f.orgPath("/issues/bulk-create")
	count := f.issueCount()
	if r := e.do("POST", path, f.restricted, map[string]any{"team": "HID", "issues": titles("a")}); r.status != http.StatusBadRequest {
		t.Errorf("hidden team: %d %s", r.status, r.body)
	}
	var foreign tracker.Issue
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/elsewhere/issues", f.outsider, map[string]any{"team": "ELS", "title": "foreign"})).json(t, &foreign)
	for _, parent := range []string{foreign.ID.String(), foreign.Identifier} {
		if r := e.do("POST", path, e.chen, map[string]any{"team": "ORB", "parent": parent, "issues": titles("a")}); r.status != http.StatusBadRequest {
			t.Errorf("cross-org parent %s: %d %s", parent, r.status, r.body)
		}
	}
	if r := e.do("POST", path, e.chen, map[string]any{"team": "ELS", "issues": titles("a")}); r.status != http.StatusBadRequest {
		t.Errorf("other org's team: %d %s", r.status, r.body)
	}
	if r := e.do("POST", path, f.outsider, map[string]any{"team": "ORB", "issues": titles("a")}); r.status != http.StatusNotFound {
		t.Errorf("outsider: %d %s", r.status, r.body)
	}
	if f.issueCount() != count {
		t.Error("a refused request wrote an issue")
	}
}

func TestBulkCreate_Idempotent(t *testing.T) {
	e := newEnv(t)
	body := map[string]any{"team": "ORB", "issues": titles("a", "b")}
	res1, r1 := e.bulkCreate(e.chen, body, "Idempotency-Key", "bc-1")
	n := e.countEvents("issue.created")
	res2, r2 := e.bulkCreate(e.chen, body, "Idempotency-Key", "bc-1")
	if r1.status != http.StatusCreated || r2.status != http.StatusCreated || res1.Items[0].ID != res2.Items[0].ID {
		t.Fatalf("replay: %s vs %s", r1.body, r2.body)
	}
	if e.countEvents("issue.created") != n {
		t.Error("the replay wrote events")
	}
	if _, r := e.bulkCreate(e.chen, map[string]any{"team": "ORB", "issues": titles("c")}, "Idempotency-Key", "bc-1"); r.status != http.StatusConflict {
		t.Errorf("key reuse: %d", r.status)
	}
}
