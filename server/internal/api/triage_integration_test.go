package api

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/storage"
	"devops/internal/storage/storagetest"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-281 (decisions-T94): the Triage inbox through the API.

func (e *env) triageIssue(title string) tracker.Issue {
	e.t.Helper()
	return e.createIssue(e.chen, map[string]any{"title": title, "state": "Triage"})
}

func (e *env) issueState(ident string) string {
	e.t.Helper()
	var is tracker.Issue
	e.must(200, e.do("GET", O+"/issues/"+ident, e.chen, nil)).json(e.t, &is)
	return is.State.Name
}

func (e *env) triageList(token, query string) []string {
	e.t.Helper()
	var page struct{ Items []tracker.Issue }
	e.must(200, e.do("GET", O+"/issues?team=ORB&stateType=triage"+query, token, nil)).json(e.t, &page)
	out := []string{}
	for _, it := range page.Items {
		out = append(out, it.Identifier)
	}
	return out
}

func (e *env) commentBodies(ident string) []string {
	e.t.Helper()
	var page struct{ Items []tracker.Comment }
	e.must(200, e.do("GET", O+"/issues/"+ident+"/comments", e.chen, nil)).json(e.t, &page)
	out := []string{}
	for _, c := range page.Items {
		out = append(out, c.Body)
	}
	return out
}

