package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Saved new-issue drafts (LAUN-266, docs/internal/decisions-T62-issue-drafts.md).

const drPath = O + "/me/drafts"

func init() {
	// Test B samples of ticket 8's drafts rules (decisions-T20 #17): the list has no mark of the hidden team,
	// and a PUT naming a hidden team is the 400 of a made-up one.
	teamRuleSamples["GET /me/drafts"] = func(f *teamFixture) teamSample {
		return teamSample{Method: "GET", Path: f.orgPath("/me/drafts")}
	}
	teamRuleSamples["PUT /me/drafts/{draft}"] = func(f *teamFixture) teamSample {
		path := f.orgPath("/me/drafts/" + uuid.NewString())
		return teamSample{Kind: ruleBody, Method: "PUT", Path: path, MissingPath: path,
			Body:        map[string]any{"title": "t", "team": f.hidden["team"]},
			MissingBody: map[string]any{"title": "t", "team": "ZZZ"},
			HiddenRef:   f.hidden["team"], Made: "ZZZ"}
	}
}

func (e *env) putDraft(tok string, id uuid.UUID, body map[string]any) resp {
	return e.do("PUT", drPath+"/"+id.String(), tok, body)
}

func (e *env) drafts(tok string) []tracker.IssueDraft {
	e.t.Helper()
	var l tracker.IssueDraftList
	e.must(200, e.do("GET", drPath, tok, nil)).json(e.t, &l)
	return l.Items
}

func TestIssueDrafts_CRUDAndPrivacy(t *testing.T) {
	e := newEnv(t)
	id := uuid.New()
	var d tracker.IssueDraft
	e.must(200, e.putDraft(e.chen, id, map[string]any{
		"title": "Half done", "description": "notes", "team": testdb.TeamKey, "priority": 2,
		"status": "Todo", "assignee": "chen", "labels": []string{"bug"}, "dueDate": "2026-12-01", "estimate": 3,
	})).json(t, &d)
	if d.ID != id || d.Team == nil || *d.Team != testdb.TeamKey || d.Priority != 2 || d.DueDate == nil || *d.DueDate != "2026-12-01" {
		t.Fatalf("draft = %+v", d)
	}
	// A PUT replaces the whole draft.
	e.must(200, e.putDraft(e.chen, id, map[string]any{"title": "Changed"})).json(t, &d)
	if d.Title != "Changed" || d.Description != "" || d.Team != nil || len(d.Labels) != 0 {
		t.Fatalf("replaced draft = %+v", d)
	}
	if got := e.drafts(e.chen); len(got) != 1 || got[0].Title != "Changed" {
		t.Fatalf("list = %+v", got)
	}
	// Own rows only: another person lists none and cannot take the id over.
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{pin: &e.orgID})
	if got := e.drafts(patTok); len(got) != 0 {
		t.Fatalf("pat sees %+v", got)
	}
	e.must(404, e.putDraft(patTok, id, map[string]any{"title": "mine now"}))
	e.must(404, e.do("DELETE", drPath+"/"+id.String(), patTok, nil))
	if got := e.drafts(e.chen); len(got) != 1 || got[0].Title != "Changed" {
		t.Fatalf("pat changed chen's draft: %+v", got)
	}
	// An empty draft is refused; a bad value is 400; a bad id is 404.
	for _, b := range []map[string]any{
		{"title": " ", "description": ""},
		{"title": "x", "priority": 9},
		{"title": "x", "estimate": 5000},
		{"title": "x", "dueDate": "tomorrow"},
		{"title": strings.Repeat("x", 501)},
		{"title": "x", "team": "ZZZ"},
	} {
		expectCode(t, e.putDraft(e.chen, uuid.New(), b), 400, "validation_failed")
	}
	e.must(404, e.do("PUT", drPath+"/not-a-uuid", e.chen, map[string]any{"title": "x"}))
	// No event, and the text is in no log line.
	if n := e.countRows(`SELECT count(*) FROM events WHERE entity_type = 'issue_draft' OR type LIKE '%draft%'`); n != 0 {
		t.Fatalf("events %d", n)
	}
	if strings.Contains(e.logs.String(), "Changed") {
		t.Fatal("draft text in a log line")
	}
	e.must(204, e.do("DELETE", drPath+"/"+id.String(), e.chen, nil))
	e.must(404, e.do("DELETE", drPath+"/"+id.String(), e.chen, nil))
	if got := e.drafts(e.chen); len(got) != 0 {
		t.Fatalf("list after delete = %+v", got)
	}
}

func TestIssueDrafts_AgentsAndScopes(t *testing.T) {
	e := newEnv(t)
	id := uuid.New()
	for _, rt := range []struct{ m, p string }{{"GET", drPath}, {"PUT", drPath + "/" + id.String()}, {"DELETE", drPath + "/" + id.String()}} {
		r := e.do(rt.m, rt.p, e.claude, map[string]any{"title": "x"})
		if r.status != 403 {
			t.Fatalf("agent %s: %d %s", rt.m, r.status, r.body)
		}
	}
	chen := e.user("chen")
	ro, _ := e.newToken(chen.ID, tokenOpts{pin: &e.orgID, scopes: []string{"read"}})
	e.must(200, e.do("GET", drPath, ro, nil))
	if r := e.putDraft(ro, id, map[string]any{"title": "x"}); r.status != 403 {
		t.Fatalf("read token PUT: %d %s", r.status, r.body)
	}
	e.must(401, e.do("GET", drPath, "", nil))
}

