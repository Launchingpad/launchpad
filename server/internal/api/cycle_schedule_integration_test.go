package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-268 (decisions-T70): the new team fields over HTTP, and auto-add on the
// PATCH, bulk and git-move paths.

func (e *env) cycleOfIssue(id uuid.UUID) *uuid.UUID {
	e.t.Helper()
	var c *uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT cycle_id FROM issues WHERE id = $1`, id).Scan(&c); err != nil {
		e.t.Fatal(err)
	}
	return c
}

func (e *env) patchIssue(ident string, body map[string]any) {
	e.t.Helper()
	e.must(http.StatusOK, e.do("PATCH", O+"/issues/"+ident, e.chen, body))
}

func TestCycleSchedule_TeamFieldsAndCrossOrg(t *testing.T) {
	e := newEnv(t)
	var tm tracker.Team
	e.must(200, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{
		"cyclesEnabled": true, "cycleCooldownDays": 2, "cycleUpcomingCount": 3, "cycleAutoAdd": true})).json(t, &tm)
	if tm.CycleCooldownDays != 2 || tm.CycleUpcomingCount != 3 || !tm.CycleAutoAdd {
		t.Fatalf("team answer %+v", tm)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated' AND payload->'changes' ? 'cycleCooldownDays'
		AND payload->'changes' ? 'cycleUpcomingCount' AND payload->'changes' ? 'cycleAutoAdd'`, e.orgID); n != 1 {
		t.Fatalf("team.updated events = %d, want 1", n)
	}
	for _, bad := range []map[string]any{{"cycleCooldownDays": 29}, {"cycleUpcomingCount": 0}, {"cycleUpcomingCount": 7},
		{"cycleAutoAdd": nil}, {"cycleCooldownDays": nil}} {
		expectCode(t, e.do("PATCH", O+"/teams/ORB", e.chen, bad), 400, "validation_failed")
	}
	// Another org's admin: the team is not there (404), and nothing changed.
	acme := e.newOrg("acme", "ACM")
	chen := e.user("chen")
	e.addMember(acme, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	expectCode(t, e.do("PATCH", "/api/v1/orgs/acme/teams/ORB", tok, map[string]any{"cycleAutoAdd": false}), 404, "not_found")
	expectCode(t, e.do("PATCH", "/api/v1/orgs/acme/teams/"+tm.ID.String(), tok, map[string]any{"cycleCooldownDays": 0}), 404, "not_found")
	if n := e.count(`SELECT count(*) FROM teams WHERE id = $1 AND cycle_cooldown_days = 2 AND cycle_auto_add`, tm.ID); n != 1 {
		t.Fatal("a cross-org PATCH changed the team")
	}
}

func TestCycleSchedule_AutoAddOnlyOnATypeChange(t *testing.T) {
	e := newEnv(t)
	e.must(200, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"cyclesEnabled": true, "cycleAutoAdd": true}))
	cur := e.cyclesOf(e.chen, "active=true")[0]
	is := e.createIssue(e.chen, map[string]any{"title": "auto", "state": "Backlog"})
	// backlog -> started adds.
	e.patchIssue(is.Identifier, map[string]any{"state": "In Progress"})
	if c := e.cycleOfIssue(is.ID); c == nil || *c != cur.ID {
		t.Fatalf("backlog -> started: cycle %v, want %s", c, cur.ID)
	}
	if n := e.count(`SELECT count(*) FROM issue_activity WHERE issue_id = $1 AND kind = 'cycle'`, is.ID); n != 1 {
		t.Fatalf("cycle activity rows = %d, want 1", n)
	}
	// Removed on purpose, then started -> started (and a plain edit) do not re-add.
	e.patchIssue(is.Identifier, map[string]any{"cycleId": nil})
	e.patchIssue(is.Identifier, map[string]any{"state": "In Review"})
	e.patchIssue(is.Identifier, map[string]any{"title": "auto edited"})
	if c := e.cycleOfIssue(is.ID); c != nil {
		t.Fatalf("started -> started re-added the issue to %s", c)
	}
	// started -> completed is a type change: adds.
	e.patchIssue(is.Identifier, map[string]any{"state": "Done"})
	if c := e.cycleOfIssue(is.ID); c == nil || *c != cur.ID {
		t.Fatalf("started -> completed: cycle %v", c)
	}
	// Reopen (completed -> started) is a type change too: adds.
	e.patchIssue(is.Identifier, map[string]any{"cycleId": nil})
	e.patchIssue(is.Identifier, map[string]any{"state": "In Progress"})
	if c := e.cycleOfIssue(is.ID); c == nil || *c != cur.ID {
		t.Fatalf("reopen: cycle %v", c)
	}
	// The bulk path (and so MCP) adds too.
	b := e.createIssue(e.chen, map[string]any{"title": "bulk", "state": "Todo"})
	res, r := e.bulk(e.chen, []string{b.Identifier}, map[string]any{"state": "In Progress"})
	if r.status != http.StatusOK || len(res.Items) != 1 {
		t.Fatalf("bulk %d %s", r.status, r.body)
	}
	if c := e.cycleOfIssue(b.ID); c == nil || *c != cur.ID {
		t.Fatalf("bulk: cycle %v", c)
	}
	// A new issue born started joins; one born Todo does not.
	if c := e.cycleOfIssue(e.createIssue(e.chen, map[string]any{"title": "born", "state": "In Progress"}).ID); c == nil {
		t.Fatal("an issue born started did not join")
	}
	if c := e.cycleOfIssue(e.createIssue(e.chen, map[string]any{"title": "todo", "state": "Todo"}).ID); c != nil {
		t.Fatal("a Todo issue joined")
	}
}

func TestCycleSchedule_AutoAddOnAGitMove(t *testing.T) {
	e := newEnv(t)
	e.glSetup("orbit", e.chen)
	e.must(200, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"cyclesEnabled": true, "cycleAutoAdd": true}))
	cur := e.cyclesOf(e.chen, "active=true")[0]
	a := e.createIssue(e.chen, map[string]any{"title": "git a", "state": "Todo"})
	out := e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_open.json", naming(a.Identifier, ""))), http.StatusOK)
	if len(out.Moved) != 1 {
		t.Fatalf("open = %+v", out)
	}
	if c := e.cycleOfIssue(a.ID); c == nil || *c != cur.ID {
		t.Fatalf("git move into In Review: cycle %v, want %s", c, cur.ID)
	}
	if n := e.count(`SELECT count(*) FROM issue_activity WHERE issue_id = $1 AND kind = 'cycle' AND source = 'gitlab'`, a.ID); n != 1 {
		t.Fatalf("cycle activity rows from the git move = %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'issue.updated' AND entity_id = $2 AND payload->'changes' ? 'cycleId'`, e.orgID, a.ID); n != 1 {
		t.Fatalf("issue.updated with cycleId = %d, want 1", n)
	}
}