func has(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func TestTriage_AcceptDeclineDuplicate(t *testing.T) {
	e := newEnv(t)
	acc := e.triageIssue("to accept")
	dec := e.triageIssue("to decline")
	dup := e.triageIssue("to merge")
	orig := e.createIssue(e.chen, map[string]any{"title": "the original"})
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/comments", e.chen, map[string]any{"body": "stays on the duplicate"}))

	// Accept with a comment: the default state (Backlog), a comment, a timeline row.
	var got tracker.Issue
	e.must(200, e.do("POST", O+"/issues/"+acc.Identifier+"/triage", e.chen, map[string]any{"action": "accept", "comment": "looks real"})).json(t, &got)
	if got.State.Name != "Backlog" {
		t.Fatalf("accepted into %q", got.State.Name)
	}
	if cs := e.commentBodies(acc.Identifier); len(cs) != 1 || cs[0] != "looks real" {
		t.Fatalf("comments %+v", e.commentBodies(acc.Identifier))
	}
	var act struct{ Items []tracker.Activity }
	e.must(200, e.do("GET", O+"/issues/"+acc.Identifier+"/activity", e.chen, nil)).json(t, &act)
	found := false
	for _, a := range act.Items {
		if a.Kind == "triage" {
			found = true
			if strings.Contains(string(a.To), "looks real") || !strings.Contains(string(a.To), "accepted") {
				t.Fatalf("triage row %s", a.To)
			}
		}
	}
	if !found {
		t.Fatalf("no triage activity row: %+v", act.Items)
	}
	// The last event of the transaction is the issue.updated of the move.
	var last string
	if err := e.pool.QueryRow(context.Background(), `SELECT type FROM events ORDER BY seq DESC LIMIT 1`).Scan(&last); err != nil || last != "issue.updated" {
		t.Fatalf("last event %q (%v)", last, err)
	}
	// A repeat is a conflict: the issue is not in Triage any more.
	expectCode(t, e.do("POST", O+"/issues/"+acc.Identifier+"/triage", e.chen, map[string]any{"action": "accept"}), 409, "conflict")

	// Decline: the Canceled state.
	e.must(200, e.do("POST", O+"/issues/"+dec.Identifier+"/triage", e.claude, map[string]any{"action": "decline", "comment": "out of scope"})).json(t, &got)
	if got.State.Name != "Canceled" || got.CanceledAt == nil {
		t.Fatalf("declined into %q", got.State.Name)
	}

	// Duplicate: a relation, the Duplicate state, nothing moved.
	e.must(200, e.do("POST", O+"/issues/"+dup.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": orig.Identifier})).json(t, &got)
	if got.State.Name != "Duplicate" {
		t.Fatalf("merged into %q", got.State.Name)
	}
	var rels tracker.Relations
	e.must(200, e.do("GET", O+"/issues/"+dup.Identifier+"/relations", e.chen, nil)).json(t, &rels)
	if len(rels.DuplicateOf) != 1 || rels.DuplicateOf[0].Issue.Identifier != orig.Identifier {
		t.Fatalf("relations %+v", rels)
	}
	if cs := e.commentBodies(dup.Identifier); len(cs) != 1 {
		t.Fatalf("comments moved: %+v", cs)
	}
	if cs := e.commentBodies(orig.Identifier); len(cs) != 0 {
		t.Fatalf("the original got comments: %+v", cs)
	}
	if e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'duplicate_of'`) != 1 {
		t.Fatal("relation count")
	}
}

func TestTriage_Refusals(t *testing.T) {
	e := newEnv(t)
	in := e.triageIssue("in triage")
	other := e.createIssue(e.chen, map[string]any{"title": "elsewhere"}) // Backlog
	base := O + "/issues/" + in.Identifier + "/triage"
	expectCode(t, e.do("POST", O+"/issues/"+other.Identifier+"/triage", e.chen, map[string]any{"action": "accept"}), 409, "conflict")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "snooze"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "duplicate"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "accept", "duplicateOf": other.Identifier}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "duplicate", "duplicateOf": in.Identifier}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "duplicate", "duplicateOf": "ORB-999"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "accept", "version": in.Version + 5}), 409, "version_conflict")
	if e.issueState(in.Identifier) != "Triage" || e.countRows(`SELECT count(*) FROM comments`) != 0 || e.countRows(`SELECT count(*) FROM issue_relations`) != 0 {
		t.Fatal("a refused action changed something")
	}
	// A duplicate of a duplicate is refused: name the original.
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	mid := e.triageIssue("mid")
	e.must(200, e.do("POST", O+"/issues/"+mid.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": orig.Identifier}))
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "duplicate", "duplicateOf": mid.Identifier}), 400, "validation_failed")
	// An archived issue: restore it first.
	arch := e.createIssue(e.chen, map[string]any{"title": "arch", "state": "Triage"})
	e.testArchive(arch.ID.String())
	expectCode(t, e.do("POST", O+"/issues/"+arch.Identifier+"/triage", e.chen, map[string]any{"action": "accept"}), 409, "conflict")
	// A read-only token cannot decide.
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("POST", base, ro, map[string]any{"action": "accept"}), 403, "insufficient_scope")
}

// testArchive archives an issue by SQL (the API archives only closed issues).
func (e *env) testArchive(id string) {
	e.t.Helper()
	testdb.MustExec(e.t, e.pool, `UPDATE issues SET archived_at = now() WHERE id = $1`, id)
}

func TestTriage_AcceptStateFallbacks(t *testing.T) {
	e := newEnv(t)
	// The team default points at Triage: the first backlog state takes the issue.
	var st struct{ Items []tracker.WorkflowState }
	e.must(200, e.do("GET", O+"/teams/ORB/states", e.chen, nil)).json(t, &st)
	var triageID string
	for _, s := range st.Items {
		if s.Type == "triage" {
			triageID = s.ID.String()
		}
	}
	e.must(200, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"defaultStateId": triageID}))
	is := e.triageIssue("fallback")
	var got tracker.Issue
	e.must(200, e.do("POST", O+"/issues/"+is.Identifier+"/triage", e.chen, map[string]any{"action": "accept"})).json(t, &got)
	if got.State.Name != "Backlog" {
		t.Fatalf("fell back to %q", got.State.Name)
	}
}

func TestTriage_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.triageIssue("orbit triage")
	other := e.createIssue(e.chen, map[string]any{"title": "orbit other"})
	acme := "/api/v1/orgs/acme/issues/" + is.ID.String()
	expectCode(t, e.do("POST", acme+"/triage", tok, map[string]any{"action": "accept"}), 404, "not_found")
	expectCode(t, e.do("PUT", acme+"/triage/snooze", tok, map[string]any{"untilActivity": true}), 404, "not_found")
	expectCode(t, e.do("DELETE", acme+"/triage/snooze", tok, nil), 404, "not_found")
	// A body reference to another org's issue is 400, as an unknown one.
	var acmeIssue tracker.Issue
	e.must(201, e.do("POST", "/api/v1/orgs/acme/issues", tok, map[string]any{"title": "acme issue", "team": "ACM"})).json(t, &acmeIssue)
	expectCode(t, e.do("POST", O+"/issues/"+is.Identifier+"/triage", tok, map[string]any{"action": "duplicate", "duplicateOf": acmeIssue.ID.String()}), 400, "validation_failed")
	_ = other
	if e.issueState(is.Identifier) != "Triage" || e.countRows(`SELECT count(*) FROM triage_snoozes`) != 0 {
		t.Fatal("a cross-org call changed something")
	}
}

func TestTriage_SnoozeFlow(t *testing.T) {
	e := newEnv(t)
	a := e.triageIssue("snooze me")
	b := e.triageIssue("leave me")
	events := e.countRows(`SELECT count(*) FROM events`)
	path := O + "/issues/" + a.Identifier + "/triage/snooze"

	expectCode(t, e.do("PUT", path, e.chen, map[string]any{}), 400, "validation_failed")
	var sn tracker.TriageSnooze
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"untilActivity": true})).json(t, &sn)
	if !sn.UntilActivity || sn.Until != nil {
		t.Fatalf("%+v", sn)
	}
	if e.countRows(`SELECT count(*) FROM events`) != events {
		t.Fatal("a snooze emitted an event")
	}
	// Hidden from the snoozer, shown to everyone else.
	if l := e.triageList(e.chen, "&triageSnoozed=hide"); has(l, a.Identifier) || !has(l, b.Identifier) {
		t.Fatalf("hide: %v", l)
	}
	if l := e.triageList(e.chen, "&triageSnoozed=only"); !has(l, a.Identifier) || has(l, b.Identifier) {
		t.Fatalf("only: %v", l)
	}
	if l := e.triageList(e.chen, ""); !has(l, a.Identifier) {
		t.Fatalf("no filter: %v", l)
	}
	// Another member's list is not affected (a private row).
	hid := testdb.AddMember(t, e.pool, e.orgID, "hank", "member")
	hank, _ := e.newToken(hid, tokenOpts{})
	if l := e.triageList(hank, "&triageSnoozed=hide"); !has(l, a.Identifier) {
		t.Fatalf("hank: %v", l)
	}
	// The snoozer's own comment does not wake it; another person's does.
	e.must(201, e.do("POST", O+"/issues/"+a.Identifier+"/comments", e.chen, map[string]any{"body": "note to self"}))
	if l := e.triageList(e.chen, "&triageSnoozed=hide"); has(l, a.Identifier) {
		t.Fatalf("own comment woke it: %v", l)
	}
	e.must(201, e.do("POST", O+"/issues/"+a.Identifier+"/comments", hank, map[string]any{"body": "more detail"}))
	if l := e.triageList(e.chen, "&triageSnoozed=hide"); !has(l, a.Identifier) {
		t.Fatalf("another's comment did not wake it: %v", l)
	}
	// Unsnooze twice: 204 both times.
	e.must(204, e.do("DELETE", path, e.chen, nil))
	e.must(204, e.do("DELETE", path, e.chen, nil))
	if e.countRows(`SELECT count(*) FROM triage_snoozes`) != 0 {
		t.Fatal("row left")
	}
	// A snooze of an issue not in Triage is a conflict.
	other := e.createIssue(e.chen, map[string]any{"title": "backlog"})
	expectCode(t, e.do("PUT", O+"/issues/"+other.Identifier+"/triage/snooze", e.chen, map[string]any{"untilActivity": true}), 409, "conflict")
	// A decision clears every member's snooze.
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"untilActivity": true}))
	e.must(200, e.do("PUT", path, hank, map[string]any{"untilActivity": true}))
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/triage", e.chen, map[string]any{"action": "accept"}))
	if e.countRows(`SELECT count(*) FROM triage_snoozes`) != 0 {
		t.Fatal("snoozes of a decided issue stay")
	}
	expectCode(t, e.do("GET", O+"/issues?triageSnoozed=maybe", e.chen, nil), 400, "validation_failed")
}

func TestTriage_SnoozeUntilTimeAndBounds(t *testing.T) {
	var mu sync.Mutex
	now := time.Now()
	e := newEnvWith(t, envOpts{now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }})
	a := e.triageIssue("timed")
	path := O + "/issues/" + a.Identifier + "/triage/snooze"
	expectCode(t, e.do("PUT", path, e.chen, map[string]any{"until": now.Add(-time.Hour)}), 400, "validation_failed")
	expectCode(t, e.do("PUT", path, e.chen, map[string]any{"until": now.Add(400 * 24 * time.Hour)}), 400, "validation_failed")
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"until": now.Add(2 * time.Hour)}))
	if l := e.triageList(e.chen, "&triageSnoozed=hide"); has(l, a.Identifier) {
		t.Fatalf("still shown: %v", l)
	}
	mu.Lock()
	now = now.Add(3 * time.Hour)
	mu.Unlock()
	if l := e.triageList(e.chen, "&triageSnoozed=hide"); !has(l, a.Identifier) {
		t.Fatalf("not back after until: %v", l)
	}
	// Both fields: it ends at the first of the two (activity here).
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"until": now.Add(5 * time.Hour), "untilActivity": true}))
	e.must(201, e.do("POST", O+"/issues/"+a.Identifier+"/comments", e.claude, map[string]any{"body": "ping"}))
	if l := e.triageList(e.chen, "&triageSnoozed=hide"); !has(l, a.Identifier) {
		t.Fatalf("activity did not end the snooze: %v", l)
	}
}

func TestTriage_SnoozeAgentsRefused(t *testing.T) {
	e := newEnv(t)
	a := e.triageIssue("agent")
	path := O + "/issues/" + a.Identifier + "/triage/snooze"
	expectCode(t, e.do("PUT", path, e.claude, map[string]any{"untilActivity": true}), 403, "forbidden")
	expectCode(t, e.do("DELETE", path, e.claude, nil), 403, "forbidden")
	expectCode(t, e.do("GET", O+"/issues?triageSnoozed=hide", e.claude, nil), 403, "forbidden")
	if e.countRows(`SELECT count(*) FROM triage_snoozes`) != 0 {
		t.Fatal("an agent snoozed")
	}
	// The counts are readable by an agent, without snoozes.
	var c struct{ Items []tracker.TriageCount }
	e.must(200, e.do("GET", O+"/triage/counts", e.claude, nil)).json(t, &c)
	if len(c.Items) != 1 || c.Items[0].Count != 1 || c.Items[0].Snoozed != 0 {
		t.Fatalf("%+v", c.Items)
	}
}

func TestTriage_SnoozeCap(t *testing.T) {
	e := newEnv(t)
	a := e.triageIssue("one too many")
	chen := e.user("chen")
	// 500 rows for chen, on 500 other issues (inserted directly).
	testdb.MustExec(t, e.pool, `
		WITH ins AS (
		  INSERT INTO issues (org_id, team_id, number, title, state_id, creator_id)
		  SELECT i.org_id, i.team_id, 1000 + g, 'cap ' || g, i.state_id, i.creator_id FROM issues i, generate_series(1, 500) g WHERE i.id = $2
		  RETURNING org_id, id)
		INSERT INTO triage_snoozes (org_id, user_id, issue_id, until_activity) SELECT org_id, $1, id, true FROM ins`, chen.ID, a.ID)
	expectCode(t, e.do("PUT", O+"/issues/"+a.Identifier+"/triage/snooze", e.chen, map[string]any{"untilActivity": true}), 400, "validation_failed")
}

func TestTriage_CountsRespectTeamAccess(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	e.createIssue(e.chen, map[string]any{"title": "orb triage", "state": "Triage"})
	e.createIssue(e.chen, map[string]any{"title": "orb two", "state": "Triage"})
	hiddenIssue := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "hid triage", "state": "Triage"})
	e.createIssue(e.chen, map[string]any{"title": "not triage"})

	var all struct{ Items []tracker.TriageCount }
	e.must(200, e.do("GET", O+"/triage/counts", e.chen, nil)).json(t, &all)
	if len(all.Items) != 2 {
		t.Fatalf("admin sees %+v", all.Items)
	}
	// A snooze lowers count and raises snoozed.
	orb := e.createIssue(e.chen, map[string]any{"title": "snoozed one", "state": "Triage"})
	e.must(200, e.do("PUT", O+"/issues/"+orb.Identifier+"/triage/snooze", e.chen, map[string]any{"untilActivity": true}))
	e.must(200, e.do("GET", O+"/triage/counts", e.chen, nil)).json(t, &all)
	var orbRow *tracker.TriageCount
	for i := range all.Items {
		if all.Items[i].Count+all.Items[i].Snoozed == 3 {
			orbRow = &all.Items[i]
		}
	}
	if orbRow == nil || orbRow.Count != 2 || orbRow.Snoozed != 1 {
		t.Fatalf("%+v", all.Items)
	}

	// A restricted member sees the ORB row only, and cannot act on the hidden team's issue.
	var orbTeam, hidTeam string
	e.must(200, e.do("GET", O+"/teams/ORB", e.chen, nil))
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE key = 'ORB'`).Scan(&orbTeam); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE key = 'HID'`).Scan(&hidTeam); err != nil {
		t.Fatal(err)
	}
	rid := testdb.AddMember(t, e.pool, e.orgID, "rita", "member")
	var orbID = orbTeam
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, rid)
	testdb.MustExec(t, e.pool, `INSERT INTO team_members (org_id, user_id, team_id) VALUES ($1, $2, $3)`, e.orgID, rid, orbID)
	rita, _ := e.newToken(rid, tokenOpts{})
	var res resp
	res = e.do("GET", O+"/triage/counts", rita, nil)
	if res.status != http.StatusOK || strings.Contains(string(res.body), hidTeam) {
		t.Fatalf("restricted counts: %d %s", res.status, res.body)
	}
	expectCode(t, e.do("POST", O+"/issues/"+hiddenIssue.Identifier+"/triage", rita, map[string]any{"action": "accept"}), 404, "not_found")
	expectCode(t, e.do("PUT", O+"/issues/"+hiddenIssue.Identifier+"/triage/snooze", rita, map[string]any{"untilActivity": true}), 404, "not_found")
	if e.issueState(hiddenIssue.Identifier) != "Triage" {
		t.Fatal("the hidden issue moved")
	}
}

func TestTriage_Idempotency(t *testing.T) {
	e := newEnv(t)
	a := e.triageIssue("replay")
	body := map[string]any{"action": "accept", "comment": "once"}
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/triage", e.chen, body, "Idempotency-Key", "triage-replay-1"))
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/triage", e.chen, body, "Idempotency-Key", "triage-replay-1"))
	if n := e.countRows(`SELECT count(*) FROM comments`); n != 1 {
		t.Fatalf("a replay posted %d comments", n)
	}
}

// T20 #43: a restricted viewer must not read the identifier or title of a hidden original.
func TestTriage_ActivityRedactsHiddenOriginal(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	secret := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "secret original title"})
	is := e.triageIssue("visible duplicate")
	e.must(200, e.do("POST", O+"/issues/"+is.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": secret.Identifier}))

	var orbID string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE key = 'ORB'`).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	rid := testdb.AddMember(t, e.pool, e.orgID, "rita", "member")
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, rid)
	testdb.MustExec(t, e.pool, `INSERT INTO team_members (org_id, user_id, team_id) VALUES ($1, $2, $3)`, e.orgID, rid, orbID)
	rita, _ := e.newToken(rid, tokenOpts{})

	read := func(tok string) string {
		res := e.must(200, e.do("GET", O+"/issues/"+is.Identifier+"/activity", tok, nil))
		return string(res.body)
	}
	body := read(rita)
	if strings.Contains(body, secret.Identifier) || strings.Contains(body, "secret original title") || strings.Contains(body, secret.ID.String()) {
		t.Fatalf("a restricted viewer reads the hidden original: %s", body)
	}
	if !strings.Contains(body, `"duplicate"`) || !strings.Contains(body, `"of":null`) {
		t.Fatalf("the action stays and of is null: %s", body)
	}
	if admin := read(e.chen); !strings.Contains(admin, secret.Identifier) {
		t.Fatalf("an admin lost the original: %s", admin)
	}
}

