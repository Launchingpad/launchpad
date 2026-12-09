package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-309 (decisions-T57): the Reviews page. "Mine" is the caller's git handle
// (a claim, T34); the list only filters rows the caller sees by team.

const revPath = O + "/me/reviews"

func withReviewers(logins ...string) func(map[string]any) {
	return func(m map[string]any) {
		list := []any{}
		for _, l := range logins {
			list = append(list, map[string]any{"login": l})
		}
		m["pull_request"].(map[string]any)["requested_reviewers"] = list
	}
}

func (f *gaFixture) reviews(token, query string) tracker.Reviews {
	f.t.Helper()
	var out tracker.Reviews
	f.must(200, f.do("GET", revPath+"?"+query, token, nil)).json(f.t, &out)
	return out
}

func (f *gaFixture) storedReviewers(issue uuid.UUID) string {
	f.t.Helper()
	var s string
	if err := f.pool.QueryRow(context.Background(), `SELECT array_to_string(requested_reviewers, ',') FROM mr_links WHERE issue_id = $1`, issue).Scan(&s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func TestReviews_ReviewerFlow(t *testing.T) {
	f := newGAFixture(t)
	is := f.createIssue(f.chen, map[string]any{"title": "needs review"})
	f.setState(is.Identifier, "Todo")
	f.ghSend("pr_opened.json", ghMut(is.Identifier, 1, withReviewers("Review-Er")))
	if got := f.storedReviewers(is.ID); got != "review-er" {
		t.Fatalf("stored reviewers = %q, want the lower-cased login", got)
	}

	// No linked handle: an empty list and the hint flag.
	r := f.reviews(f.ann, "role=reviewer")
	if r.HasLinkedAccount || len(r.Items) != 0 {
		t.Fatalf("no handle: %+v", r)
	}
	// The handle is a claim: ann links the reviewer's login (any case).
	f.must(200, f.put(f.ann, "REVIEW-er"))
	r = f.reviews(f.ann, "role=reviewer")
	if !r.HasLinkedAccount || len(r.Items) != 1 {
		t.Fatalf("after linking: %+v", r)
	}
	it := r.Items[0]
	if it.IssueIdentifier != is.Identifier || it.TeamKey != testdb.TeamKey || it.State != tracker.CRopen || it.Provider != "github" || it.Number != 17 {
		t.Fatalf("item = %+v", it)
	}
	// Another member (bob, no link) sees nothing; the list is personal.
	if b := f.reviews(f.bob, "role=reviewer"); len(b.Items) != 0 || b.HasLinkedAccount {
		t.Fatalf("bob: %+v", b)
	}
	// The author role of ann is empty: she is a reviewer, not the author.
	if a := f.reviews(f.ann, "role=author"); len(a.Items) != 0 {
		t.Fatalf("ann as author: %+v", a)
	}

	// A review event carries the list too; a plain update with no field keeps it.
	f.ghSend("pr_synchronize.json", ghMut(is.Identifier, 2))
	if got := f.storedReviewers(is.ID); got != "review-er" {
		t.Fatalf("a payload with no requested_reviewers changed the list: %q", got)
	}
	// A second reviewer is requested: the list is replaced as a whole.
	f.ghSend("pr_review_requested.json", ghMut(is.Identifier, 3, withReviewers("Review-Er", "Second-One")))
	if got := f.storedReviewers(is.ID); got != "review-er,second-one" {
		t.Fatalf("after review_requested = %q", got)
	}
	// The request is removed: the page empties.
	f.ghSend("pr_review_request_removed.json", ghMut(is.Identifier, 4, withReviewers()))
	if got := f.storedReviewers(is.ID); got != "" {
		t.Fatalf("after review_request_removed = %q", got)
	}
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 0 {
		t.Fatalf("removed: %+v", r)
	}
	// Asked again, then the draft flag hides it.
	f.ghSend("pr_review_requested.json", ghMut(is.Identifier, 5, withReviewers("review-er")))
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 1 {
		t.Fatalf("asked again: %+v", r)
	}
	f.ghSend("pr_converted_to_draft.json", ghMut(is.Identifier, 6, withReviewers("review-er")))
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 0 {
		t.Fatalf("a draft waits for no review: %+v", r)
	}
	// Merged: not in the default (opened) list; shown by state=merged.
	f.ghSend("pr_closed_merged.json", ghMut(is.Identifier, 7))
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 0 {
		t.Fatalf("merged in the opened list: %+v", r)
	}
	if r := f.reviews(f.ann, "role=reviewer&state=merged"); len(r.Items) != 1 || r.Items[0].State != tracker.CRMerged {
		t.Fatalf("state=merged: %+v", r)
	}
}

func TestReviews_AuthorNeedsAction(t *testing.T) {
	f := newGAFixture(t)
	is := f.createIssue(f.chen, map[string]any{"title": "mine"})
	f.setState(is.Identifier, "Todo")
	f.ghSend("pr_opened.json", ghMut(is.Identifier, 1))
	f.must(200, f.put(f.bob, "example-dev"))
	// Open, nothing to act on: not listed.
	if a := f.reviews(f.bob, "role=author"); !a.HasLinkedAccount || len(a.Items) != 0 {
		t.Fatalf("nothing to act on: %+v", a)
	}
	// A reviewer asks for changes: it needs action.
	f.ghReview("review_changes_requested.json", ghMut(is.Identifier, 2))
	a := f.reviews(f.bob, "role=author")
	if len(a.Items) != 1 || !a.Items[0].ChangesRequested || a.Items[0].IssueIdentifier != is.Identifier {
		t.Fatalf("changes requested: %+v", a)
	}
	// Failing checks need action too (and the other branch of the OR holds alone).
	testdb.MustExec(t, f.pool, `UPDATE mr_links SET review = 'none', checks = 'failure' WHERE issue_id = $1`, is.ID)
	if a := f.reviews(f.bob, "role=author"); len(a.Items) != 1 || a.Items[0].Checks == nil || *a.Items[0].Checks != "failure" {
		t.Fatalf("failing checks: %+v", a)
	}
	// Ann is not the author.
	f.must(200, f.put(f.ann, "someone-else"))
	if a := f.reviews(f.ann, "role=author"); len(a.Items) != 0 {
		t.Fatalf("ann: %+v", a)
	}
	// Closed history of my own requests: state=closed.
	f.ghSend("pr_closed_unmerged.json", ghMut(is.Identifier, 3))
	if a := f.reviews(f.bob, "role=author&state=closed"); len(a.Items) != 1 {
		t.Fatalf("closed: %+v", a)
	}
	if a := f.reviews(f.bob, "role=author"); len(a.Items) != 0 {
		t.Fatalf("closed in the open list: %+v", a)
	}
}

func TestReviews_Validation(t *testing.T) {
	f := newGAFixture(t)
	for _, q := range []string{"", "role=boss", "role=reviewer&state=draft"} {
		expectCode(t, f.do("GET", revPath+"?"+q, f.ann, nil), 400, "validation_failed")
	}
	expectCode(t, f.do("GET", revPath+"?role=author&team=ZZZ", f.ann, nil), 404, "not_found")
	f.must(401, f.do("GET", revPath+"?role=author", "", nil))
}

// An agent has no host account: 403, as the other personal routes (T34).
func TestReviews_AgentRefused(t *testing.T) {
	f := newGAFixture(t)
	expectCode(t, f.do("GET", revPath+"?role=reviewer", f.claude, nil), 403, "forbidden")
}

// Team access (T20): a restricted member sees the rows of their teams only; a
// hidden team filter is the 404 of an unknown team; the row is never read.
func TestReviews_HiddenTeam(t *testing.T) {
	f := newGAFixture(t)
	var hid tracker.Team
	f.must(http.StatusCreated, f.do("POST", O+"/teams", f.chen, map[string]any{"key": "HID", "name": "Hidden"})).json(t, &hid)
	orb, err := f.q.GetTeamByKeySystem(context.Background(), dbq.GetTeamByKeySystemParams{OrgID: f.orgID, Key: testdb.TeamKey})
	if err != nil {
		t.Fatal(err)
	}
	vis := f.createIssue(f.chen, map[string]any{"team": testdb.TeamKey, "title": "visible one"})
	hidden := f.createIssue(f.chen, map[string]any{"team": "HID", "title": "hidden one"})
	f.setState(vis.Identifier, "Todo")
	f.ghSend("pr_opened.json", ghMut(vis.Identifier, 1, withReviewers("review-er")))
	// A link of the hidden issue, by SQL (a webhook would need a repository team).
	testdb.MustExec(t, f.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state, author, requested_reviewers)
		VALUES ($1, $2, $3, '4242', 99, 'https://github.com/x/y/pull/99', 'secret title', 'opened', 'example-dev', '{review-er}')`,
		f.orgID, hidden.ID, f.integ)
	f.must(200, f.put(f.ann, "review-er"))

	// Unrestricted: both rows.
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 2 {
		t.Fatalf("unrestricted: %+v", r)
	}
	if r := f.reviews(f.ann, "role=reviewer&team=HID"); len(r.Items) != 1 || r.Items[0].TeamKey != "HID" {
		t.Fatalf("team filter: %+v", r)
	}
	testdb.MakeRestricted(t, f.pool, f.orgID, f.annID, orb.ID)
	r := f.reviews(f.ann, "role=reviewer")
	if len(r.Items) != 1 || r.Items[0].IssueIdentifier != vis.Identifier {
		t.Fatalf("restricted: %+v", r)
	}
	for _, role := range []string{"reviewer", "author"} {
		hiddenR := f.do("GET", revPath+"?"+url.Values{"role": {role}, "team": {"HID"}}.Encode(), f.ann, nil)
		madeUp := f.do("GET", revPath+"?"+url.Values{"role": {role}, "team": {"ZZZ"}}.Encode(), f.ann, nil)
		if hiddenR.status != 404 || madeUp.status != 404 || strings.ReplaceAll(string(hiddenR.body), "HID", "ZZZ") != string(madeUp.body) {
			t.Fatalf("%s: hidden team %d %s, unknown %d %s", role, hiddenR.status, hiddenR.body, madeUp.status, madeUp.body)
		}
	}
	// The hidden title never shows, by the id of the team either.
	hid2 := f.do("GET", revPath+"?role=reviewer&team="+hid.ID.String(), f.ann, nil)
	if hid2.status != 404 || strings.Contains(string(hid2.body), "secret title") {
		t.Fatalf("by id: %d %s", hid2.status, hid2.body)
	}
}

// A row of another org never shows, even with the same handle (the claim is per connection and org).
func TestReviews_CrossOrg(t *testing.T) {
	f := newGAFixture(t)
	acmeID := f.newOrg("acme", "ACM")
	chen := f.user("chen")
	f.addMember(acmeID, chen.ID, "admin")
	tok, _ := f.newToken(chen.ID, tokenOpts{})
	acmeConn := f.otherConnection(acmeID, "https://github.com")
	const A = "/api/v1/orgs/acme"
	var is tracker.Issue
	f.must(http.StatusCreated, f.do("POST", A+"/issues", tok, map[string]any{"team": "ACM", "title": "acme work"})).json(t, &is)
	testdb.MustExec(t, f.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state, author, requested_reviewers)
		VALUES ($1, $2, $3, '1', 1, 'https://github.com/a/b/pull/1', 'acme pr', 'opened', 'example-dev', '{review-er}')`, acmeID, is.ID, acmeConn)
	f.must(200, f.do("PUT", A+"/me/git-accounts/"+acmeConn.String(), tok, map[string]any{"handle": "review-er"}))
	// In acme chen sees it; ann (an orbit member with the same handle) sees nothing of it in orbit.
	var got tracker.Reviews
	f.must(200, f.do("GET", A+"/me/reviews?role=reviewer", tok, nil)).json(t, &got)
	if len(got.Items) != 1 {
		t.Fatalf("acme: %+v", got)
	}
	f.must(200, f.put(f.ann, "review-er"))
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 0 {
		t.Fatalf("an acme row showed in orbit: %+v", r)
	}
	// Ann is no member of acme: the route is 404 there.
	expectCode(t, f.do("GET", A+"/me/reviews?role=reviewer", f.ann, nil), 404, "not_found")
}

// The backfill (the host's list answer) stores the requested reviewers, and a
// live event with a new list replaces them.
func TestReviews_BackfillReadsReviewers(t *testing.T) {
	g, h, gi, repo := tokenRepoEnv(t, 4242)
	is := g.createIssue(g.chen, map[string]any{"title": "backfilled"})
	g.setState(is.Identifier, "Todo")
	pr := hostPR(4242, 1, is.Identifier, "open", false, 1)
	pr["requested_reviewers"] = []any{map[string]any{"login": "Review-Er"}}
	pr["html_url"] = strings.Replace(pr["html_url"].(string), "https://github.example.com", h.Srv.URL, 1)
	h.pulls = map[int][]map[string]any{4242: {pr}}
	path := g.path(gi.ID, "/repos/"+repo.ID.String()+"/backfill")
	g.must(http.StatusOK, g.do("POST", path, g.chen, nil))
	read := func() string {
		var s string
		if err := g.pool.QueryRow(context.Background(), `SELECT array_to_string(requested_reviewers, ',') FROM mr_links WHERE issue_id = $1`, is.ID).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	if got := read(); got != "review-er" {
		t.Fatalf("backfilled reviewers = %q", got)
	}
	// The host dropped the request: a second backfill replaces the list.
	pr["requested_reviewers"] = []any{}
	pr["updated_at"] = "2026-10-20T09:02:00Z"
	g.must(http.StatusOK, g.do("POST", path, g.chen, nil))
	if got := read(); got != "" {
		t.Fatalf("after the host dropped the request: %q", got)
	}
	// LAUN-311: a backfill read is no news for an assignee: no outcome word.
	var n int
	if err := g.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE payload ? 'mrOutcome'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("backfill events with an outcome word = %d (%v)", n, err)
	}
}

// The same handle on another connection of ONE org does not match: the claim
// is per connection (T34 #3).
func TestReviews_OtherConnectionDoesNotMatch(t *testing.T) {
	f := newGAFixture(t)
	is := f.createIssue(f.chen, map[string]any{"title": "two connections"})
	connB := f.otherConnection(f.orgID, "https://ghe.example.com")
	testdb.MustExec(t, f.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state, author, requested_reviewers)
		VALUES ($1, $2, $3, '7', 7, 'https://ghe.example.com/a/b/pull/7', 'on B', 'opened', 'example-dev', '{review-er}')`, f.orgID, is.ID, connB)
	// Ann claims the handle on connection A only.
	f.must(200, f.put(f.ann, "review-er"))
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 0 || !r.HasLinkedAccount {
		t.Fatalf("a claim on A matched a reviewer on B: %+v", r)
	}
	// The same for the author role.
	f.must(200, f.put(f.bob, "example-dev"))
	if r := f.reviews(f.bob, "role=author&state=opened"); len(r.Items) != 0 {
		t.Fatalf("author claim on A matched a link on B: %+v", r)
	}
	// Claiming on B matches.
	f.must(200, f.do("PUT", gaPath+"/"+connB.String(), f.ann, map[string]any{"handle": "review-er"}))
	if r := f.reviews(f.ann, "role=reviewer"); len(r.Items) != 1 {
		t.Fatalf("claim on B: %+v", r)
	}
}

// At most 200 rows, newest first; one more row sets truncated.
func TestReviews_Cap(t *testing.T) {
	f := newGAFixture(t)
	is := f.createIssue(f.chen, map[string]any{"title": "many"})
	testdb.MustExec(t, f.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state, author, requested_reviewers, updated_at)
		SELECT $1, $2, $3, '9', n, 'https://github.com/a/b/pull/' || n, 'pr ' || n, 'opened', 'example-dev', '{review-er}', now() - n * interval '1 minute'
		FROM generate_series(1, 200) n`, f.orgID, is.ID, f.integ)
	f.must(200, f.put(f.ann, "review-er"))
	r := f.reviews(f.ann, "role=reviewer")
	if len(r.Items) != 200 || r.Truncated {
		t.Fatalf("200 rows: got %d truncated %v", len(r.Items), r.Truncated)
	}
	testdb.MustExec(t, f.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state, author, requested_reviewers, updated_at)
		VALUES ($1, $2, $3, '9', 201, 'https://github.com/a/b/pull/201', 'pr 201', 'opened', 'example-dev', '{review-er}', now() - interval '1 day')`, f.orgID, is.ID, f.integ)
	r = f.reviews(f.ann, "role=reviewer")
	if len(r.Items) != 200 || !r.Truncated {
		t.Fatalf("201 rows: got %d truncated %v", len(r.Items), r.Truncated)
	}
	if r.Items[0].Number != 1 {
		t.Fatalf("newest first: first is #%d", r.Items[0].Number)
	}
}

// GitLab end to end: a merge request webhook in, a row on the page out.
func TestReviews_GitLabHookToPage(t *testing.T) {
	e := newEnv(t)
	integ := e.glSetup("orbit", e.chen)
	ann := e.newHuman("ann", "ann@example.com", "member")
	tok, _ := e.newToken(ann.ID, tokenOpts{scopes: []string{"read", "write"}})
	e.must(200, e.do("PUT", gaPath+"/"+integ.String(), tok, map[string]any{"handle": "Review-Er"}))
	is := e.createIssue(e.chen, map[string]any{"title": "Fix login redirect"})
	e.setState(is.Identifier, "Todo")
	send := func(fixture string, reviewers ...string) {
		body := glFixture(t, fixture, naming(is.Identifier, ""))
		var m map[string]any
		if err := json.Unmarshal(body, &m); err != nil {
			t.Fatal(err)
		}
		list := []any{}
		for _, r := range reviewers {
			list = append(list, map[string]any{"id": 71, "username": r})
		}
		m["reviewers"] = list
		out, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), out), http.StatusOK)
	}
	send("mr_open.json", "review-er")
	var got tracker.Reviews
	e.must(200, e.do("GET", revPath+"?role=reviewer", tok, nil)).json(t, &got)
	if len(got.Items) != 1 || got.Items[0].Provider != "gitlab" || got.Items[0].IssueIdentifier != is.Identifier || got.Items[0].Number != 17 {
		t.Fatalf("page after the hook: %+v", got)
	}
	// The reviewer is taken off: the next update (a newer host time) empties the page.
	body := glFixture(t, "mr_update.json", naming(is.Identifier, ""))
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatal(err)
	}
	m["reviewers"] = []any{}
	m["object_attributes"].(map[string]any)["updated_at"] = "2030-01-01 00:00:00 UTC"
	out, _ := json.Marshal(m)
	e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), out), http.StatusOK)
	e.must(200, e.do("GET", revPath+"?role=reviewer", tok, nil)).json(t, &got)
	if len(got.Items) != 0 {
		t.Fatalf("page after the reviewer was removed: %+v", got)
	}
}
