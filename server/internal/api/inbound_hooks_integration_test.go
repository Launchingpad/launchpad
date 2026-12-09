package api

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-318 (decisions-T109-inbound-hooks.md): the generic inbound webhook.

const ihPath = "/api/v1/orgs/orbit/teams/ORB/inbound-hooks"

func (e *env) ihCreate(name, kind string) tracker.InboundHookSecret {
	e.t.Helper()
	body := map[string]any{"name": name}
	if kind != "" {
		body["kind"] = kind
	}
	var out tracker.InboundHookSecret
	e.must(http.StatusCreated, e.do("POST", ihPath, e.chen, body)).json(e.t, &out)
	return out
}

// ihSend posts to the public route. secret "" sends no header.
func (e *env) ihSend(id, secret string, body []byte) resp {
	e.t.Helper()
	req, err := http.NewRequest("POST", e.srv.URL+"/api/v1/hooks/"+id, bytes.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if secret != "" {
		req.Header.Set(tracker.InboundHookSecretHeader, secret)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return resp{status: res.StatusCode, body: b, header: res.Header}
}

func (e *env) ihEvents() int {
	return e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated' AND payload->'changes' ? 'inboundHooks'`, e.orgID)
}

func TestInboundHook_GenericCreatesIssue(t *testing.T) {
	e := newEnv(t)
	e.mkLabel(e.chen, map[string]any{"name": "Alerts"})
	h := e.ihCreate("Monitoring", "")
	if !strings.HasPrefix(h.Secret, "lpin_") || h.Kind != "generic" || !h.Enabled {
		t.Fatalf("hook = %+v", h)
	}
	before := e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID)
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret,
		[]byte(`{"title":"Disk full on db1","description":"90 percent","priority":"urgent","labels":["alerts","nope"]}`))).json(t, &res)
	if res.Status != "created" || res.IssueID == nil || !strings.HasPrefix(res.Identifier, "ORB-") {
		t.Fatalf("result = %+v", res)
	}
	if n := e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID); n != before+1 {
		t.Fatalf("issues = %d, want %d", n, before+1)
	}
	if n := e.count(`SELECT count(*) FROM issues i WHERE i.org_id = $1 AND i.id = $2 AND i.title = 'Disk full on db1' AND i.description = '90 percent'
		AND i.priority = 1 AND i.creator_id IS NULL AND i.assignee_id IS NULL
		AND (SELECT count(*) FROM issue_labels il JOIN labels l ON l.id = il.label_id WHERE il.issue_id = i.id AND l.name = 'Alerts') = 1
		AND (SELECT count(*) FROM issue_labels il WHERE il.issue_id = i.id) = 1`, e.orgID, *res.IssueID); n != 1 {
		t.Fatal("the issue is not as mapped")
	}
	if n := e.count(`SELECT count(*) FROM issue_state_changes WHERE org_id = $1 AND issue_id = $2 AND source = 'system' AND actor_id IS NULL`, e.orgID, *res.IssueID); n != 1 {
		t.Fatalf("system state change rows = %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'issue.created' AND entity_id = $2 AND actor_id IS NULL
		AND payload->>'source' = 'inbound_hook' AND payload->>'hookId' = $3 AND NOT payload ? 'title'`, e.orgID, *res.IssueID, h.ID.String()); n != 1 {
		t.Fatalf("issue.created events = %d, want 1", n)
	}
	// The issue shows in the normal list.
	var got tracker.Issue
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+res.Identifier, e.chen, nil)).json(t, &got)
	if got.Title != "Disk full on db1" {
		t.Fatalf("issue = %+v", got)
	}
	// Bad bodies.
	e.must(http.StatusBadRequest, e.ihSend(h.ID.String(), h.Secret, []byte(`{"description":"no title"}`)))
	e.must(http.StatusBadRequest, e.ihSend(h.ID.String(), h.Secret, []byte(`not json`)))
	e.must(http.StatusRequestEntityTooLarge, e.ihSend(h.ID.String(), h.Secret, bytes.Repeat([]byte("a"), tracker.MaxInboundBodyBytes+10)))
	if n := e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID); n != before+1 {
		t.Fatalf("a refused body made an issue: %d", n)
	}
}

// Every failure of the secret check is the same 401, and it is decided BEFORE
// the body is read: a huge body with a wrong secret is 401, not 413.
func TestInboundHook_SecretCheckBeforeBody(t *testing.T) {
	e := newEnv(t)
	h := e.ihCreate("A", "")
	other := e.ihCreate("B", "")
	ok := []byte(`{"title":"t"}`)
	huge := bytes.Repeat([]byte("a"), tracker.MaxInboundBodyBytes+10)
	var want []byte
	cases := map[string]resp{
		"no secret":      e.ihSend(h.ID.String(), "", ok),
		"wrong secret":   e.ihSend(h.ID.String(), "lpin_wrong", ok),
		"other's secret": e.ihSend(h.ID.String(), other.Secret, ok),
		"unknown id":     e.ihSend(uuid.NewString(), h.Secret, ok),
		"bad id":         e.ihSend("not-a-uuid", h.Secret, ok),
		"huge, wrong":    e.ihSend(h.ID.String(), "lpin_wrong", huge),
		"long secret":    e.ihSend(h.ID.String(), strings.Repeat("a", 500), ok),
	}
	for name, r := range cases {
		e.must(http.StatusUnauthorized, r)
		if want == nil {
			want = r.body
		}
		if !bytes.Equal(r.body, want) {
			t.Errorf("%s: the 401 body differs: %s vs %s", name, r.body, want)
		}
	}
	// Disabled: the right secret is the same 401.
	e.must(http.StatusOK, e.do("PATCH", ihPath+"/"+h.ID.String(), e.chen, map[string]any{"enabled": false}))
	if !bytes.Equal(e.must(http.StatusUnauthorized, e.ihSend(h.ID.String(), h.Secret, ok)).body, want) {
		t.Error("disabled: the 401 body differs")
	}
	e.must(http.StatusOK, e.do("PATCH", ihPath+"/"+h.ID.String(), e.chen, map[string]any{"enabled": true}))
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret, ok))
	// The secret is not a bearer token and is never in the logs.
	if strings.Contains(e.logs.String(), h.Secret) {
		t.Error("the hook secret is in the logs")
	}
}

func TestInboundHook_RotateDeleteAndEvents(t *testing.T) {
	e := newEnv(t)
	h := e.ihCreate("A", "")
	if n := e.ihEvents(); n != 1 {
		t.Fatalf("events after create = %d, want 1", n)
	}
	// No-op PATCH: no event, no secret in the answer.
	r := e.must(http.StatusOK, e.do("PATCH", ihPath+"/"+h.ID.String(), e.chen, map[string]any{"name": "A", "enabled": true}))
	if strings.Contains(string(r.body), "secret") || e.ihEvents() != 1 {
		t.Fatalf("no-op patch: %s, events %d", r.body, e.ihEvents())
	}
	var rot tracker.InboundHookSecret
	e.must(http.StatusOK, e.do("PATCH", ihPath+"/"+h.ID.String(), e.chen, map[string]any{"rotateSecret": true})).json(t, &rot)
	if rot.Secret == "" || rot.Secret == h.Secret || e.ihEvents() != 2 {
		t.Fatalf("rotate: %+v, events %d", rot, e.ihEvents())
	}
	e.must(http.StatusUnauthorized, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`)))
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), rot.Secret, []byte(`{"title":"t"}`)))
	// The list never shows a secret; the database holds only a hash.
	body := string(e.must(http.StatusOK, e.do("GET", ihPath, e.chen, nil)).body)
	if strings.Contains(body, "secret") || strings.Contains(body, rot.Secret) {
		t.Fatalf("list leaks a secret: %s", body)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND payload::text LIKE '%' || $2 || '%'`, e.orgID, rot.Secret); n != 0 {
		t.Fatal("an event holds the secret")
	}
	if n := e.count(`SELECT count(*) FROM inbound_hooks WHERE secret_hash = sha256(convert_to($1, 'UTF8'))`, rot.Secret); n != 1 {
		t.Fatalf("the stored hash does not match the secret: %d", n)
	}
	// Idempotency-Key is refused (the answer holds a secret).
	e.must(http.StatusBadRequest, e.do("POST", ihPath, e.chen, map[string]any{"name": "x"}, "Idempotency-Key", "k1"))

	e.must(http.StatusNoContent, e.do("DELETE", ihPath+"/"+h.ID.String(), e.chen, nil))
	if e.ihEvents() != 3 {
		t.Fatalf("events after delete = %d, want 3", e.ihEvents())
	}
	e.must(http.StatusUnauthorized, e.ihSend(h.ID.String(), rot.Secret, []byte(`{"title":"t"}`)))
	e.must(http.StatusNotFound, e.do("DELETE", ihPath+"/"+h.ID.String(), e.chen, nil))
	e.must(http.StatusNotFound, e.do("PATCH", ihPath+"/"+h.ID.String(), e.chen, map[string]any{"name": "z"}))
}

func TestInboundHook_ValidationCapAndAgents(t *testing.T) {
	e := newEnv(t)
	e.must(http.StatusBadRequest, e.do("POST", ihPath, e.chen, map[string]any{"name": ""}))
	e.must(http.StatusBadRequest, e.do("POST", ihPath, e.chen, map[string]any{"name": "x", "kind": "zapier"}))
	e.must(http.StatusBadRequest, e.do("POST", ihPath, e.chen, map[string]any{"name": "x", "extra": 1}))
	e.must(http.StatusNotFound, e.do("POST", "/api/v1/orgs/orbit/teams/NOPE/inbound-hooks", e.chen, map[string]any{"name": "x"}))
	for i := 0; i < tracker.MaxInboundHooksPerTeam; i++ {
		e.ihCreate("h", "")
	}
	e.must(http.StatusBadRequest, e.do("POST", ihPath, e.chen, map[string]any{"name": "one too many"}))
	// An agent token gets 403 on every admin route.
	for _, m := range []string{"GET", "POST"} {
		e.must(http.StatusForbidden, e.do(m, ihPath, e.claude, map[string]any{"name": "x"}))
	}
}

func TestInboundHook_Sentry(t *testing.T) {
	e := newEnv(t)
	h := e.ihCreate("Sentry", "sentry")
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret,
		[]byte(`{"action":"triggered","data":{"event":{"title":"KeyError: 'a'","culprit":"mod.fn","level":"error","web_url":"https://sentry.example.com/e/1/"},"triggered_rule":"Rule 1"}}`))).json(t, &res)
	if n := e.count(`SELECT count(*) FROM issues WHERE org_id = $1 AND id = $2 AND title = 'KeyError: ''a''' AND priority = 2
		AND description LIKE '%https://sentry.example.com/e/1/%'`, e.orgID, *res.IssueID); n != 1 {
		t.Fatal("the Sentry alert is not mapped")
	}
	before := e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID)
	var ign tracker.InboundResult
	e.must(http.StatusOK, e.ihSend(h.ID.String(), h.Secret, []byte(`{"action":"resolved","data":{"issue":{"title":"x"}}}`))).json(t, &ign)
	if ign.Status != "ignored" || e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID) != before {
		t.Fatalf("resolved: %+v", ign)
	}
}

// Another org, and another team of the same org, see a hook as missing.
func TestInboundHook_CrossOrgAndTeam(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	h := e.ihCreate("Orbit hook", "")
	id := h.ID.String()
	// In the acme path, orbit's team does not exist; acme's team has no such hook.
	e.must(http.StatusNotFound, e.do("GET", "/api/v1/orgs/acme/teams/ORB/inbound-hooks", tok, nil))
	e.must(http.StatusNotFound, e.do("PATCH", "/api/v1/orgs/acme/teams/ORB/inbound-hooks/"+id, tok, map[string]any{"name": "x"}))
	e.must(http.StatusNotFound, e.do("DELETE", "/api/v1/orgs/acme/teams/ACM/inbound-hooks/"+id, tok, nil))
	e.must(http.StatusNotFound, e.do("PATCH", "/api/v1/orgs/acme/teams/ACM/inbound-hooks/"+id, tok, map[string]any{"enabled": false}))
	var list tracker.InboundHookList
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/acme/teams/ACM/inbound-hooks", tok, nil)).json(t, &list)
	if len(list.Items) != 0 {
		t.Fatalf("acme sees %d hooks", len(list.Items))
	}
	// The hook still works and still makes its issue in ITS team.
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(id, h.Secret, []byte(`{"title":"t"}`))).json(t, &res)
	if !strings.HasPrefix(res.Identifier, "ORB-") || e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, acme) != 0 {
		t.Fatalf("result %+v", res)
	}
}

// A NUL character in any mapped field is stripped, never a 500.
func TestInboundHook_NULIsStripped(t *testing.T) {
	e := newEnv(t)
	g := e.ihCreate("g", "")
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(g.ID.String(), g.Secret,
		[]byte(`{"title":"a\u0000b","description":"c\u0000d","labels":["x\u0000y"]}`))).json(t, &res)
	if n := e.count(`SELECT count(*) FROM issues WHERE org_id = $1 AND id = $2 AND title = 'ab' AND description = 'cd'`, e.orgID, *res.IssueID); n != 1 {
		t.Fatal("NUL was not stripped from the generic body")
	}
	e.must(http.StatusBadRequest, e.ihSend(g.ID.String(), g.Secret, []byte(`{"title":"\u0000\u0000"}`)))
	s := e.ihCreate("s", "sentry")
	e.must(http.StatusCreated, e.ihSend(s.ID.String(), s.Secret,
		[]byte(`{"data":{"event":{"title":"T\u0000","culprit":"c\u0000","level":"er\u0000ror"}}}`)))
}

// A missing or archived default state falls back to the first active backlog
// state; with none, the answer is a fixed 409.
func TestInboundHook_DefaultStateFallback(t *testing.T) {
	e := newEnv(t)
	h := e.ihCreate("h", "")
	ctx := context.Background()
	var defID, teamID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id, default_state_id FROM teams WHERE org_id = $1 AND key = 'ORB'`, e.orgID).Scan(&teamID, &defID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO workflow_states (org_id, team_id, name, type, color, position) VALUES ($1, $2, 'Icebox', 'backlog', '#999999', 900)`, e.orgID, teamID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE workflow_states SET archived_at = now() WHERE id = $1`, defID); err != nil {
		t.Fatal(err)
	}
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`))).json(t, &res)
	if n := e.count(`SELECT count(*) FROM issues i JOIN workflow_states s ON s.id = i.state_id WHERE i.id = $1 AND s.archived_at IS NULL AND s.type = 'backlog'`, *res.IssueID); n != 1 {
		t.Fatal("the issue is not in an active backlog state")
	}
	if _, err := e.pool.Exec(ctx, `UPDATE workflow_states SET archived_at = now() WHERE team_id = $1 AND type = 'backlog'`, teamID); err != nil {
		t.Fatal(err)
	}
	before := e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID)
	e.must(http.StatusConflict, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`)))
	if e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID) != before {
		t.Fatal("a refused delivery made an issue")
	}
}

