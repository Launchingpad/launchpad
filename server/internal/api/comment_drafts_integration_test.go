package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Saved comment drafts (LAUN-351, docs/internal/decisions-T113-comment-drafts.md).

const cdPath = O + "/me/comment-drafts"

func (e *env) commentDrafts(tok, org string) []tracker.CommentDraft {
	e.t.Helper()
	var l tracker.CommentDraftList
	e.must(200, e.do("GET", "/api/v1/orgs/"+org+"/me/comment-drafts", tok, nil)).json(e.t, &l)
	return l.Items
}

func TestCommentDrafts_CRUDAndPrivacy(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "Needs talk"})
	var d tracker.CommentDraft
	e.must(200, e.do("PUT", cdPath+"/"+is.Identifier, e.chen, map[string]any{"body": "first thought"})).json(t, &d)
	if d.Issue != is.Identifier || d.IssueID != is.ID || d.Body != "first thought" || d.IssueTitle != "Needs talk" {
		t.Fatalf("draft = %+v", d)
	}
	// One per issue: a PUT (by id this time) replaces it.
	e.must(200, e.do("PUT", cdPath+"/"+is.ID.String(), e.chen, map[string]any{"body": "second thought"}))
	if got := e.commentDrafts(e.chen, "orbit"); len(got) != 1 || got[0].Body != "second thought" {
		t.Fatalf("list = %+v", got)
	}
	// Own rows only.
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{pin: &e.orgID})
	if got := e.commentDrafts(patTok, "orbit"); len(got) != 0 {
		t.Fatalf("pat sees %+v", got)
	}
	e.must(404, e.do("DELETE", cdPath+"/"+is.Identifier, patTok, nil))
	// Bad values, unknown issue.
	for _, b := range []map[string]any{{"body": "  "}, {"body": ""}, {"body": strings.Repeat("x", 100_001)}} {
		expectCode(t, e.do("PUT", cdPath+"/"+is.Identifier, e.chen, b), 400, "validation_failed")
	}
	e.must(404, e.do("PUT", cdPath+"/ORB-999", e.chen, map[string]any{"body": "x"}))
	// No event, no log line with the text, no comment created.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE '%draft%'`); n != 0 {
		t.Fatalf("events %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM comments`); n != 0 {
		t.Fatalf("comments %d", n)
	}
	if strings.Contains(e.logs.String(), "second thought") {
		t.Fatal("draft text in a log line")
	}
	e.must(204, e.do("DELETE", cdPath+"/"+is.Identifier, e.chen, nil))
	e.must(404, e.do("DELETE", cdPath+"/"+is.Identifier, e.chen, nil))
	if got := e.commentDrafts(e.chen, "orbit"); len(got) != 0 {
		t.Fatalf("list after delete = %+v", got)
	}
}

func TestCommentDrafts_AgentsAndScopes(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		p := cdPath
		if m != "GET" {
			p += "/" + is.Identifier
		}
		if r := e.do(m, p, e.claude, map[string]any{"body": "x"}); r.status != 403 {
			t.Fatalf("agent %s: %d %s", m, r.status, r.body)
		}
	}
	chen := e.user("chen")
	ro, _ := e.newToken(chen.ID, tokenOpts{pin: &e.orgID, scopes: []string{"read"}})
	e.must(200, e.do("GET", cdPath, ro, nil))
	if r := e.do("PUT", cdPath+"/"+is.Identifier, ro, map[string]any{"body": "x"}); r.status != 403 {
		t.Fatalf("read token PUT: %d %s", r.status, r.body)
	}
	e.must(401, e.do("GET", cdPath, "", nil))
}

func TestCommentDrafts_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "member")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit issue"})
	e.must(200, e.do("PUT", cdPath+"/"+is.Identifier, tok, map[string]any{"body": "orbit draft"}))
	if got := e.commentDrafts(tok, "acme"); len(got) != 0 {
		t.Fatalf("acme sees orbit's drafts: %+v", got)
	}
	// The issue of another org is 404 for a PUT and a DELETE (also by id), and nothing changes.
	e.must(404, e.do("PUT", "/api/v1/orgs/acme/me/comment-drafts/"+is.ID.String(), tok, map[string]any{"body": "acme"}))
	e.must(404, e.do("DELETE", "/api/v1/orgs/acme/me/comment-drafts/"+is.ID.String(), tok, nil))
	if got := e.commentDrafts(tok, "orbit"); len(got) != 1 || got[0].Body != "orbit draft" {
		t.Fatalf("orbit draft changed: %+v", got)
	}
	e.must(404, e.do("GET", "/api/v1/orgs/acme/me/comment-drafts", e.chen, nil))
}