func TestIssueDrafts_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "member")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	id := uuid.New()
	e.must(200, e.do("PUT", "/api/v1/orgs/orbit/me/drafts/"+id.String(), tok, map[string]any{"title": "orbit draft"}))
	var l tracker.IssueDraftList
	e.must(200, e.do("GET", "/api/v1/orgs/acme/me/drafts", tok, nil)).json(t, &l)
	if len(l.Items) != 0 {
		t.Fatalf("acme sees orbit's drafts: %+v", l.Items)
	}
	// The same id in another org does not touch the row (404), and a delete there finds nothing.
	e.must(404, e.do("PUT", "/api/v1/orgs/acme/me/drafts/"+id.String(), tok, map[string]any{"title": "acme"}))
	e.must(404, e.do("DELETE", "/api/v1/orgs/acme/me/drafts/"+id.String(), tok, nil))
	if got := e.drafts(tok); len(got) != 1 || got[0].Title != "orbit draft" {
		t.Fatalf("orbit draft changed: %+v", got)
	}
	// A team of another org is unknown, a token pinned to orbit does not reach acme, a non-member gets 404.
	e.must(404, e.do("GET", "/api/v1/orgs/acme/me/drafts", e.chen, nil))
	e.newOrg("other", "OTH")
	e.must(404, e.do("GET", "/api/v1/orgs/other/me/drafts", tok, nil))
	expectCode(t, e.do("PUT", "/api/v1/orgs/acme/me/drafts/"+uuid.NewString(), tok, map[string]any{"title": "x", "team": testdb.TeamKey}), 400, "validation_failed")
}

func TestIssueDrafts_HiddenTeam(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	rid := testdb.AddMember(t, e.pool, e.orgID, "rita", "member")
	tok, _ := e.newToken(rid, tokenOpts{pin: &e.orgID})
	hid, visible := uuid.New(), uuid.New()
	e.must(200, e.putDraft(tok, hid, map[string]any{"title": "secret plan", "team": "HID"}))
	e.must(200, e.putDraft(tok, visible, map[string]any{"title": "plain", "team": testdb.TeamKey}))
	if got := e.drafts(tok); len(got) != 2 {
		t.Fatalf("list before = %+v", got)
	}
	testdb.MakeRestricted(t, e.pool, e.orgID, rid, e.teamID(testdb.TeamKey))
	// The draft of the hidden team is left out; the person can still delete it (own row).
	got := e.drafts(tok)
	if len(got) != 1 || got[0].ID != visible {
		t.Fatalf("list after = %+v", got)
	}
	// A hidden team in a body is the 400 of an unknown one.
	hidden := e.putDraft(tok, uuid.New(), map[string]any{"title": "x", "team": "HID"})
	unknown := e.putDraft(tok, uuid.New(), map[string]any{"title": "x", "team": "ZZZ"})
	if hidden.status != 400 || unknown.status != 400 ||
		strings.ReplaceAll(string(hidden.body), "HID", "<t>") != strings.ReplaceAll(string(unknown.body), "ZZZ", "<t>") {
		t.Fatalf("hidden %d %s, unknown %d %s", hidden.status, hidden.body, unknown.status, unknown.body)
	}
	e.must(204, e.do("DELETE", drPath+"/"+hid.String(), tok, nil))
}

func TestIssueDrafts_ExpiryAndCap(t *testing.T) {
	e := newEnv(t)
	old := uuid.New()
	e.must(200, e.putDraft(e.chen, old, map[string]any{"title": "old"}))
	if _, err := e.pool.Exec(context.Background(), `UPDATE issue_drafts SET updated_at = now() - interval '7 months' WHERE id = $1`, old); err != nil {
		t.Fatal(err)
	}
	// Read time: an expired draft is not listed.
	if got := e.drafts(e.chen); len(got) != 0 {
		t.Fatalf("expired draft listed: %+v", got)
	}
	// Still stored until the person's next save, which removes it.
	if n := e.countRows(`SELECT count(*) FROM issue_drafts`); n != 1 {
		t.Fatalf("rows %d", n)
	}
	e.must(200, e.putDraft(e.chen, uuid.New(), map[string]any{"title": "new"}))
	if n := e.countRows(`SELECT count(*) FROM issue_drafts WHERE id = $1`, old); n != 0 {
		t.Fatalf("expired draft kept: %d", n)
	}
	// The cap: 50 per person and org; a replace of an own draft still works.
	var last uuid.UUID
	for i := 1; i < tracker.MaxIssueDrafts; i++ {
		last = uuid.New()
		e.must(200, e.putDraft(e.chen, last, map[string]any{"title": fmt.Sprintf("d%d", i)}))
	}
	expectCode(t, e.putDraft(e.chen, uuid.New(), map[string]any{"title": "one too many"}), 400, "validation_failed")
	e.must(200, e.putDraft(e.chen, last, map[string]any{"title": "replaced"}))
}

func TestIssueDrafts_MemberLeavesTeamDeleted(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "GON", "name": "Gone"}))
	id := uuid.New()
	e.must(200, e.putDraft(e.chen, id, map[string]any{"title": "x", "team": "GON"}))
	e.must(204, e.do("DELETE", O+"/teams/GON", e.chen, nil))
	got := e.drafts(e.chen)
	if len(got) != 1 || got[0].Team != nil {
		t.Fatalf("draft after the team went = %+v", got)
	}
}