// A label that exists only in another team or another org is not applied.
func TestInboundHook_LabelsOfOtherTeamAndOrgAreSkipped(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": "WEB", "name": "Web"}))
	e.mkLabel(e.chen, map[string]any{"name": "Pixels", "team": "WEB"})
	e.must(201, e.do("POST", "/api/v1/orgs/acme/labels", tok, map[string]any{"name": "Foreign"}))
	e.mkLabel(e.chen, map[string]any{"name": "Mine", "team": "ORB"})
	h := e.ihCreate("h", "")
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t","labels":["Pixels","Foreign","Mine"]}`))).json(t, &res)
	if n := e.count(`SELECT count(*) FROM issue_labels il JOIN labels l ON l.id = il.label_id WHERE il.issue_id = $1 AND l.name = 'Mine'`, *res.IssueID); n != 1 {
		t.Fatal("the team's own label was not applied")
	}
	if n := e.count(`SELECT count(*) FROM issue_labels WHERE issue_id = $1`, *res.IssueID); n != 1 {
		t.Fatalf("labels applied = %d, want only the team's own", n)
	}
}

// A non-admin human member and an agent are refused on every admin route.
func TestInboundHook_AdminRoutesRefuseMembersAndAgents(t *testing.T) {
	e := newEnv(t)
	h := e.ihCreate("h", "")
	u := e.newUser("plain")
	e.addMember(e.orgID, u.ID, "member")
	mem, _ := e.newToken(u.ID, tokenOpts{})
	hp := ihPath + "/" + h.ID.String()
	for _, who := range []struct{ name, tok string }{{"member", mem}, {"agent", e.claude}} {
		for _, c := range []struct{ m, p string }{{"GET", ihPath}, {"POST", ihPath}, {"PATCH", hp}, {"DELETE", hp}} {
			var body any
			if c.m == "POST" || c.m == "PATCH" {
				body = map[string]any{"name": "x"}
			}
			if r := e.do(c.m, c.p, who.tok, body); r.status != http.StatusForbidden {
				t.Errorf("%s %s %s = %d, want 403: %s", who.name, c.m, c.p, r.status, r.body)
			}
		}
	}
	if n := e.count(`SELECT count(*) FROM inbound_hooks WHERE org_id = $1`, e.orgID); n != 1 {
		t.Fatalf("hooks = %d, want 1 (a refused call changed something)", n)
	}
}