func TestCommentDrafts_HiddenIssue(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	rid := testdb.AddMember(t, e.pool, e.orgID, "rita", "member")
	tok, _ := e.newToken(rid, tokenOpts{pin: &e.orgID})
	hid := e.createIssue(e.chen, map[string]any{"title": "secret", "team": "HID"})
	vis := e.createIssue(e.chen, map[string]any{"title": "plain"})
	e.must(200, e.do("PUT", cdPath+"/"+hid.Identifier, tok, map[string]any{"body": "about the secret"}))
	e.must(200, e.do("PUT", cdPath+"/"+vis.Identifier, tok, map[string]any{"body": "about plain"}))
	if got := e.commentDrafts(tok, "orbit"); len(got) != 2 {
		t.Fatalf("list before = %+v", got)
	}
	testdb.MakeRestricted(t, e.pool, e.orgID, rid, e.teamID(testdb.TeamKey))
	// The draft goes with its issue: left out of the list, and the issue is 404 like a missing one.
	got := e.commentDrafts(tok, "orbit")
	if len(got) != 1 || got[0].IssueID != vis.ID {
		t.Fatalf("list after = %+v", got)
	}
	hidden := e.do("PUT", cdPath+"/"+hid.Identifier, tok, map[string]any{"body": "x"})
	missing := e.do("PUT", cdPath+"/HID-999", tok, map[string]any{"body": "x"})
	if hidden.status != 404 || missing.status != 404 ||
		strings.ReplaceAll(string(hidden.body), hid.Identifier, "<i>") != strings.ReplaceAll(string(missing.body), "HID-999", "<i>") {
		t.Fatalf("hidden %d %s, missing %d %s", hidden.status, hidden.body, missing.status, missing.body)
	}
	e.must(404, e.do("DELETE", cdPath+"/"+hid.Identifier, tok, nil))
	// The row stays (it comes back with the access).
	if n := e.countRows(`SELECT count(*) FROM comment_drafts`); n != 2 {
		t.Fatalf("rows %d", n)
	}
}

func TestCommentDrafts_ExpiryCapAndIssueDelete(t *testing.T) {
	e := newEnv(t)
	old := e.createIssue(e.chen, map[string]any{"title": "old"})
	e.must(200, e.do("PUT", cdPath+"/"+old.Identifier, e.chen, map[string]any{"body": "old"}))
	if _, err := e.pool.Exec(context.Background(), `UPDATE comment_drafts SET updated_at = now() - interval '7 months'`); err != nil {
		t.Fatal(err)
	}
	if got := e.commentDrafts(e.chen, "orbit"); len(got) != 0 {
		t.Fatalf("expired draft listed: %+v", got)
	}
	if n := e.countRows(`SELECT count(*) FROM comment_drafts`); n != 1 {
		t.Fatalf("rows %d", n)
	}
	// The next save removes it.
	first := e.createIssue(e.chen, map[string]any{"title": "new"})
	e.must(200, e.do("PUT", cdPath+"/"+first.Identifier, e.chen, map[string]any{"body": "new"}))
	if n := e.countRows(`SELECT count(*) FROM comment_drafts WHERE body = 'old'`); n != 0 {
		t.Fatalf("expired draft kept: %d", n)
	}
	// The cap: 50 per person and org; a replace of the same issue still works.
	for i := 1; i < tracker.MaxCommentDrafts; i++ {
		is := e.createIssue(e.chen, map[string]any{"title": fmt.Sprintf("i%d", i)})
		e.must(200, e.do("PUT", cdPath+"/"+is.Identifier, e.chen, map[string]any{"body": "b"}))
	}
	extra := e.createIssue(e.chen, map[string]any{"title": "extra"})
	expectCode(t, e.do("PUT", cdPath+"/"+extra.Identifier, e.chen, map[string]any{"body": "b"}), 400, "validation_failed")
	e.must(200, e.do("PUT", cdPath+"/"+first.Identifier, e.chen, map[string]any{"body": "replaced"}))
	// A deleted issue takes its draft along.
	e.must(204, e.do("DELETE", O+"/issues/"+first.Identifier, e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM comment_drafts WHERE issue_id = $1`, first.ID); n != 0 {
		t.Fatalf("draft of a deleted issue kept: %d", n)
	}
}

// A draft writes no event and no activity row, and goes with its member.
func TestCommentDrafts_NoActivityAndMemberCascade(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "Talk"})
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{pin: &e.orgID})
	events := e.countRows(`SELECT count(*) FROM events`)
	activity := e.countRows(`SELECT count(*) FROM issue_activity`)
	e.must(200, e.do("PUT", cdPath+"/"+is.Identifier, patTok, map[string]any{"body": "one"}))
	e.must(200, e.do("PUT", cdPath+"/"+is.Identifier, patTok, map[string]any{"body": "two"}))
	if n := e.countRows(`SELECT count(*) FROM events`); n != events {
		t.Fatalf("events %d -> %d", events, n)
	}
	if n := e.countRows(`SELECT count(*) FROM issue_activity`); n != activity {
		t.Fatalf("issue_activity %d -> %d", activity, n)
	}
	e.must(204, e.do("DELETE", cdPath+"/"+is.Identifier, patTok, nil))
	e.must(200, e.do("PUT", cdPath+"/"+is.Identifier, patTok, map[string]any{"body": "three"}))
	if n := e.countRows(`SELECT count(*) FROM events`); n != events {
		t.Fatalf("events after delete %d -> %d", events, n)
	}
	if n := e.countRows(`SELECT count(*) FROM issue_activity`); n != activity {
		t.Fatalf("issue_activity after delete %d -> %d", activity, n)
	}
	// A member who leaves the org takes the draft along.
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.orgID, pat.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.countRows(`SELECT count(*) FROM comment_drafts WHERE user_id = $1`, pat.ID); n != 0 {
		t.Fatalf("draft of a removed member kept: %d", n)
	}
}
