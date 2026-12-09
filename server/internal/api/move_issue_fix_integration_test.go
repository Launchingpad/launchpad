package api

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-256 review round (decisions-T93 #35 to #40).

// #35: a restricted reader of a moved issue reads no state name, label name or
// id of the team the issue came from (T20 #23, #43).
func TestMoveIssue_RestrictedReaderGetsNoOldTeamStateOrLabel(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `UPDATE workflow_states SET name = 'Secret QA' WHERE org_id = $1 AND team_id = $2 AND name = 'In Progress'`, e.orgID, f.hidID); err != nil {
		t.Fatal(err)
	}
	is := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "secretive", "labels": []string{f.hiddenLabel}})
	e.setState(is.Identifier, "Secret QA")
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "ORB"})
	if r.status != http.StatusOK {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	var hidStates []string
	rows, err := e.pool.Query(ctx, `SELECT id::text FROM workflow_states WHERE org_id = $1 AND team_id = $2`, e.orgID, f.hidID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		hidStates = append(hidStates, id)
	}
	rows.Close()

	leaks := append([]string{"Secret QA", "hidden-label", f.hiddenLabel, f.hidID.String(), "HID"}, hidStates...)
	check := func(what string, body []byte) {
		for _, m := range leaks {
			if strings.Contains(string(body), m) {
				t.Errorf("%s leaks %q: %s", what, m, body)
			}
		}
	}
	h := e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+res.Issue.Identifier+"?include=stateHistory"), f.restricted, nil))
	var got tracker.Issue
	h.json(t, &got)
	if len(got.StateHistory) == 0 {
		t.Fatalf("no state history for the new team's own rows: %s", h.body)
	}
	// The move row: its from state (HID) reads null, its to state is the new team's.
	last := got.StateHistory[len(got.StateHistory)-1]
	if last.FromStateID != nil || last.FromStateName != nil || last.ToStateName == "" {
		t.Errorf("move row: %+v", last)
	}
	// The HID-only row ("-> Secret QA") is left out whole.
	for _, sc := range got.StateHistory {
		if sc.ToStateName == "Secret QA" {
			t.Errorf("a row into a hidden state: %+v", sc)
		}
	}
	check("stateHistory", h.body)
	act := e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+res.Issue.Identifier+"/activity"), f.restricted, nil))
	check("activity", act.body)
	var pg page[tracker.Activity]
	act.json(t, &pg)
	removed := 0
	for _, a := range pg.Items {
		if a.Kind == tracker.ActLabelRemoved {
			removed++
			if string(a.From) != "null" {
				t.Errorf("labelRemoved from %s", a.From)
			}
		}
	}
	if removed != 1 {
		t.Errorf("labelRemoved rows: %d", removed)
	}
	// An all-teams reader (mona) still reads the names.
	all := e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+res.Issue.Identifier+"?include=stateHistory"), f.member, nil))
	if !strings.Contains(string(all.body), "Secret QA") {
		t.Errorf("an all-teams reader lost the history: %s", all.body)
	}
	if !strings.Contains(string(e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+res.Issue.Identifier+"/activity"), f.member, nil)).body), "hidden-label") {
		t.Errorf("an all-teams reader lost the label row")
	}
}

// #36: a write that took the OLD team's rank lock and then finds the issue in
// another team answers 409, never writes under the wrong lock.
func TestMoveIssue_WritersThatReadTheOldTeamGet409(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	ctx := context.Background()
	var orbID, webID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'ORB'`, e.orgID).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'WEB'`, e.orgID).Scan(&webID); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		name   string
		method string
		path   string
		body   map[string]any
		want   int
	}{
		{"patch with a state", "PATCH", "", map[string]any{"state": "In Progress"}, http.StatusConflict},
		{"delete", "DELETE", "", nil, http.StatusConflict},
	} {
		is := e.createIssue(e.chen, map[string]any{"title": tc.name})
		tx, err := e.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		// Stand in for a move that holds the old team's rank lock.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:issue-rank:' || $1::text, 0))`, orbID); err != nil {
			t.Fatal(err)
		}
		done := make(chan resp, 1)
		go func() {
			r, _ := e.request(tc.method, "/api/v1/orgs/orbit/issues/"+is.Identifier, e.chen, tc.body)
			done <- r
		}()
		// Wait until the request waits on the lock.
		deadline := time.Now().Add(20 * time.Second)
		for {
			var waiting int
			if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted`).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting > 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: the request never waited on the rank lock", tc.name)
			}
			time.Sleep(20 * time.Millisecond)
		}
		if _, err := tx.Exec(ctx, `UPDATE issues SET team_id = $2, number = $4, state_id = (SELECT id FROM workflow_states WHERE org_id = $3 AND team_id = $2 ORDER BY position LIMIT 1) WHERE org_id = $3 AND id = $1`, is.ID, webID, e.orgID, 9000+i); err != nil {
			_ = tx.Rollback(ctx)
			t.Fatal(err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		r := <-done
		if r.status != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, r.status, r.body, tc.want)
		}
	}
}

// Moves in opposite directions at the same time neither deadlock nor 500.
func TestMoveIssue_OppositeDirectionsDoNotDeadlock(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	for round := 0; round < 4; round++ {
		a := e.createIssue(e.chen, map[string]any{"title": "a"})
		b := e.createIssue(e.chen, map[string]any{"team": "WEB", "title": "b"})
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, mv := range []struct{ ref, team string }{{a.Identifier, "WEB"}, {b.Identifier, "ORB"}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := e.request("POST", "/api/v1/orgs/orbit/issues/"+mv.ref+"/move", e.chen, map[string]any{"team": mv.team})
				if err != nil {
					codes[i] = -1
					return
				}
				codes[i] = r.status
			}()
		}
		wg.Wait()
		for _, c := range codes {
			if c != http.StatusOK && c != http.StatusConflict && c != http.StatusServiceUnavailable {
				t.Fatalf("round %d: statuses %v", round, codes)
			}
		}
	}
	var dup int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM (SELECT team_id, number FROM issues GROUP BY 1, 2 HAVING count(*) > 1) d`).Scan(&dup); err != nil || dup != 0 {
		t.Fatalf("duplicate numbers %d %v", dup, err)
	}
}