// A team delete cascades its hooks; a team with issues stays (team_in_use),
// hooks included, even when the issues came from a hook.
func TestInboundHook_TeamDeleteCascadeAndInUse(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": "ZZZ", "name": "Zed"}))
	p := "/api/v1/orgs/orbit/teams/ZZZ/inbound-hooks"
	var h tracker.InboundHookSecret
	e.must(http.StatusCreated, e.do("POST", p, e.chen, map[string]any{"name": "z"})).json(t, &h)
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`))).json(t, &res)
	e.must(http.StatusConflict, e.do("DELETE", "/api/v1/orgs/orbit/teams/ZZZ", e.chen, nil))
	if n := e.count(`SELECT count(*) FROM inbound_hooks WHERE id = $1`, h.ID); n != 1 {
		t.Fatal("a refused team delete removed the hook")
	}
	e.must(http.StatusNoContent, e.do("DELETE", "/api/v1/orgs/orbit/issues/"+res.Identifier, e.chen, nil))
	e.must(http.StatusNoContent, e.do("DELETE", "/api/v1/orgs/orbit/teams/ZZZ", e.chen, nil))
	if n := e.count(`SELECT count(*) FROM inbound_hooks WHERE id = $1`, h.ID); n != 0 {
		t.Fatal("the team delete did not cascade the hook")
	}
	e.must(http.StatusUnauthorized, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`)))
}

