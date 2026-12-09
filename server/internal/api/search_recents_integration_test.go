package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"devops/internal/tracker"
)

// LAUN-371 (decisions-T123): recent searches and recent issues of one person.
const recPath = "/api/v1/orgs/orbit/me/search-recents"

func (e *env) recents(token, path string) tracker.Recents {
	e.t.Helper()
	var r tracker.Recents
	e.must(200, e.do("GET", path, token, nil)).json(e.t, &r)
	if r.Queries == nil || r.Issues == nil {
		e.t.Fatalf("a list is null: %+v", r)
	}
	return r
}

func TestSearchRecents_OwnRowsOrderCapAndClear(t *testing.T) {
	f := newTeamFixtureWith(t, envOpts{logLevel: -4})
	e := f.e
	const secret = "zebrafinchquartz"
	if r := e.recents(e.chen, recPath); len(r.Queries) != 0 || len(r.Issues) != 0 {
		t.Fatalf("starts empty: %+v", r)
	}
	for i := 0; i < tracker.MaxRecents+3; i++ {
		e.must(204, e.do("POST", recPath, e.chen, map[string]any{"kind": "query", "query": fmt.Sprintf("%s %d", secret, i)}))
	}
	// A repeat moves to the top and adds no row.
	e.must(204, e.do("POST", recPath, e.chen, map[string]any{"kind": "query", "query": secret + " 5"}))
	// The same text in another case is the same row (the newest spelling is kept).
	e.must(204, e.do("POST", recPath, e.chen, map[string]any{"kind": "query", "query": strings.ToUpper(secret) + " 5"}))
	r := e.recents(e.chen, recPath)
	if len(r.Queries) != tracker.MaxRecents || r.Queries[0].Query != strings.ToUpper(secret)+" 5" {
		t.Fatalf("queries %+v", r.Queries)
	}
	a := e.createIssue(e.chen, map[string]any{"title": "recent one"})
	b := e.createIssue(e.chen, map[string]any{"title": "recent two"})
	for _, is := range []tracker.Issue{a, b, a} {
		e.must(204, e.do("POST", recPath, e.chen, map[string]any{"kind": "issue", "issueId": is.ID}))
	}
	r = e.recents(e.chen, recPath)
	if len(r.Issues) != 2 || r.Issues[0].Identifier != a.Identifier || r.Issues[1].Identifier != b.Identifier || r.Issues[0].TeamKey != "ORB" {
		t.Fatalf("issues %+v", r.Issues)
	}
	// Private: another member sees none of it.
	if o := e.recents(f.member, recPath); len(o.Queries) != 0 || len(o.Issues) != 0 {
		t.Fatalf("another member sees %+v", o)
	}
	for _, bad := range []map[string]any{
		{"kind": "query", "query": ""}, {"kind": "query", "query": strings.Repeat("a", 201)}, {"kind": "query"},
		{"kind": "issue"}, {"kind": "other"}, {"kind": "query", "query": "x", "issueId": a.ID}, {"kind": "issue", "issueId": a.ID, "query": "x"},
		{"kind": "issue", "issueId": "00000000-0000-0000-0000-000000000000"},
		{"kind": "query", "query": "   "}, {"kind": "query", "query": "a\nb"}, {"kind": "query", "query": "a\tb"}, {"kind": "query", "query": "a\x1bb"},
	} {
		expectCode(t, e.do("POST", recPath, e.chen, bad), 400, "validation_failed")
	}
	e.must(204, e.do("DELETE", recPath, e.chen, nil))
	e.must(204, e.do("DELETE", recPath, e.chen, nil))
	if r := e.recents(e.chen, recPath); len(r.Queries) != 0 || len(r.Issues) != 0 {
		t.Fatalf("after clear %+v", r)
	}
	if strings.Contains(e.logs.String(), secret) {
		t.Fatalf("the query text is in the log")
	}
}

func TestSearchRecents_AgentsRefused(t *testing.T) {
	e := newEnv(t)
	expectCode(t, e.do("GET", recPath, e.claude, nil), 403, "forbidden")
	expectCode(t, e.do("POST", recPath, e.claude, map[string]any{"kind": "query", "query": "x"}), 403, "forbidden")
	expectCode(t, e.do("DELETE", recPath, e.claude, nil), 403, "forbidden")
}

// A hidden team's issue is not stored for, nor listed to, a restricted member; another org's is the same 400.
func TestSearchRecents_TeamAccessAndCrossOrg(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var hid tracker.Issue
	e.must(200, e.do("GET", f.orgPath("/issues/"+f.hidden["issue"]), e.chen, nil)).json(t, &hid)
	path := f.orgPath("/me/search-recents")
	missing := e.do("POST", path, f.restricted, map[string]any{"kind": "issue", "issueId": "00000000-0000-0000-0000-000000000000"})
	hidden := e.do("POST", path, f.restricted, map[string]any{"kind": "issue", "issueId": hid.ID})
	if hidden.status != http.StatusBadRequest || hidden.status != missing.status || string(hidden.body) != string(missing.body) {
		t.Fatalf("hidden %d %s, missing %d %s", hidden.status, hidden.body, missing.status, missing.body)
	}
	if r := e.recents(f.restricted, path); len(r.Issues) != 0 {
		t.Fatalf("stored a hidden issue: %+v", r)
	}
	// A recent issue whose team the person loses is left out of the list, not shown.
	e.must(204, e.do("POST", path, f.member, map[string]any{"kind": "issue", "issueId": hid.ID}))
	if r := e.recents(f.member, path); len(r.Issues) != 1 {
		t.Fatalf("member: %+v", r)
	}
	// Cross-org: an outsider has no access to this org's route at all (404), and the row stays private.
	expectCode(t, e.do("GET", path, f.outsider, nil), 404, "not_found")
	expectCode(t, e.do("POST", path, f.outsider, map[string]any{"kind": "issue", "issueId": hid.ID}), 404, "not_found")
}

// Test B samples (decisions-T20 #18) for the two Enforced recents rules.
func init() {
	teamRuleSamples["GET /me/search-recents"] = func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/me/search-recents")}
	}
	teamRuleSamples["POST /me/search-recents"] = func(f *teamFixture) teamSample {
		var hid tracker.Issue
		f.e.must(200, f.e.do("GET", f.orgPath("/issues/"+f.hidden["issue"]), f.e.chen, nil)).json(f.e.t, &hid)
		const made = "00000000-0000-0000-0000-000000000000"
		return teamSample{Kind: ruleBody, Method: "POST", Path: f.orgPath("/me/search-recents"), MissingPath: f.orgPath("/me/search-recents"),
			Body: map[string]any{"kind": "issue", "issueId": hid.ID}, MissingBody: map[string]any{"kind": "issue", "issueId": made},
			HiddenRef: hid.ID.String(), Made: made}
	}
}