// A bulk move says the same about a hidden issue as about a missing one.
func TestBulkMove_HiddenEqualsMissing(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	r := e.must(http.StatusOK, e.do("POST", f.orgPath("/issues/bulk-move"), f.restricted,
		map[string]any{"issues": []string{f.hidden["issue"], "ORB-999"}, "team": "ORB"}))
	var out tracker.BulkMoveResult
	r.json(t, &out)
	if len(out.Items) != 2 {
		t.Fatalf("items: %+v", out.Items)
	}
	h, m := out.Items[0], out.Items[1]
	h.Ref, m.Ref = "", ""
	if h.Status != tracker.BatchFailed || h.Status != m.Status || h.Code != m.Code || h.Error != m.Error || h.Result != nil || m.Result != nil {
		t.Errorf("hidden %+v, missing %+v", h, m)
	}
}

// #5 and #37: a team delete ends the old identifiers that point at it; the
// team read counts them, the DELETE says how many ended.
func TestMoveIssue_AliasesEndWithTheOldTeam(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("OLD")
	is := e.createIssue(e.chen, map[string]any{"team": "OLD", "title": "leaving"})
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "ORB"})
	if r.status != http.StatusOK {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	var tm tracker.Team
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/teams/OLD", e.chen, nil)).json(t, &tm)
	if tm.OldIdentifierCount != 1 {
		t.Errorf("team read: %d old identifiers", tm.OldIdentifierCount)
	}
	var list page[tracker.Team]
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/teams", e.chen, nil)).json(t, &list)
	for _, x := range list.Items {
		if (x.Key == "OLD") != (x.OldIdentifierCount == 1) {
			t.Errorf("team list: %s has %d", x.Key, x.OldIdentifierCount)
		}
	}
	if _, rr := e.getIssue(e.chen, is.Identifier); rr.status != http.StatusOK {
		t.Fatalf("old identifier before the delete: %d", rr.status)
	}
	del := e.must(http.StatusNoContent, e.do("DELETE", "/api/v1/orgs/orbit/teams/OLD", e.chen, nil))
	if got := del.header.Get("Launchpad-Old-Identifiers-Ended"); got != "1" {
		t.Errorf("ended header %q", got)
	}
	if _, rr := e.getIssue(e.chen, is.Identifier); rr.status != http.StatusNotFound {
		t.Errorf("old identifier after the delete: %d", rr.status)
	}
	if got, rr := e.getIssue(e.chen, res.Issue.Identifier+"?include=stateHistory"); rr.status != http.StatusOK || got.ID != is.ID {
		t.Errorf("new identifier after the delete: %d", rr.status)
	} else {
		// The rows into the old team's states went with it; the move row stays, with a null from.
		last := got.StateHistory[len(got.StateHistory)-1]
		if len(got.StateHistory) != 1 || last.FromStateID != nil {
			t.Errorf("state history after the delete: %+v", got.StateHistory)
		}
	}
}