// Twenty parallel creates make exactly ten hooks.
func TestInboundHook_ConcurrentCap(t *testing.T) {
	e := newEnv(t)
	const n = 20
	codes := make(chan int, n)
	for i := 0; i < n; i++ {
		go func() {
			r, err := e.request("POST", ihPath, e.chen, map[string]any{"name": "c"})
			if err != nil {
				codes <- -1
				return
			}
			codes <- r.status
		}()
	}
	created := 0
	for i := 0; i < n; i++ {
		if <-codes == http.StatusCreated {
			created++
		}
	}
	if got := e.count(`SELECT count(*) FROM inbound_hooks WHERE org_id = $1`, e.orgID); created != tracker.MaxInboundHooksPerTeam || got != tracker.MaxInboundHooksPerTeam {
		t.Fatalf("created %d, stored %d, want %d", created, got, tracker.MaxInboundHooksPerTeam)
	}
}

// A disabled hook makes no issue and logs nothing about itself.
func TestInboundHook_DisabledIsSilent(t *testing.T) {
	e := newEnv(t)
	h := e.ihCreate("h", "")
	e.must(http.StatusOK, e.do("PATCH", ihPath+"/"+h.ID.String(), e.chen, map[string]any{"enabled": false}))
	before := e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID)
	events := e.count(`SELECT count(*) FROM events WHERE org_id = $1`, e.orgID)
	logs := len(e.logs.String())
	e.must(http.StatusUnauthorized, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`)))
	if e.count(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID) != before ||
		e.count(`SELECT count(*) FROM events WHERE org_id = $1`, e.orgID) != events {
		t.Fatal("a disabled hook wrote something")
	}
	if strings.Contains(e.logs.String()[logs:], h.ID.String()) {
		t.Fatal("a disabled hook delivery logged the hook id")
	}
}

// LAUN-416 (decisions-T109 #16): a delivery goes through the shared create
// path, so a hook whose team default state is Triage meets the triage rules
// and the duty fill, and Triage off refuses it.
func (e *env) ihTriageDefault() {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `UPDATE teams t SET default_state_id = s.id FROM workflow_states s
		WHERE t.org_id = $1 AND t.key = 'ORB' AND s.team_id = t.id AND s.type = 'triage'`, e.orgID); err != nil {
		e.t.Fatal(err)
	}
}

func TestInboundHook_TriageRulesAndDutyFill(t *testing.T) {
	e := newEnv(t)
	e.ihTriageDefault()
	var chenID uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = 'chen'`).Scan(&chenID); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusOK, e.do("PUT", "/api/v1/orgs/orbit/teams/ORB/triage-rules", e.chen, map[string]any{"rules": []map[string]any{
		{"name": "inbound to high", "match": map[string]any{"unassigned": true}, "set": map[string]any{"priority": 2}},
	}}))
	e.must(http.StatusOK, e.do("PUT", "/api/v1/orgs/orbit/teams/ORB/triage", e.chen, map[string]any{"mode": "assign", "duty": []string{chenID.String()}}))
	h := e.ihCreate("h", "")
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`))).json(t, &res)
	if n := e.count(`SELECT count(*) FROM issues i JOIN workflow_states s ON s.id = i.state_id
		WHERE i.id = $1 AND s.type = 'triage' AND i.priority = 2 AND i.assignee_id = $2 AND i.creator_id IS NULL`, *res.IssueID, chenID); n != 1 {
		t.Fatal("the rule and the duty fill did not run")
	}
	if n := e.count(`SELECT count(*) FROM issue_activity WHERE issue_id = $1 AND source = 'triage_rule'`, *res.IssueID); n == 0 {
		t.Fatal("no triage_rule activity row")
	}
	if n := e.count(`SELECT count(*) FROM issue_state_changes WHERE issue_id = $1 AND source = 'system' AND actor_id IS NULL`, *res.IssueID); n != 1 {
		t.Fatal("the state change is not a system row")
	}
	if n := e.count(`SELECT count(*) FROM events WHERE entity_id = $1 AND type = 'issue.created' AND actor_id IS NULL
		AND payload->>'source' = 'inbound_hook' AND payload ? 'triageRuleId'`, *res.IssueID); n != 1 {
		t.Fatal("event is not ids-only inbound with the rule id")
	}
}

func TestInboundHook_TriageOffFallsBackToBacklog(t *testing.T) {
	e := newEnv(t)
	e.ihTriageDefault()
	var chenID uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = 'chen'`).Scan(&chenID); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusOK, e.do("PUT", "/api/v1/orgs/orbit/teams/ORB/triage", e.chen, map[string]any{"mode": "assign", "duty": []string{chenID.String()}}))
	e.must(http.StatusOK, e.do("PUT", "/api/v1/orgs/orbit/teams/ORB/triage-rules", e.chen, map[string]any{"rules": []map[string]any{
		{"name": "r", "match": map[string]any{"unassigned": true}, "set": map[string]any{"priority": 2}},
	}}))
	// The API refuses Triage off while it is the default state; a team can still reach it (an older default).
	if _, err := e.pool.Exec(context.Background(), `UPDATE teams SET triage_enabled = false WHERE org_id = $1 AND key = 'ORB'`, e.orgID); err != nil {
		t.Fatal(err)
	}
	h := e.ihCreate("h", "")
	var res tracker.InboundResult
	e.must(http.StatusCreated, e.ihSend(h.ID.String(), h.Secret, []byte(`{"title":"t"}`))).json(t, &res)
	if n := e.count(`SELECT count(*) FROM issues i JOIN workflow_states s ON s.id = i.state_id
		WHERE i.id = $1 AND s.type = 'backlog' AND i.priority = 0 AND i.assignee_id IS NULL`, *res.IssueID); n != 1 {
		t.Fatal("the issue is not in Backlog, untouched by triage")
	}
	if n := e.count(`SELECT count(*) FROM issue_activity WHERE issue_id = $1 AND source = 'triage_rule'`, *res.IssueID); n != 0 {
		t.Fatal("a triage rule ran")
	}
}
