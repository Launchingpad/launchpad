package api

import (
	"context"
	"testing"

	"devops/internal/tracker"
)

// LAUN-343 (docs/internal/decisions-T51-team-default-state.md): PATCH
// /teams/{team} takes defaultStateId.
func TestUpdateTeam_DefaultState(t *testing.T) {
	e := newEnv(t)
	var states page[tracker.WorkflowState]
	e.must(200, e.do("GET", O+"/teams/ORB/states", e.chen, nil)).json(t, &states)
	var triage tracker.WorkflowState
	for _, s := range states.Items {
		if s.Type == "triage" {
			triage = s
		}
	}
	if triage.ID.String() == "00000000-0000-0000-0000-000000000000" {
		t.Fatal("no triage state")
	}
	url := O + "/teams/ORB"

	// Admin scope only.
	expectCode(t, e.do("PATCH", url, e.claude, map[string]any{"defaultStateId": triage.ID}), 403, "insufficient_scope")

	before := e.eventCount("team.updated")
	var tm tracker.Team
	e.must(200, e.do("PATCH", url, e.chen, map[string]any{"defaultStateId": triage.ID})).json(t, &tm)
	if tm.DefaultStateID == nil || *tm.DefaultStateID != triage.ID {
		t.Fatalf("team %+v", tm)
	}
	if e.eventCount("team.updated") != before+1 {
		t.Fatal("want one team.updated")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload->'changes' ? 'defaultStateId'`); n != 1 {
		t.Fatal("changes lacks defaultStateId")
	}
	// The same value again: no change, no event.
	e.must(200, e.do("PATCH", url, e.chen, map[string]any{"defaultStateId": triage.ID}))
	if e.eventCount("team.updated") != before+1 {
		t.Fatal("event for a no-op")
	}
	// A new issue with no state starts in the default state.
	is := e.createIssue(e.chen, map[string]any{"title": "starts in triage"})
	if is.State.ID != triage.ID {
		t.Fatalf("issue state %v", is.State)
	}

	// Refusals are 400 and change nothing.
	expectCode(t, e.do("PATCH", url, e.chen, map[string]any{"defaultStateId": nil}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", url, e.chen, map[string]any{"defaultStateId": "00000000-0000-0000-0000-000000000001"}), 400, "validation_failed")
	other := e.mkTeam("OTH")
	var os page[tracker.WorkflowState]
	e.must(200, e.do("GET", O+"/teams/"+other.Key+"/states", e.chen, nil)).json(t, &os)
	expectCode(t, e.do("PATCH", url, e.chen, map[string]any{"defaultStateId": os.Items[0].ID}), 400, "validation_failed")
	// An archived state of this team.
	var arch tracker.WorkflowState
	for _, s := range states.Items {
		if s.ID != triage.ID && s.Type == "backlog" {
			arch = s
		}
	}
	if _, err := e.pool.Exec(context.Background(), `UPDATE workflow_states SET archived_at = now() WHERE id = $1`, arch.ID); err != nil {
		t.Fatal(err)
	}
	expectCode(t, e.do("PATCH", url, e.chen, map[string]any{"defaultStateId": arch.ID}), 400, "validation_failed")

	// Cross-org: another org's state is a 400 in the body; its team is 404 in the path.
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, e.user("chen").ID, "admin")
	tok, _ := e.newToken(e.user("chen").ID, tokenOpts{})
	const A = "/api/v1/orgs/acme"
	var as page[tracker.WorkflowState]
	e.must(200, e.do("GET", A+"/teams/ACM/states", tok, nil)).json(t, &as)
	expectCode(t, e.do("PATCH", url, tok, map[string]any{"defaultStateId": as.Items[0].ID}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", A+"/teams/ORB", tok, map[string]any{"defaultStateId": as.Items[0].ID}), 404, "not_found")
	var cur tracker.Team
	e.must(200, e.do("GET", url, e.chen, nil)).json(t, &cur)
	if cur.DefaultStateID == nil || *cur.DefaultStateID != triage.ID {
		t.Fatal("a refused change altered the default")
	}
}