// #39: a live issue can never take a number an alias holds.
func TestMoveIssue_AliasNumberIsNotReusedByALiveIssue(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	other := e.createIssue(e.chen, map[string]any{"title": "other"})
	e.must(http.StatusOK, e.do("POST", "/api/v1/orgs/orbit/issues/"+a.Identifier+"/move", e.chen, map[string]any{"team": "WEB"}))
	_, err := e.pool.Exec(context.Background(), `UPDATE issues SET number = $2 WHERE id = $1`, other.ID, a.Number)
	if err == nil || !strings.Contains(err.Error(), "old identifier") {
		t.Fatalf("number held by an alias was taken: %v", err)
	}
	// A move back frees it first, and works.
	if _, r := e.moveIssue(e.chen, a.Identifier, map[string]any{"team": "ORB"}); r.status != http.StatusOK {
		t.Fatalf("move back: %d %s", r.status, r.body)
	}
}

// #25 with a repository mapped to a team: the issue's CURRENT team must be the
// repository's team, whichever identifier the pull request names.
func TestMoveIssue_GitHubRepoMappedToOldTeam(t *testing.T) {
	g := newGHEnv(t, 0, 0, true, envOpts{})
	g.setup()
	g.mvTeam("WEB")
	ctx := context.Background()
	var orbID, webID uuid.UUID
	if err := g.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'ORB'`, g.orgID).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	if err := g.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'WEB'`, g.orgID).Scan(&webID); err != nil {
		t.Fatal(err)
	}
	setRepoTeam := func(id uuid.UUID) {
		t.Helper()
		if _, err := g.pool.Exec(ctx, `UPDATE git_repo_map SET team_id = $2 WHERE org_id = $1`, g.orgID, id); err != nil {
			t.Fatal(err)
		}
	}
	a := g.createIssue(g.chen, map[string]any{"title": "moved, repo on the old team"})
	g.setState(a.Identifier, "Todo")
	res, r := g.moveIssue(g.chen, a.Identifier, map[string]any{"team": "WEB"})
	if r.status != http.StatusOK {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	// The repository belongs to ORB, the OLD team: a PR naming ORB-n links nothing.
	setRepoTeam(orbID)
	out := g.ghSend("pr_opened.json", ghMut(a.Identifier, 1))
	if len(out.Linked) != 0 || len(g.changeRequests(res.Issue.Identifier)) != 0 {
		t.Fatalf("a repository of the old team linked the moved issue: %+v", out)
	}
	// The repository belongs to WEB, the NEW team: the old identifier links it.
	setRepoTeam(webID)
	out = g.ghSend("pr_opened.json", ghMut(a.Identifier, 2))
	if len(out.Linked) != 1 || len(g.changeRequests(res.Issue.Identifier)) != 1 {
		t.Fatalf("a repository of the new team did not link: %+v", out)
	}
}

// LAUN-378 (decisions-T93 #36): a git event that read the issue under the OLD
// team and waits for that team's rank lock skips the issue when a move commits
// first (linkAndMove, cur.TeamID != c.TeamID): no link, no state move, and the
// delivery still answers 200.
func TestMoveIssue_GitEventSkipsAnIssueMovedWhileItWaited(t *testing.T) {
	g := newGHEnv(t, 0, 0, true, envOpts{})
	g.setup()
	g.mvTeam("WEB")
	ctx := context.Background()
	var orbID, webID uuid.UUID
	if err := g.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'ORB'`, g.orgID).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	if err := g.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'WEB'`, g.orgID).Scan(&webID); err != nil {
		t.Fatal(err)
	}
	a := g.createIssue(g.chen, map[string]any{"title": "moved while the event waits"})
	g.setState(a.Identifier, "Todo")

	tx, err := g.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Stand in for a move that holds the old team's rank lock.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:issue-rank:' || $1::text, 0))`, orbID); err != nil {
		t.Fatal(err)
	}
	body := ghFixture(t, "pr_opened.json", ghMut(a.Identifier, 1))
	done := make(chan resp, 1)
	go func() { done <- g.ghHook("orbit", ghSecret, uuid.NewString(), body) }()
	waitForLockWaiter(t, g.env)
	var newState uuid.UUID
	if err := tx.QueryRow(ctx, `UPDATE issues SET team_id = $2, number = 9001,
		state_id = (SELECT id FROM workflow_states WHERE org_id = $3 AND team_id = $2 ORDER BY position LIMIT 1)
		WHERE org_id = $3 AND id = $1 RETURNING state_id`, a.ID, webID, g.orgID).Scan(&newState); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if r := <-done; r.status != http.StatusOK {
		t.Fatalf("the event answered %d: %s", r.status, r.body)
	}
	if n := g.count(`SELECT count(*) FROM mr_links WHERE issue_id = $1`, a.ID); n != 0 {
		t.Errorf("a moved issue got %d link(s)", n)
	}
	var state uuid.UUID
	if err := g.pool.QueryRow(ctx, `SELECT state_id FROM issues WHERE id = $1`, a.ID).Scan(&state); err != nil {
		t.Fatal(err)
	}
	if state != newState {
		t.Errorf("the event moved the state of a moved issue")
	}
}