func TestTriage_ChainsNeverForm(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.triageIssue("a"), e.triageIssue("b"), e.triageIssue("c")
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": b.Identifier}))
	// The original of a duplicate cannot be named as a duplicate target: name the original.
	expectCode(t, e.do("POST", O+"/issues/"+c.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": a.Identifier}), 400, "validation_failed")
	if e.issueState(c.Identifier) != "Triage" {
		t.Fatal("a refused action moved an issue")
	}
}

// LAUN-377 (T121 #8): the original is itself triaged as a duplicate: earlier duplicates follow it.
func TestTriage_ChainRepoint(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.triageIssue("a"), e.triageIssue("b"), e.triageIssue("c")
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": b.Identifier}))
	e.must(200, e.do("POST", O+"/issues/"+b.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": c.Identifier}))
	if n := e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'duplicate_of' AND related_issue_id = $1`, c.ID); n != 2 {
		t.Fatalf("relations to the new original: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'duplicate_of' AND related_issue_id = $1`, b.ID); n != 0 {
		t.Fatalf("relations still to the middle issue: %d", n)
	}
	// The old original is a duplicate of the new one: it cannot be targeted as one.
	d := e.triageIssue("d")
	expectCode(t, e.do("POST", O+"/issues/"+d.Identifier+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": b.Identifier}), 400, "validation_failed")
	// An undo of the re-pointing action is refused (it changed other rows).
	expectCode(t, e.do("POST", O+"/issues/"+b.Identifier+"/triage", e.chen, map[string]any{"action": "undo"}), 409, "conflict")
}

func TestTriage_CarryOver(t *testing.T) {
	store := storagetest.New(t)
	e := newEnvWith(t, envOpts{store: store})
	dup := e.triageIssue("dup")
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	other := e.createIssue(e.chen, map[string]any{"title": "other"})
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/comments", e.chen, map[string]any{"body": "first"}))
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/comments", e.claude, map[string]any{"body": "second"}))
	file := e.attachFile(e.chen, dup.Identifier, "shot.png")
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/attachments", e.chen, map[string]any{"kind": "link", "url": "https://example.com/x", "title": "doc"}))
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/relations", e.chen, map[string]any{"type": "related", "issue": other.Identifier}))
	testdb.MustExec(t, e.pool, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason)
		SELECT org_id, id, $2, 'subscribed', 'manual' FROM issues WHERE id = $1`, dup.ID, e.user("chen").ID)

	base := O + "/issues/" + dup.Identifier + "/triage"
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "duplicate", "duplicateOf": orig.Identifier, "carryOver": []string{"mail"}}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/issues/"+e.triageIssue("x").Identifier+"/triage", e.chen, map[string]any{"action": "accept", "carryOver": []string{"comments"}}), 400, "validation_failed")
	e.must(200, e.do("POST", base, e.chen, map[string]any{"action": "duplicate", "duplicateOf": orig.Identifier,
		"carryOver": []string{"comments", "attachments", "relations", "followers"}}))

	if cs := e.commentBodies(orig.Identifier); len(cs) != 2 {
		t.Fatalf("copied comments %v", cs)
	}
	if cs := e.commentBodies(dup.Identifier); len(cs) != 2 {
		t.Fatalf("the duplicate lost comments %v", cs)
	}
	if n := e.countRows(`SELECT count(*) FROM comments c JOIN comments d ON d.body = c.body AND d.author_id = c.author_id AND d.created_at = c.created_at
		WHERE c.issue_id = $1 AND d.issue_id = $2`, dup.ID, orig.ID); n != 2 {
		t.Fatalf("author and time not kept: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM attachments WHERE issue_id = $1`, orig.ID); n != 2 {
		t.Fatalf("attachments %d", n)
	}
	var key string
	if err := e.pool.QueryRow(context.Background(), `SELECT object_key FROM attachments WHERE issue_id = $1 AND kind = 'file'`, orig.ID).Scan(&key); err != nil {
		t.Fatal(err)
	}
	if key == "" || e.countRows(`SELECT count(*) FROM attachments WHERE object_key = $1`, key) != 1 {
		t.Fatal("the copy must own its object key")
	}
	if _, err := store.Head(context.Background(), key); err != nil {
		t.Fatalf("copied object missing: %v", err)
	}
	// A delete of the original's file leaves the duplicate's object.
	var cp tracker.Attachment
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM attachments WHERE issue_id = $1 AND kind = 'file'`, orig.ID).Scan(&cp.ID); err != nil {
		t.Fatal(err)
	}
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/attachments/"+cp.ID.String(), e.chen, nil))
	var oldKey string
	if err := e.pool.QueryRow(context.Background(), `SELECT object_key FROM attachments WHERE id = $1`, file.ID).Scan(&oldKey); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Head(context.Background(), oldKey); err != nil {
		t.Fatalf("the duplicate's object was removed: %v", err)
	}
	var rels tracker.Relations
	e.must(200, e.do("GET", O+"/issues/"+orig.Identifier+"/relations", e.chen, nil)).json(t, &rels)
	if len(rels.Related) != 1 || rels.Related[0].Issue.Identifier != other.Identifier {
		t.Fatalf("relations %+v", rels)
	}
	if e.countRows(`SELECT count(*) FROM issue_subscriptions WHERE issue_id = $1 AND user_id = $2 AND state = 'subscribed'`, orig.ID, e.user("chen").ID) != 1 {
		t.Fatal("follower not carried")
	}
	// No notification came from the copied comments.
	if e.countRows(`SELECT count(*) FROM events WHERE type = 'comment.created' AND entity_id IN (SELECT id FROM comments WHERE issue_id = $1)`, orig.ID) != 0 {
		t.Fatal("a copied comment emitted an event")
	}
	// Carry-over blocks the undo (it would delete copies).
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"action": "undo"}), 409, "conflict")
}

func TestTriage_Undo(t *testing.T) {
	e := newEnv(t)
	a := e.triageIssue("a")
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	pa := O + "/issues/" + a.Identifier + "/triage"
	expectCode(t, e.do("POST", pa, e.chen, map[string]any{"action": "undo"}), 409, "conflict") // nothing to undo
	expectCode(t, e.do("POST", pa, e.chen, map[string]any{"action": "undo", "comment": "x"}), 400, "validation_failed")
	e.must(200, e.do("POST", pa, e.chen, map[string]any{"action": "accept"}))
	// Only the person who acted.
	expectCode(t, e.do("POST", pa, e.claude, map[string]any{"action": "undo"}), 403, "forbidden")
	var got tracker.Issue
	e.must(200, e.do("POST", pa, e.chen, map[string]any{"action": "undo"})).json(t, &got)
	if got.State.Name != "Triage" {
		t.Fatalf("undo left %q", got.State.Name)
	}
	expectCode(t, e.do("POST", pa, e.chen, map[string]any{"action": "undo"}), 409, "conflict") // already undone
	// The issue can be decided again.
	e.must(200, e.do("POST", pa, e.chen, map[string]any{"action": "decline"}))
	// A later state change blocks the undo.
	e.must(200, e.do("PATCH", O+"/issues/"+a.Identifier, e.chen, map[string]any{"state": "Backlog"}))
	expectCode(t, e.do("POST", pa, e.chen, map[string]any{"action": "undo"}), 409, "conflict")

	// A duplicate: the relation goes, the issue returns to Triage, the original stays.
	d := e.triageIssue("d")
	pd := O + "/issues/" + d.Identifier + "/triage"
	e.must(200, e.do("POST", pd, e.chen, map[string]any{"action": "duplicate", "duplicateOf": orig.Identifier}))
	e.must(200, e.do("POST", pd, e.chen, map[string]any{"action": "undo"}))
	if e.issueState(d.Identifier) != "Triage" || e.countRows(`SELECT count(*) FROM issue_relations`) != 0 {
		t.Fatal("undo of a duplicate left a relation or the state")
	}
	var last string
	if err := e.pool.QueryRow(context.Background(), `SELECT type FROM events ORDER BY seq DESC LIMIT 1`).Scan(&last); err != nil || last != "issue.updated" {
		t.Fatalf("last event %q (%v)", last, err)
	}
	// Cross-org: another org's issue is a 404.
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, e.user("chen").ID, "admin")
	tok, _ := e.newToken(e.user("chen").ID, tokenOpts{})
	expectCode(t, e.do("POST", "/api/v1/orgs/acme/issues/"+d.Identifier+"/triage", tok, map[string]any{"action": "undo"}), 404, "not_found")
}

func TestTriage_WokenSnoozeGoesToTop(t *testing.T) {
	var mu sync.Mutex
	now := time.Now()
	e := newEnvWith(t, envOpts{now: func() time.Time { mu.Lock(); defer mu.Unlock(); return now }})
	a := e.triageIssue("a: snoozed first")
	b := e.triageIssue("b")
	e.must(200, e.do("PUT", O+"/issues/"+a.Identifier+"/triage/snooze", e.chen, map[string]any{"until": now.Add(2 * time.Hour)}))
	mu.Lock()
	now = now.Add(3 * time.Hour)
	mu.Unlock()
	// A was last edited before B; the clock woke it later than B's edit: A leads.
	l := e.triageList(e.chen, "&triageSnoozed=hide&orderBy=updatedAt")
	if len(l) != 2 || l[0] != a.Identifier || l[1] != b.Identifier {
		t.Fatalf("order %v", l)
	}
	// Without the snooze parameter the order is the plain one.
	if l := e.triageList(e.chen, "&orderBy=updatedAt"); l[0] != b.Identifier {
		t.Fatalf("plain order %v", l)
	}
	// Paging by cursor keeps the order.
	var page struct {
		Items      []tracker.Issue
		NextCursor *string
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&stateType=triage&triageSnoozed=hide&orderBy=updatedAt&limit=1", e.chen, nil)).json(t, &page)
	if len(page.Items) != 1 || page.NextCursor == nil || page.Items[0].Identifier != a.Identifier {
		t.Fatalf("page 1 %+v", page)
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&stateType=triage&triageSnoozed=hide&orderBy=updatedAt&limit=1&cursor="+*page.NextCursor, e.chen, nil)).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].Identifier != b.Identifier {
		t.Fatalf("page 2 %+v", page)
	}
}

func TestTriage_ConcurrentDecisions(t *testing.T) {
	e := newEnv(t)
	// Two decisions on one issue: exactly one wins, the other is a conflict.
	for _, pair := range [][2]string{{"accept", "decline"}, {"accept", "accept"}} {
		is := e.triageIssue("race " + pair[0] + pair[1])
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i := range pair {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := e.request("POST", O+"/issues/"+is.Identifier+"/triage", e.chen, map[string]any{"action": pair[i]})
				if err != nil {
					t.Error(err)
					return
				}
				codes[i] = r.status
			}()
		}
		wg.Wait()
		if !((codes[0] == 200 && codes[1] == 409) || (codes[0] == 409 && codes[1] == 200)) {
			t.Fatalf("%v: statuses %v", pair, codes)
		}
		if n := e.countRows(`SELECT count(*) FROM issue_activity WHERE issue_id = $1 AND kind = 'triage'`, is.ID); n != 1 {
			t.Fatalf("%d triage rows", n)
		}
	}
	// A to B and B to A at once: never a cycle, never a 500; the loser is a refusal or a 503 retry.
	a, b := e.triageIssue("ab-a"), e.triageIssue("ab-b")
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i, p := range [][2]string{{a.Identifier, b.Identifier}, {b.Identifier, a.Identifier}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := e.request("POST", O+"/issues/"+p[0]+"/triage", e.chen, map[string]any{"action": "duplicate", "duplicateOf": p[1]})
			if err != nil {
				t.Error(err)
				return
			}
			codes[i] = r.status
		}()
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		switch c {
		case 200:
			ok++
		case 400, 409, 503:
		default:
			t.Fatalf("statuses %v", codes)
		}
	}
	if ok != 1 || e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'duplicate_of'`) != 1 {
		t.Fatalf("statuses %v, relations %d", codes, e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'duplicate_of'`))
	}
}

func TestTriage_InertSnoozesAndPlainMove(t *testing.T) {
	e := newEnv(t)
	a := e.triageIssue("leaves by patch")
	e.must(200, e.do("PUT", O+"/issues/"+a.Identifier+"/triage/snooze", e.chen, map[string]any{"untilActivity": true}))
	if e.countRows(`SELECT count(*) FROM triage_snoozes`) != 1 {
		t.Fatal("no row")
	}
	// A plain PATCH out of Triage ends the snooze.
	e.must(200, e.do("PATCH", O+"/issues/"+a.Identifier, e.chen, map[string]any{"state": "Todo"}))
	if e.countRows(`SELECT count(*) FROM triage_snoozes`) != 0 {
		t.Fatal("the snooze of an issue that left Triage stays")
	}
	// An inert row (made by hand) is not listed as snoozed and does not count toward the cap.
	chen := e.user("chen")
	testdb.MustExec(t, e.pool, `INSERT INTO triage_snoozes (org_id, user_id, issue_id, until_activity) VALUES ($1, $2, $3, true)`, e.orgID, chen.ID, a.ID)
	if l := e.triageList(e.chen, "&triageSnoozed=only"); has(l, a.Identifier) {
		t.Fatalf("inert row listed: %v", l)
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&triageSnoozed=only", e.chen, nil))
	testdb.MustExec(t, e.pool, `
		WITH ins AS (
		  INSERT INTO issues (org_id, team_id, number, title, state_id, creator_id)
		  SELECT i.org_id, i.team_id, 2000 + g, 'inert ' || g, i.state_id, i.creator_id FROM issues i, generate_series(1, 499) g WHERE i.id = $2
		  RETURNING org_id, id)
		INSERT INTO triage_snoozes (org_id, user_id, issue_id, until_activity) SELECT org_id, $1, id, true FROM ins`, chen.ID, a.ID)
	b := e.triageIssue("still room")
	// 500 rows exist, none for an issue in Triage (the new issues share a's Todo state): the cap does not trip.
	e.must(200, e.do("PUT", O+"/issues/"+b.Identifier+"/triage/snooze", e.chen, map[string]any{"untilActivity": true}))
}

func TestTriage_DeclineFallbackSkipsDuplicate(t *testing.T) {
	e := newEnv(t)
	testdb.MustExec(t, e.pool, `UPDATE workflow_states SET name = 'Wont do' WHERE name = 'Canceled'`)
	is := e.triageIssue("no canceled by name")
	var got tracker.Issue
	e.must(200, e.do("POST", O+"/issues/"+is.Identifier+"/triage", e.chen, map[string]any{"action": "decline"})).json(t, &got)
	if got.State.Name != "Wont do" {
		t.Fatalf("declined into %q", got.State.Name)
	}
}

// spyStore records the objects written and deleted through the store.
type spyStore struct {
	storage.Store
	mu         sync.Mutex
	puts, dels []string
}

func (s *spyStore) Put(ctx context.Context, key, ct string, size int64, body io.Reader) error {
	s.mu.Lock()
	s.puts = append(s.puts, key)
	s.mu.Unlock()
	return s.Store.Put(ctx, key, ct, size, body)
}

func (s *spyStore) Delete(ctx context.Context, key string) error {
	s.mu.Lock()
	s.dels = append(s.dels, key)
	s.mu.Unlock()
	return s.Store.Delete(ctx, key)
}

// carryDup makes a Triage issue and an original; the duplicate action with carryOver is posted by token.
func (e *env) carryPost(token, dup, orig string, kinds ...string) resp {
	return e.do("POST", O+"/issues/"+dup+"/triage", token, map[string]any{"action": "duplicate", "duplicateOf": orig, "carryOver": kinds})
}

func (e *env) addFileRows(issue uuid.UUID, n int, size int64, keyPrefix string) {
	e.t.Helper()
	testdb.MustExec(e.t, e.pool, `INSERT INTO attachments (org_id, issue_id, kind, title, object_key, filename, content_type, size_bytes)
		SELECT $1, $2, 'file', 'f' || g, $5 || g || '/f.png', 'f.png', 'image/png', $3 FROM generate_series(1, $4) g`,
		e.orgID, issue, size, n, keyPrefix)
}

func TestTriage_CarryOverRespectsAccess(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	hidden := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "hidden"})
	dup := e.triageIssue("dup")
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	visible := e.createIssue(e.chen, map[string]any{"title": "visible"})
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/relations", e.chen, map[string]any{"type": "related", "issue": hidden.Identifier}))
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/relations", e.chen, map[string]any{"type": "related", "issue": visible.Identifier}))
	var orbTeam string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE key = 'ORB'`).Scan(&orbTeam); err != nil {
		t.Fatal(err)
	}
	var hidTeam string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE key = 'HID'`).Scan(&hidTeam); err != nil {
		t.Fatal(err)
	}
	selected := func(name, team string) uuid.UUID {
		id := testdb.AddMember(t, e.pool, e.orgID, name, "member")
		testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, id)
		testdb.MustExec(t, e.pool, `INSERT INTO team_members (org_id, user_id, team_id) VALUES ($1, $2, $3)`, e.orgID, id, team)
		return id
	}
	rita := selected("rita", orbTeam)
	tess := selected("tess", orbTeam)
	sam := selected("sam", hidTeam) // cannot see ORB
	uma := testdb.AddMember(t, e.pool, e.orgID, "uma", "member")
	for _, u := range []struct {
		id    uuid.UUID
		state string
	}{{tess, "subscribed"}, {sam, "subscribed"}, {uma, "muted"}} {
		testdb.MustExec(t, e.pool, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, $4, 'manual')`,
			e.orgID, dup.ID, u.id, u.state)
	}
	tok, _ := e.newToken(rita, tokenOpts{})
	e.must(200, e.carryPost(tok, dup.Identifier, orig.Identifier, "relations", "followers"))
	if n := e.countRows(`SELECT count(*) FROM issue_relations WHERE type = 'related' AND (issue_id = $1 OR related_issue_id = $1)`, orig.ID); n != 1 {
		t.Fatalf("relations on the original: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issue_relations WHERE (issue_id = $1 OR related_issue_id = $1) AND (issue_id = $2 OR related_issue_id = $2)`, orig.ID, hidden.ID); n != 0 {
		t.Fatal("a relation to a hidden-team issue was copied")
	}
	for who, want := range map[uuid.UUID]int{tess: 1, sam: 0, uma: 0} {
		if n := e.countRows(`SELECT count(*) FROM issue_subscriptions WHERE issue_id = $1 AND user_id = $2`, orig.ID, who); n != want {
			t.Fatalf("followers of the original for %s: %d, want %d", who, n, want)
		}
	}
}

func TestTriage_CarryOverLimitsAndStore(t *testing.T) {
	store := storagetest.New(t)
	e := newEnvWith(t, envOpts{store: store})
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	fresh := func(title string) tracker.Issue { return e.triageIssue(title) }
	noChange := func(d tracker.Issue) {
		t.Helper()
		if e.issueState(d.Identifier) != "Triage" || e.countRows(`SELECT count(*) FROM comments WHERE issue_id = $1`, orig.ID) != 0 ||
			e.countRows(`SELECT count(*) FROM attachments WHERE issue_id = $1`, orig.ID) != 0 {
			t.Fatal("a refused carry-over changed something")
		}
	}
	// 501 comments: refused, nothing copied.
	d := fresh("many comments")
	testdb.MustExec(t, e.pool, `INSERT INTO comments (org_id, issue_id, author_id, body) SELECT $1, $2, $3, 'c' || g FROM generate_series(1, 501) g`,
		e.orgID, d.ID, e.user("chen").ID)
	expectCode(t, e.carryPost(e.chen, d.Identifier, orig.Identifier, "comments"), 400, "validation_failed")
	noChange(d)
	// 21 files.
	d = fresh("many files")
	e.addFileRows(d.ID, 21, 10, "org/x/a/")
	expectCode(t, e.carryPost(e.chen, d.Identifier, orig.Identifier, "attachments"), 400, "validation_failed")
	noChange(d)
	// More than 100 MiB in total.
	d = fresh("big files")
	e.addFileRows(d.ID, 2, 60<<20, "org/x/b/")
	expectCode(t, e.carryPost(e.chen, d.Identifier, orig.Identifier, "attachments"), 400, "validation_failed")
	noChange(d)
	// A source object that is gone: 409.
	d = fresh("missing object")
	e.addFileRows(d.ID, 1, 10, "org/x/missing/")
	expectCode(t, e.carryPost(e.chen, d.Identifier, orig.Identifier, "attachments"), 409, "conflict")
	noChange(d)
}

func TestTriage_CarryOverStoreOff(t *testing.T) {
	e := newEnv(t) // no attachment store
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	d := e.triageIssue("files")
	e.addFileRows(d.ID, 1, 10, "org/x/off/")
	expectCode(t, e.carryPost(e.chen, d.Identifier, orig.Identifier, "attachments"), 503, "attachments_unavailable")
	// Without attachments the same duplicate goes through.
	e.must(200, e.carryPost(e.chen, d.Identifier, orig.Identifier, "comments"))
}

func TestTriage_CarryOverCleansUpAfterFailure(t *testing.T) {
	spy := &spyStore{Store: storagetest.New(t)}
	e := newEnvWith(t, envOpts{store: spy})
	dup := e.triageIssue("dup")
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	e.attachFile(e.chen, dup.Identifier, "shot.png")
	// The pair already has a duplicate relation: the decision fails AFTER the object copy.
	e.must(201, e.do("POST", O+"/issues/"+dup.Identifier+"/relations", e.chen, map[string]any{"type": "duplicateOf", "issue": orig.Identifier}))
	expectCode(t, e.carryPost(e.chen, dup.Identifier, orig.Identifier, "attachments"), 409, "conflict")
	spy.mu.Lock()
	defer spy.mu.Unlock()
	// attachFile uploads by presigned URL, so the one Put is the carry-over's own copy.
	if len(spy.puts) != 1 {
		t.Fatalf("puts %v", spy.puts)
	}
	if len(spy.dels) != len(spy.puts) || spy.dels[0] != spy.puts[0] {
		t.Fatalf("the copied object was not removed: puts %v dels %v", spy.puts, spy.dels)
	}
	if e.countRows(`SELECT count(*) FROM attachments WHERE issue_id = $1`, orig.ID) != 0 {
		t.Fatal("a row of a failed decision stayed")
	}
}

func TestTriage_CarryOverCrossOrg(t *testing.T) {
	e := newEnv(t)
	dup := e.triageIssue("dup")
	orig := e.createIssue(e.chen, map[string]any{"title": "orig"})
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, e.user("chen").ID, "admin")
	tok, _ := e.newToken(e.user("chen").ID, tokenOpts{})
	expectCode(t, e.do("POST", "/api/v1/orgs/acme/issues/"+dup.Identifier+"/triage", tok,
		map[string]any{"action": "duplicate", "duplicateOf": orig.Identifier, "carryOver": []string{"comments"}}), 404, "not_found")
	if e.issueState(dup.Identifier) != "Triage" {
		t.Fatal("moved")
	}
}
