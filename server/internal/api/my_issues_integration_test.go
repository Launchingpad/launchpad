package api

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-292 (decisions-T61): the My Issues filters createdBy, subscriber, involved and blocked, for a member who
// lost access to a team: the hidden team's issue never shows, whatever row of the caller points at it.
func TestMyIssuesFilters(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hid := f.hidden["issue"] // HID-1, the hidden issue (the fixture's chen made it)
	rita, ritaID := f.restricted, f.restrictedID
	list := func(tok, q string) []string {
		t.Helper()
		var p page[tracker.Issue]
		e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?"+q), tok, nil)).json(t, &p)
		out := identifiers(p.Items)
		slices.Sort(out)
		return out
	}
	want := func(name string, got []string, w ...string) {
		t.Helper()
		slices.Sort(w)
		if len(w) == 0 {
			w = []string{}
		}
		if !slices.Equal(got, w) {
			t.Errorf("%s: got %v, want %v", name, got, w)
		}
	}

	mine := e.createIssue(rita, map[string]any{"title": "rita made this", "team": testdb.TeamKey})
	other := e.createIssue(e.chen, map[string]any{"title": "chen made this", "team": testdb.TeamKey})
	blocker := e.createIssue(e.chen, map[string]any{"title": "the blocker", "team": testdb.TeamKey})

	// createdBy: me, a username; a creator row on the hidden issue does not show.
	mustExec(t, e, `UPDATE issues SET creator_id = $2 WHERE org_id = $1 AND team_id = $3`, e.orgID, ritaID, f.hidID)
	want("createdBy=me", list(rita, "createdBy=me"), mine.Identifier)
	want("createdBy=rita", list(rita, "createdBy=rita"), mine.Identifier)
	want("createdBy=nobody", list(rita, "createdBy=nobody"))
	if got := list(e.chen, "createdBy=rita"); !slices.Contains(got, hid) || !slices.Contains(got, mine.Identifier) {
		t.Errorf("an admin sees both: %v", got)
	}

	// subscriber=me: a stored subscribed row only; muted and removed rows do not count; hidden team: nothing.
	sub := f.orgPath("/issues/" + other.Identifier + "/subscription")
	e.must(http.StatusOK, e.do("PUT", sub, rita, map[string]any{"subscribed": true}))
	mustExec(t, e, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason)
		SELECT org_id, id, $2, 'subscribed', 'manual' FROM issues WHERE org_id = $1 AND team_id = $3
		ON CONFLICT (org_id, issue_id, user_id) DO UPDATE SET state = 'subscribed', reason = 'manual'`, e.orgID, ritaID, f.hidID)
	want("subscriber=me", list(rita, "subscriber=me"), other.Identifier)
	e.must(http.StatusOK, e.do("PUT", sub, rita, map[string]any{"subscribed": false}))
	want("muted", list(rita, "subscriber=me"))
	e.must(http.StatusOK, e.do("PUT", sub, rita, map[string]any{"subscribed": true}))
	e.must(http.StatusNoContent, e.do("DELETE", sub, rita, nil))
	want("removed", list(rita, "subscriber=me"))

	// involved=me: assigned, commented, mentioned; a comment or a mention on the hidden issue does not show.
	assigned := e.createIssue(e.chen, map[string]any{"title": "for rita", "team": testdb.TeamKey, "assignee": "rita"})
	commented := e.createIssue(e.chen, map[string]any{"title": "rita comments", "team": testdb.TeamKey})
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+commented.Identifier+"/comments"), rita, map[string]any{"body": "hello"}))
	mentioned := e.createIssue(e.chen, map[string]any{"title": "rita is mentioned", "team": testdb.TeamKey})
	mustExec(t, e, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'subscribed', 'mentioned')`,
		e.orgID, mentioned.ID, ritaID)
	mustExec(t, e, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason)
		SELECT org_id, id, $2, 'subscribed', 'mentioned' FROM issues WHERE org_id = $1 AND team_id = $3 ON CONFLICT DO NOTHING`, e.orgID, ritaID, f.hidID)
	mustExec(t, e, `INSERT INTO comments (org_id, issue_id, author_id, body) SELECT org_id, id, $2, 'x' FROM issues WHERE org_id = $1 AND team_id = $3`,
		e.orgID, ritaID, f.hidID)
	want("involved=me", list(rita, "involved=me"), assigned.Identifier, commented.Identifier, mentioned.Identifier)
	if got := list(rita, "involved=me&orderBy=updatedAt&limit=1"); len(got) != 1 {
		t.Errorf("limit: %v", got)
	}

	// A muted mention does not count.
	mustExec(t, e, `UPDATE issue_subscriptions SET state = 'muted' WHERE org_id = $1 AND issue_id = $2 AND user_id = $3`, e.orgID, mentioned.ID, ritaID)
	want("muted mention", list(rita, "involved=me"), assigned.Identifier, commented.Identifier)

	// blocked: an open blocker in a visible team counts; a hidden blocker does not; a done blocker does not.
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+blocker.Identifier+"/relations"), e.chen,
		map[string]any{"type": "blocks", "issue": other.Identifier}))
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+hid+"/relations"), e.chen,
		map[string]any{"type": "blocks", "issue": mine.Identifier}))
	want("blocked=true as rita", list(rita, "blocked=true"), other.Identifier)
	if got := list(e.chen, "blocked=true"); !slices.Contains(got, mine.Identifier) || !slices.Contains(got, other.Identifier) {
		t.Errorf("an admin sees both blocked: %v", got)
	}
	if got := list(rita, "blocked=false"); slices.Contains(got, other.Identifier) || !slices.Contains(got, mine.Identifier) {
		t.Errorf("blocked=false as rita: %v", got)
	}
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/issues/"+blocker.Identifier), e.chen, map[string]any{"state": "Done"}))
	want("blocker done", list(rita, "blocked=true"))
	// An archived open blocker does not count either.
	blocker2 := e.createIssue(e.chen, map[string]any{"title": "second blocker", "team": testdb.TeamKey})
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+blocker2.Identifier+"/relations"), e.chen,
		map[string]any{"type": "blocks", "issue": other.Identifier}))
	want("second blocker open", list(rita, "blocked=true"), other.Identifier)
	mustExec(t, e, `UPDATE issues SET archived_at = now() WHERE org_id = $1 AND id = $2`, e.orgID, blocker2.ID)
	want("archived blocker", list(rita, "blocked=true"))

	// An agent token: subscriber=me is an empty list, not an error.
	var ap page[tracker.Issue]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?subscriber=me"), e.claude, nil)).json(t, &ap)
	if len(ap.Items) != 0 {
		t.Errorf("an agent has no subscriptions: %v", identifiers(ap.Items))
	}

	// Bad values are 400; the answer for another org's member holds none of these rows.
	for _, q := range []string{"subscriber=you", "involved=chen", "blocked=maybe"} {
		e.must(http.StatusBadRequest, e.do("GET", f.orgPath("/issues?"+q), rita, nil))
	}
	for _, q := range []string{"createdBy=me", "subscriber=me", "involved=me", "blocked=true"} {
		e.must(http.StatusNotFound, e.do("GET", f.orgPath("/issues?"+q), f.outsider, nil))
	}
}

// LAUN-292: involved=me and a change request the caller's linked handle wrote (T57 #1: a claim that picks rows).
func TestMyIssuesInvolvedGitHandle(t *testing.T) {
	f := newGAFixture(t)
	insert := func(issue uuid.UUID, integ uuid.UUID, n int, author string) {
		t.Helper()
		testdb.MustExec(t, f.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state, author)
			VALUES ($1, $2, $3, 'r', $4, 'https://example.com/pr', 'pr', 'opened', $5)`, f.orgID, issue, integ, n, author)
	}
	list := func(tok string) []string {
		t.Helper()
		var p page[tracker.Issue]
		f.must(http.StatusOK, f.do("GET", O+"/issues?involved=me", tok, nil)).json(t, &p)
		out := identifiers(p.Items)
		slices.Sort(out)
		return out
	}
	same := f.createIssue(f.chen, map[string]any{"title": "same connection", "team": testdb.TeamKey})
	otherConn := f.createIssue(f.chen, map[string]any{"title": "other connection", "team": testdb.TeamKey})
	kelvin := f.createIssue(f.chen, map[string]any{"title": "non-ascii author", "team": testdb.TeamKey})
	connB := f.otherConnection(f.orgID, "https://ghe.example.com")
	f.must(200, f.put(f.ann, "kay-dev"))
	insert(same.ID, f.integ, 1, "Kay-Dev")        // the same handle, any case
	insert(otherConn.ID, connB, 2, "kay-dev")     // a connection ann did not claim on
	insert(kelvin.ID, f.integ, 3, "\u212Aay-dev") // lower() would fold this to kay-dev
	if got := list(f.ann); !slices.Equal(got, []string{same.Identifier}) {
		t.Fatalf("got %v, want only %s", got, same.Identifier)
	}
	// Someone with no claim gets none of them.
	if got := list(f.bob); len(got) != 0 {
		t.Fatalf("bob: %v", got)
	}

	// A hidden team: ann loses access, the row is gone from her answer.
	var hid tracker.Team
	f.must(http.StatusCreated, f.do("POST", O+"/teams", f.chen, map[string]any{"key": "HID", "name": "Hidden"})).json(t, &hid)
	hidden := f.createIssue(f.chen, map[string]any{"title": "hidden pr", "team": "HID"})
	insert(hidden.ID, f.integ, 4, "kay-dev")
	if got := list(f.ann); !slices.Contains(got, hidden.Identifier) {
		t.Fatalf("an all-teams member sees it: %v", got)
	}
	orb, err := f.q.GetTeamByKeySystem(context.Background(), dbq.GetTeamByKeySystemParams{OrgID: f.orgID, Key: testdb.TeamKey})
	if err != nil {
		t.Fatal(err)
	}
	testdb.MakeRestricted(t, f.pool, f.orgID, f.annID, orb.ID)
	if got := list(f.ann); slices.Contains(got, hidden.Identifier) || !slices.Contains(got, same.Identifier) {
		t.Fatalf("restricted: %v", got)
	}
}
