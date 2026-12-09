package api

import (
	"net/http"
	"testing"

	"devops/internal/tracker"
)

// LAUN-283 (decisions-T106): the Triage settings route.

const triPath = "/api/v1/orgs/orbit/teams/ORB/triage"

func TestTriageSettings_RouteFlow(t *testing.T) {
	e := newEnv(t)
	var got tracker.TriageSettings
	e.must(http.StatusOK, e.do("GET", triPath, e.chen, nil)).json(t, &got)
	if !got.Enabled || got.Mode != "none" {
		t.Fatalf("defaults: %+v", got)
	}
	chen := e.user("chen")
	e.must(http.StatusOK, e.do("PUT", triPath, e.chen,
		map[string]any{"requirePriority": true, "mode": "notify", "rotation": "day", "duty": []any{chen.ID}})).json(t, &got)
	if !got.RequirePriority || got.Mode != "notify" || got.Rotation != "day" || len(got.Duty) != 1 || len(got.OnDuty) != 1 {
		t.Fatalf("after PUT: %+v", got)
	}
	var team tracker.Team
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/teams/ORB", e.chen, nil)).json(t, &team)
	if !team.TriageRequirePriority || !team.TriageEnabled {
		t.Fatalf("team flags: %+v", team)
	}
	// Bad bodies are 400.
	expectCode(t, e.do("PUT", triPath, e.chen, map[string]any{"mode": "loud"}), 400, "validation_failed")
	expectCode(t, e.do("PUT", triPath, e.chen, map[string]any{"bogus": 1}), 400, "bad_request")
	expectCode(t, e.do("PUT", triPath, e.chen, map[string]any{"duty": []any{"00000000-0000-7000-8000-000000000001"}}), 400, "validation_failed")

	// A read-only token reads and cannot write; a member without admin scope cannot write.
	ro, _ := e.newToken(chen.ID, tokenOpts{scopes: []string{"read"}})
	e.must(http.StatusOK, e.do("GET", triPath, ro, nil))
	expectCode(t, e.do("PUT", triPath, ro, map[string]any{"enabled": false}), 403, "insufficient_scope")

	// Another org: 404 both ways.
	other := e.newOrg("tri-other", "OTH")
	admin := e.newUser("tri-other-admin")
	e.addMember(other, admin.ID, "admin")
	otok, _ := e.newToken(admin.ID, tokenOpts{pin: &other})
	for _, m := range []string{"GET", "PUT"} {
		if r := e.do(m, triPath, otok, map[string]any{}); r.status != http.StatusNotFound {
			t.Fatalf("other org %s orbit = %d, want 404", m, r.status)
		}
		if r := e.do(m, "/api/v1/orgs/orbit/teams/OTH/triage", e.chen, map[string]any{}); r.status != http.StatusNotFound {
			t.Fatalf("orbit %s OTH = %d, want 404", m, r.status)
		}
	}
}
