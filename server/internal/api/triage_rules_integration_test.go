package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-282 (decisions-T105-triage-rules.md): per-team triage rules, their
// routes and their effect on an issue that enters a triage state.

const trPath = "/api/v1/orgs/orbit/teams/ORB/triage-rules"

// trBody is the body a method of the three routes takes.
func trBody(method, ident string) map[string]any {
	if method == "POST" {
		return map[string]any{"issue": ident}
	}
	return map[string]any{"rules": []any{}}
}

func (e *env) trPut(rules ...map[string]any) tracker.TriageRules {
	e.t.Helper()
	if rules == nil {
		rules = []map[string]any{}
	}
	var out tracker.TriageRules
	e.must(http.StatusOK, e.do("PUT", trPath, e.chen, map[string]any{"rules": rules})).json(e.t, &out)
	return out
}

func trRule(name string, match, set map[string]any) map[string]any {
	return map[string]any{"name": name, "match": match, "set": set}
}

// trIssue makes an issue of ORB in a state and returns its id and identifier.
func (e *env) trIssue(state string, extra map[string]any) (uuid.UUID, string) {
	e.t.Helper()
	body := map[string]any{"team": "ORB", "title": "a ticket", "state": state}
	for k, v := range extra {
		body[k] = v
	}
	var is struct {
		ID         uuid.UUID `json:"id"`
		Identifier string    `json:"identifier"`
	}
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, body)).json(e.t, &is)
	return is.ID, is.Identifier
}

// trFacts reads the fields a rule can change, straight from the database.
type trFacts struct {
	assignee *uuid.UUID
	project  *uuid.UUID
	priority int16
	labels   int
	version  int32
}

func (e *env) trRead(id uuid.UUID) trFacts {
	e.t.Helper()
	var f trFacts
	if err := e.pool.QueryRow(context.Background(), `SELECT assignee_id, project_id, priority, version FROM issues WHERE org_id = $1 AND id = $2`,
		e.orgID, id).Scan(&f.assignee, &f.project, &f.priority, &f.version); err != nil {
		e.t.Fatal(err)
	}
	f.labels = e.count(`SELECT count(*) FROM issue_labels WHERE org_id = $1 AND issue_id = $2`, e.orgID, id)
	return f
}

func (e *env) trRuleActivity(id uuid.UUID) int {
	return e.count(`SELECT count(*) FROM issue_activity WHERE org_id = $1 AND issue_id = $2 AND source = 'triage_rule'`, e.orgID, id)
}

func (e *env) trUpdatedEvents() int {
	return e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated' AND payload->'changes' ? 'triageRules'`, e.orgID)
}

// The list, a replace, a no-op replace, an order change and a reset.
func TestTriageRules_ReplaceReset(t *testing.T) {
	e := newEnv(t)
	if got := e.must(http.StatusOK, e.do("GET", trPath, e.chen, nil)); !strings.Contains(string(got.body), `"rules":[]`) {
		t.Fatalf("new team: %s, want no rules", got.body)
	}
	bug := e.mkLabel(e.chen, map[string]any{"name": "TrBug"})
	a := trRule("First", map[string]any{"priorities": []int{1, 2}, "unassigned": true}, map[string]any{"priority": 3})
	b := trRule("Second", map[string]any{"labelIds": []uuid.UUID{bug.ID}}, map[string]any{"addLabelIds": []uuid.UUID{bug.ID}})
	got := e.trPut(a, b)
	if len(got.Rules) != 2 || got.Rules[0].Name != "First" || got.Rules[1].Name != "Second" || !got.Rules[0].Enabled {
		t.Fatalf("rules = %+v", got.Rules)
	}
	if n := e.trUpdatedEvents(); n != 1 {
		t.Fatalf("events = %d, want 1", n)
	}
	e.trPut(a, b) // the same list: no change, no event
	if n := e.trUpdatedEvents(); n != 1 {
		t.Fatalf("no-op PUT emitted: events = %d, want 1", n)
	}
	got = e.trPut(b, a)
	if got.Rules[0].Name != "Second" || e.trUpdatedEvents() != 2 {
		t.Fatalf("order change: %+v events %d", got.Rules, e.trUpdatedEvents())
	}
	// The event holds ids and a fixed word only.
	if n := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated' AND payload::text LIKE '%First%'`, e.orgID); n != 0 {
		t.Fatalf("a rule name is in an event payload")
	}
	if got = e.trPut(); len(got.Rules) != 0 {
		t.Fatalf("reset: %+v", got.Rules)
	}
	if n := e.count(`SELECT count(*) FROM triage_rule_labels`); n != 0 {
		t.Fatalf("label rows left after reset: %d", n)
	}
}

// Members read and preview, admins write, agents none; another org is 404; a
// body reference to another org's row is 400; a hidden team is 404.
func TestTriageRules_AccessAndCrossOrg(t *testing.T) {
	e := newEnv(t)
	member := e.newUser("tr-member")
	e.addMember(e.orgID, member.ID, "member")
	mtok, _ := e.newToken(member.ID, tokenOpts{pin: &e.orgID})
	e.must(http.StatusOK, e.do("GET", trPath, mtok, nil))
	if r := e.do("PUT", trPath, mtok, map[string]any{"rules": []any{}}); r.status != http.StatusForbidden {
		t.Fatalf("member PUT = %d %s, want 403", r.status, r.body)
	}
	_, ident := e.trIssue("Backlog", nil)
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", mtok, map[string]any{"issue": ident}))
	// The agent has the admin role and scope: still refused.
	agent := e.user("claude")
	testdb.MustExec(t, e.pool, `UPDATE org_members SET role = 'admin' WHERE org_id = $1 AND user_id = $2`, e.orgID, agent.ID)
	atok, _ := e.newToken(agent.ID, tokenOpts{pin: &e.orgID})
	for _, m := range []string{"GET", "PUT", "POST"} {
		p := trPath
		if m == "POST" {
			p += "/preview"
		}
		r := e.do(m, p, atok, trBody(m, ident))
		if r.status != http.StatusForbidden || r.errCode(t) != "forbidden" || !strings.Contains(string(r.body), "triage rules are not available to agent users") {
			t.Fatalf("agent %s = %d %s, want 403 forbidden with the route's words", m, r.status, r.body)
		}
	}

	other := e.newOrg("tr-other", "OTH")
	admin := e.newUser("tr-other-admin")
	e.addMember(other, admin.ID, "admin")
	otok, _ := e.newToken(admin.ID, tokenOpts{pin: &other})
	for _, m := range []string{"GET", "PUT", "POST"} {
		p, p2 := trPath, "/api/v1/orgs/orbit/teams/OTH/triage-rules"
		if m == "POST" {
			p, p2 = p+"/preview", p2+"/preview"
		}
		if r := e.do(m, p, otok, trBody(m, ident)); r.status != http.StatusNotFound {
			t.Fatalf("other org admin %s orbit = %d, want 404", m, r.status)
		}
		if r := e.do(m, p2, e.chen, trBody(m, ident)); r.status != http.StatusNotFound {
			t.Fatalf("orbit admin %s OTH = %d, want 404", m, r.status)
		}
	}

	// Body references to another org's label, project and user, and bad values.
	otherLabel := e.trLabelIn("tr-other", otok, "OtherLabel")
	var oproj tracker.Project
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/tr-other/projects", otok, map[string]any{"name": "other proj"})).json(t, &oproj)
	stranger := e.newUser("tr-stranger")
	e.addMember(other, stranger.ID, "member")
	prio := 9
	for name, rule := range map[string]map[string]any{
		"other org label match":  trRule("x", map[string]any{"labelIds": []uuid.UUID{otherLabel}}, map[string]any{"priority": 1}),
		"other org label add":    trRule("x", nil, map[string]any{"addLabelIds": []uuid.UUID{otherLabel}}),
		"other org project":      trRule("x", nil, map[string]any{"projectId": oproj.ID}),
		"other org project cond": trRule("x", map[string]any{"projectId": oproj.ID}, map[string]any{"priority": 1}),
		"other org assignee":     trRule("x", nil, map[string]any{"assigneeId": stranger.ID}),
		"made-up assignee":       trRule("x", nil, map[string]any{"assigneeId": uuid.New()}),
		"no action":              trRule("x", map[string]any{"unassigned": true}, map[string]any{}),
		"empty name":             trRule(" ", nil, map[string]any{"priority": 1}),
		"long name":              trRule(strings.Repeat("n", 81), nil, map[string]any{"priority": 1}),
		"bad priority":           trRule("x", nil, map[string]any{"priority": prio}),
		"bad match priority":     trRule("x", map[string]any{"priorities": []int{7}}, map[string]any{"priority": 1}),
		"newline in name":        trRule("a\nb", nil, map[string]any{"priority": 1}),
		"bidi override in name":  trRule("a\u202eb", nil, map[string]any{"priority": 1}),
		"zero width in name":     trRule("a\u200bb", nil, map[string]any{"priority": 1}),
		"line separator in name": trRule("a\u2028b", nil, map[string]any{"priority": 1}),
	} {
		r := e.do("PUT", trPath, e.chen, map[string]any{"rules": []any{rule}})
		if r.status != http.StatusBadRequest || r.errCode(t) != "validation_failed" {
			t.Fatalf("%s: %d %s, want 400 validation_failed", name, r.status, r.body)
		}
	}
	for name, body := range map[string]any{"no rules": map[string]any{}, "null rules": map[string]any{"rules": nil}} {
		if r := e.do("PUT", trPath, e.chen, body); r.status != http.StatusBadRequest {
			t.Fatalf("%s: %d %s, want 400", name, r.status, r.body)
		}
	}
	// Preview: another org's issue, a made-up one, an issue of another team: 400.
	for name, ref := range map[string]string{"made-up": "ORB-999", "empty": ""} {
		if r := e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": ref}); r.status != http.StatusBadRequest {
			t.Fatalf("preview %s = %d %s, want 400", name, r.status, r.body)
		}
	}
	e.mkTeam("TRB")
	var bi struct{ Identifier string }
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "TRB", "title": "x"})).json(t, &bi)
	if r := e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": bi.Identifier}); r.status != http.StatusBadRequest {
		t.Fatalf("preview of another team's issue = %d %s, want 400", r.status, r.body)
	}
	if n := e.trUpdatedEvents(); n != 0 {
		t.Fatalf("refused writes emitted %d events", n)
	}

	// A hidden team is 404 for read, preview and write alike (T20).
	hidden := e.newUser("tr-hidden")
	e.addMember(e.orgID, hidden.ID, "member")
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, hidden.ID)
	htok, _ := e.newToken(hidden.ID, tokenOpts{pin: &e.orgID})
	for _, m := range []string{"GET", "POST"} { // a write needs the admin role first: 403, never reaching the team
		p := trPath
		if m == "POST" {
			p += "/preview"
		}
		if r := e.do(m, p, htok, trBody(m, ident)); r.status != http.StatusNotFound {
			t.Fatalf("hidden team %s = %d %s, want 404", m, r.status, r.body)
		}
	}
}

func (e *env) trLabelIn(org, token, name string) uuid.UUID {
	e.t.Helper()
	var l tracker.Label
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/"+org+"/labels", token, map[string]any{"name": name})).json(e.t, &l)
	return l.ID
}

// An issue made in Triage meets the first matching rule; a disabled rule and a
// non-matching rule do nothing; the timeline and the event name the rule.
func TestTriageRules_CreateInTriage(t *testing.T) {
	e := newEnv(t)
	label := e.mkLabel(e.chen, map[string]any{"name": "Routed"})
	var proj tracker.Project
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "intake", "teams": []string{"ORB"}})).json(t, &proj)
	agent := e.user("claude")
	e.trPut(
		trRule("Off", nil, map[string]any{"priority": 4}),
		trRule("Urgent to the agent", map[string]any{"priorities": []int{1}, "unassigned": true},
			map[string]any{"assigneeId": agent.ID, "projectId": proj.ID, "addLabelIds": []uuid.UUID{label.ID}}),
		trRule("Everything else", nil, map[string]any{"priority": 3}),
	)
	// Switch the first rule off.
	rules := e.trPutDisabled("Off")

	id, ident := e.trIssue("Triage", map[string]any{"priority": 1})
	f := e.trRead(id)
	if f.assignee == nil || *f.assignee != agent.ID || f.project == nil || *f.project != proj.ID || f.labels != 1 || f.priority != 1 {
		t.Fatalf("rule 2 did not apply: %+v", f)
	}
	acts := e.issueActivity(ident)
	var named int
	for _, a := range acts {
		if a.Source == "triage_rule" {
			named++
			if a.Actor != nil || a.RuleName == nil || *a.RuleName != "Urgent to the agent" {
				t.Fatalf("rule activity = %+v", a)
			}
		}
	}
	if named != 3 {
		t.Fatalf("rule activity rows = %d, want 3 (assignee, project, label)", named)
	}
	var payload string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload::text FROM events WHERE org_id = $1 AND type = 'issue.created' AND entity_id = $2`, e.orgID, id).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, rules.Rules[1].ID.String()) || strings.Contains(payload, "Urgent") || strings.Contains(payload, "a ticket") {
		t.Fatalf("created payload = %s, want the rule id and no name or title", payload)
	}

	// First match wins: an urgent issue meets rule 2 only; a normal one meets rule 3.
	id2, _ := e.trIssue("Triage", nil)
	if f := e.trRead(id2); f.priority != 3 || f.assignee != nil || f.labels != 0 {
		t.Fatalf("rule 3 only: %+v", f)
	}
	// An issue made outside Triage meets no rule.
	id3, _ := e.trIssue("Backlog", map[string]any{"priority": 1})
	if f := e.trRead(id3); f.assignee != nil || f.project != nil || f.priority != 1 {
		t.Fatalf("backlog issue changed: %+v", f)
	}
	// A value the caller set is never overwritten: the rule skips it.
	chen := e.user("chen")
	id4, _ := e.trIssue("Triage", map[string]any{"priority": 1, "assignee": "chen"})
	// Rule 2 needs "unassigned", so rule 3 meets it; its priority is the caller's too.
	if f := e.trRead(id4); f.assignee == nil || *f.assignee != chen.ID || f.priority != 1 || f.project != nil || f.labels != 0 {
		t.Fatalf("caller's values overwritten: %+v", f)
	}
}

// trPutDisabled reads the rules and writes them back with one rule off.
func (e *env) trPutDisabled(name string) tracker.TriageRules {
	e.t.Helper()
	cur := e.trPutRaw()
	var in []map[string]any
	for _, r := range cur.Rules {
		in = append(in, map[string]any{"name": r.Name, "enabled": r.Name != name, "match": r.Match, "set": r.Set})
	}
	return e.trPut(in...)
}

func (e *env) trPutRaw() tracker.TriageRules {
	e.t.Helper()
	var out tracker.TriageRules
	e.must(http.StatusOK, e.do("GET", trPath, e.chen, nil)).json(e.t, &out)
	return out
}

// A move into Triage applies the rule once. Loop guard: a later edit in
// Triage does not run it again, a rule never moves the state itself, and
// leaving and entering again finds nothing left to change.
func TestTriageRules_MoveIntoTriageAndLoopGuard(t *testing.T) {
	e := newEnv(t)
	agent := e.user("claude")
	e.trPut(trRule("Intake", map[string]any{"unassigned": true}, map[string]any{"assigneeId": agent.ID, "priority": 2}))
	id, ident := e.trIssue("Backlog", nil)
	if f := e.trRead(id); f.assignee != nil {
		t.Fatalf("backlog issue changed: %+v", f)
	}
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"state": "Triage"}))
	f := e.trRead(id)
	if f.assignee == nil || *f.assignee != agent.ID || f.priority != 2 {
		t.Fatalf("rule did not apply on the move: %+v", f)
	}
	if n := e.trRuleActivity(id); n != 2 {
		t.Fatalf("rule activity = %d, want 2", n)
	}
	var state string
	if err := e.pool.QueryRow(context.Background(), `SELECT s.name FROM issues i JOIN workflow_states s ON s.id = i.state_id WHERE i.id = $1`, id).Scan(&state); err != nil || state != "Triage" {
		t.Fatalf("state = %q %v, want Triage (a rule never moves the state)", state, err)
	}
	// An edit while in Triage: no rule run. The user unassigns; it stays.
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"assignee": nil, "title": "edited"}))
	f = e.trRead(id)
	if f.assignee != nil || e.trRuleActivity(id) != 2 {
		t.Fatalf("rule ran again on an edit: %+v activity %d", f, e.trRuleActivity(id))
	}
	// Out and in again: the rule runs again (the issue is unassigned), once.
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"state": "Todo"}))
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"state": "Triage"}))
	if f = e.trRead(id); f.assignee == nil {
		t.Fatalf("rule did not run on the second entry: %+v", f)
	}
	if n := e.trRuleActivity(id); n != 3 { // only the assignee changed: priority was already 2
		t.Fatalf("rule activity after the second entry = %d, want 3", n)
	}
	// One event per write: the move's event carries the rule id and the changes.
	var changes string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload->>'triageRuleId' FROM events WHERE org_id = $1 AND type = 'issue.updated' AND entity_id = $2 AND payload ? 'triageRuleId'  LIMIT 1`, e.orgID, id).Scan(&changes); err != nil || changes == "" {
		t.Fatalf("no issue.updated with triageRuleId: %v", err)
	}
	// Moving from Triage to Triage-type is not an entry: version stays on a no-op.
	v := e.trRead(id).version
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"state": "Triage"}))
	if e.trRead(id).version != v {
		t.Fatal("a PATCH to the same state wrote")
	}
	// A caller's explicit assignee in the same PATCH wins over the rule.
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"state": "Todo", "assignee": "chen"}))
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident, e.chen, map[string]any{"state": "Triage", "assignee": "chen"}))
	if f = e.trRead(id); f.assignee == nil || *f.assignee != e.user("chen").ID {
		t.Fatalf("the caller's assignee was overwritten: %+v", f)
	}
}

// A rule never gives access (T20): an assignee who cannot see the team is
// skipped and flagged; the rest of the rule still applies.
func TestTriageRules_NoAccessAssigneeSkippedAndFlagged(t *testing.T) {
	e := newEnv(t)
	e.mkTeam("TRC")
	u := e.newUser("tr-selected")
	e.addMember(e.orgID, u.ID, "member")
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, u.ID)
	// u sees no team: the PUT refuses it.
	r := e.do("PUT", trPath, e.chen, map[string]any{"rules": []any{trRule("r", nil, map[string]any{"assigneeId": u.ID})}})
	if r.status != http.StatusBadRequest {
		t.Fatalf("PUT with an assignee who cannot see the team = %d %s, want 400", r.status, r.body)
	}
	// u sees ORB at first, then loses it.
	testdb.MustExec(t, e.pool, `INSERT INTO team_members (org_id, user_id, team_id) SELECT $1, $2, id FROM teams WHERE org_id = $1 AND key = 'ORB'`, e.orgID, u.ID)
	e.trPut(trRule("r", nil, map[string]any{"assigneeId": u.ID, "priority": 2}))
	testdb.MustExec(t, e.pool, `DELETE FROM team_members WHERE org_id = $1 AND user_id = $2`, e.orgID, u.ID)
	got := e.trPutRaw()
	if got.Rules[0].Problem == nil || *got.Rules[0].Problem != "assignee_no_access" {
		t.Fatalf("problem = %v, want assignee_no_access", got.Rules[0].Problem)
	}
	id, ident := e.trIssue("Triage", nil)
	if f := e.trRead(id); f.assignee != nil || f.priority != 2 {
		t.Fatalf("assignee set without access, or the rest skipped: %+v", f)
	}
	var pv tracker.TriagePreview
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": ident})).json(t, &pv)
	if !pv.Matched || len(pv.Skipped) != 1 || pv.Skipped[0].Reason != "assignee_no_access" {
		t.Fatalf("preview = %+v", pv)
	}
}

// The dry run writes nothing and says what would change.
func TestTriageRules_Preview(t *testing.T) {
	e := newEnv(t)
	e.trPut(trRule("Urgent", map[string]any{"priorities": []int{1}}, map[string]any{"priority": 2}))
	id, ident := e.trIssue("Backlog", map[string]any{"priority": 1})
	v, evs := e.trRead(id).version, e.countAllEvents()
	var pv tracker.TriagePreview
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": ident})).json(t, &pv)
	if !pv.Matched || pv.RuleName == nil || *pv.RuleName != "Urgent" || len(pv.Changes) != 1 || pv.Changes[0] != "priority" {
		t.Fatalf("preview = %+v", pv)
	}
	if e.trRead(id).version != v || e.countAllEvents() != evs || e.trRuleActivity(id) != 0 {
		t.Fatal("the preview wrote")
	}
	_, other := e.trIssue("Backlog", nil)
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": other})).json(t, &pv)
	if pv.Matched || pv.RuleID != nil || len(pv.Changes) != 0 {
		t.Fatalf("no-match preview = %+v", pv)
	}
}

// A project delete removes the rules that match on it (a condition must never
// widen); a rule that only sets it keeps working with less.
func TestTriageRules_ProjectDelete(t *testing.T) {
	e := newEnv(t)
	var matchP, setP tracker.Project
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "m"})).json(t, &matchP)
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "s"})).json(t, &setP)
	e.trPut(
		trRule("match", map[string]any{"projectId": matchP.ID}, map[string]any{"priority": 1}),
		trRule("set", nil, map[string]any{"projectId": setP.ID, "priority": 2}),
	)
	testdb.MustExec(t, e.pool, `DELETE FROM projects WHERE org_id = $1 AND id = ANY($2)`, e.orgID, []uuid.UUID{matchP.ID, setP.ID})
	got := e.trPutRaw()
	if len(got.Rules) != 1 || got.Rules[0].Name != "set" || got.Rules[0].Set.ProjectID != nil {
		t.Fatalf("rules after project delete = %+v", got.Rules)
	}
}

// A rule never points at a project the team cannot see: at the PUT (400, for the
// action and for the condition) and at run time (skipped, flagged project_no_access).
func TestTriageRules_ProjectOpenToTeam(t *testing.T) {
	e := newEnv(t)
	e.mkTeam("TRB")
	var other, open, linked tracker.Project
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "b-only", "teams": []string{"TRB"}})).json(t, &other)
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "no-teams"})).json(t, &open)
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "orb-linked", "teams": []string{"ORB"}})).json(t, &linked)
	for name, rule := range map[string]map[string]any{
		"set a project of another team":   trRule("x", nil, map[string]any{"projectId": other.ID}),
		"match a project of another team": trRule("x", map[string]any{"projectId": other.ID}, map[string]any{"priority": 1}),
	} {
		if r := e.do("PUT", trPath, e.chen, map[string]any{"rules": []any{rule}}); r.status != http.StatusBadRequest || r.errCode(t) != "validation_failed" {
			t.Fatalf("%s: %d %s, want 400 validation_failed", name, r.status, r.body)
		}
	}
	e.trPut(trRule("open", nil, map[string]any{"projectId": open.ID}), trRule("linked", map[string]any{"projectId": linked.ID}, map[string]any{"priority": 2}))
	// The project is moved to the other team after the PUT.
	testdb.MustExec(t, e.pool, `DELETE FROM project_teams WHERE org_id = $1 AND project_id = $2`, e.orgID, linked.ID)
	testdb.MustExec(t, e.pool, `INSERT INTO project_teams (org_id, project_id, team_id) SELECT $1, $2, id FROM teams WHERE org_id = $1 AND key = 'TRB'`, e.orgID, linked.ID)
	testdb.MustExec(t, e.pool, `UPDATE triage_rules SET set_project_id = $2, match_project_id = NULL, name = 'moved' WHERE org_id = $1 AND name = 'open'`, e.orgID, linked.ID)
	got := e.trPutRaw()
	if got.Rules[0].Problem == nil || *got.Rules[0].Problem != "project_no_access" {
		t.Fatalf("problem = %v, want project_no_access", got.Rules[0].Problem)
	}
	id, ident := e.trIssue("Triage", nil)
	if f := e.trRead(id); f.project != nil {
		t.Fatalf("the rule set a project that is not open to the team: %+v", f)
	}
	var pv tracker.TriagePreview
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": ident})).json(t, &pv)
	if !pv.Matched || len(pv.Skipped) != 1 || pv.Skipped[0].Reason != "project_no_access" {
		t.Fatalf("preview = %+v", pv)
	}
}

// A rule whose only action vanished (its project was deleted, through the API) is
// flagged no_action, never shadows a later rule, and does not block a PUT of the list.
func TestTriageRules_NoActionAfterProjectDelete(t *testing.T) {
	e := newEnv(t)
	var proj tracker.Project
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "doomed"})).json(t, &proj)
	e.trPut(trRule("only project", nil, map[string]any{"projectId": proj.ID}), trRule("later", nil, map[string]any{"priority": 3}))
	e.must(http.StatusNoContent, e.do("DELETE", "/api/v1/orgs/orbit/projects/"+proj.ID.String(), e.chen, nil))
	got := e.trPutRaw()
	if len(got.Rules) != 2 || got.Rules[0].Problem == nil || *got.Rules[0].Problem != "no_action" {
		t.Fatalf("rules = %+v, want rule 1 flagged no_action", got.Rules)
	}
	// The engine skips it: the later rule runs.
	id, _ := e.trIssue("Triage", nil)
	if f := e.trRead(id); f.priority != 3 {
		t.Fatalf("the no-action rule shadowed the next rule: %+v", f)
	}
	// The list goes back unchanged (and with the other rule edited).
	var in []map[string]any
	for _, r := range got.Rules {
		set := r.Set
		if r.Name == "later" {
			set.Priority = func() *int { p := 4; return &p }()
		}
		in = append(in, map[string]any{"name": r.Name, "enabled": r.Enabled, "match": r.Match, "set": set})
	}
	e.trPut(in...)
	// A NEW rule with no action is still refused.
	in = append(in, trRule("new empty", nil, map[string]any{}))
	if r := e.do("PUT", trPath, e.chen, map[string]any{"rules": in}); r.status != http.StatusBadRequest {
		t.Fatalf("new rule with no action = %d %s, want 400", r.status, r.body)
	}
}

// A move INTO triage from another state fills only empty fields; a create keeps
// the rule's values; a label the issue has is not added twice; an archived label
// is not added and is flagged.
func TestTriageRules_ReentryFillsEmptyOnlyAndLabels(t *testing.T) {
	e := newEnv(t)
	agent := e.user("claude")
	chen := e.user("chen")
	present := e.mkLabel(e.chen, map[string]any{"name": "Present"})
	gone := e.mkLabel(e.chen, map[string]any{"name": "Gone"})
	e.trPut(trRule("route", nil, map[string]any{"assigneeId": agent.ID, "priority": 2, "addLabelIds": []uuid.UUID{present.ID, gone.ID}}))
	testdb.MustExec(t, e.pool, `UPDATE labels SET archived_at = now() WHERE id = $1`, gone.ID)
	if got := e.trPutRaw(); got.Rules[0].Problem == nil || *got.Rules[0].Problem != "label_archived" {
		t.Fatalf("problem = %v, want label_archived", got.Rules[0].Problem)
	}
	// Created in Triage with the label already on it: not added twice, the archived one not added.
	id, ident := e.trIssue("Triage", map[string]any{"labels": []string{"Present"}})
	if f := e.trRead(id); f.labels != 1 || f.assignee == nil || *f.assignee != agent.ID || f.priority != 2 {
		t.Fatalf("create: %+v, want one label and the rule's assignee and priority", f)
	}
	var pv tracker.TriagePreview
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": ident})).json(t, &pv)
	if len(pv.Changes) != 0 || len(pv.Skipped) != 1 || pv.Skipped[0].Reason != "label_archived" {
		t.Fatalf("preview = %+v, want nothing to change and label_archived skipped", pv)
	}
	// Re-entry: a manual assignee and a manual priority stay; the empty fields are filled.
	id2, ident2 := e.trIssue("Backlog", map[string]any{"assignee": "chen"})
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident2, e.chen, map[string]any{"state": "Triage"}))
	f := e.trRead(id2)
	if f.assignee == nil || *f.assignee != chen.ID || f.priority != 2 || f.labels != 1 {
		t.Fatalf("re-entry: %+v, want chen kept, priority filled, the live label added", f)
	}
	id3, ident3 := e.trIssue("Backlog", map[string]any{"priority": 4})
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident3, e.chen, map[string]any{"state": "Triage"}))
	if f := e.trRead(id3); f.priority != 4 || f.assignee == nil || *f.assignee != agent.ID {
		t.Fatalf("re-entry with a priority: %+v, want priority 4 kept and the assignee filled", f)
	}
	// The caller naming the SAME value as the current one still counts as theirs.
	id4, ident4 := e.trIssue("Backlog", nil)
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+ident4, e.chen, map[string]any{"state": "Triage", "priority": 0}))
	if f := e.trRead(id4); f.priority != 0 {
		t.Fatalf("a priority named in the request was overwritten: %+v", f)
	}
}

// LAUN-390 (decisions-T105 #33): mode all runs every matching rule in order; the
// first rule to set a field keeps it. The mode is validated and saved by the PUT.
func TestTriageRules_AllMode(t *testing.T) {
	e := newEnv(t)
	label := e.mkLabel(e.chen, map[string]any{"name": "Second"})
	e.must(http.StatusBadRequest, e.do("PUT", trPath, e.chen, map[string]any{"rules": []any{}, "mode": "some"}))
	var got tracker.TriageRules
	e.must(http.StatusOK, e.do("PUT", trPath, e.chen, map[string]any{"mode": "all", "rules": []map[string]any{
		trRule("First", nil, map[string]any{"priority": 2}),
		trRule("Second", nil, map[string]any{"priority": 3, "addLabelIds": []uuid.UUID{label.ID}}),
	}})).json(t, &got)
	if got.Mode != "all" || len(got.Rules) != 2 {
		t.Fatalf("put answer = %+v", got)
	}
	// The mode alone (rules the same) is a change: team.updated.
	before := e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated'`, e.orgID)
	e.must(http.StatusOK, e.do("PUT", trPath, e.chen, map[string]any{"mode": "first", "rules": []map[string]any{
		trRule("First", nil, map[string]any{"priority": 2}),
		trRule("Second", nil, map[string]any{"priority": 3, "addLabelIds": []uuid.UUID{label.ID}}),
	}})).json(t, &got)
	if got.Mode != "first" || e.count(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'team.updated'`, e.orgID) != before+1 {
		t.Fatalf("mode-only change: %+v", got)
	}
	// Mode absent keeps it.
	e.must(http.StatusOK, e.do("PUT", trPath, e.chen, map[string]any{"mode": "all", "rules": []map[string]any{
		trRule("First", nil, map[string]any{"priority": 2}),
		trRule("Second", nil, map[string]any{"priority": 3, "addLabelIds": []uuid.UUID{label.ID}}),
	}}))
	e.must(http.StatusOK, e.do("PUT", trPath, e.chen, map[string]any{"rules": []map[string]any{
		trRule("First", nil, map[string]any{"priority": 2}),
		trRule("Second", nil, map[string]any{"priority": 3, "addLabelIds": []uuid.UUID{label.ID}}),
	}})).json(t, &got)
	if got.Mode != "all" {
		t.Fatalf("absent mode changed it: %+v", got)
	}

	id, ident := e.trIssue("Triage", nil)
	f := e.trRead(id)
	if f.priority != 2 || f.labels != 1 {
		t.Fatalf("both rules should run, the first keeps the priority: %+v", f)
	}
	names := map[string]int{}
	for _, a := range e.issueActivity(ident) {
		if a.Source == "triage_rule" && a.RuleName != nil {
			names[*a.RuleName]++
		}
	}
	if names["First"] != 1 || names["Second"] != 1 {
		t.Fatalf("activity by rule = %v, want one row each (priority, label)", names)
	}
	var payload string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload::text FROM events WHERE org_id = $1 AND type = 'issue.created' AND entity_id = $2`, e.orgID, id).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "triageRuleIds") || strings.Contains(payload, "Second") {
		t.Fatalf("payload = %s, want ids only", payload)
	}

	var pv tracker.TriagePreview
	fresh := e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "preview me"}) // the routed issue already holds the values
	e.must(http.StatusOK, e.do("POST", trPath+"/preview", e.chen, map[string]any{"issue": fresh.Identifier})).json(t, &pv)
	if len(pv.Rules) != 2 {
		t.Fatalf("preview rules = %+v", pv)
	}
	// Per-rule content: First changes the priority, Second only adds its label and
	// skips the priority an earlier rule took.
	r0, r1 := pv.Rules[0], pv.Rules[1]
	if r0.RuleName != "First" || len(r0.Changes) != 1 || r0.Changes[0] != "priority" || len(r0.Skipped) != 0 {
		t.Fatalf("preview rule 0 = %+v", r0)
	}
	if r1.RuleName != "Second" || len(r1.Skipped) != 1 || r1.Skipped[0] != (tracker.TriageSkip{Field: "priority", Reason: "earlier_rule"}) {
		t.Fatalf("preview rule 1 = %+v", r1)
	}
}

// LAUN-390 (decisions-T105 #34): an issue moved to a triage state of another team
// meets that team's rules, filling only empty fields; the rows are the rule's.
func TestTriageRules_MoveToOtherTeamTriage(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	label := e.mkLabel(e.chen, map[string]any{"name": "Routed"})
	webPath := "/api/v1/orgs/orbit/teams/WEB/triage-rules"
	e.must(http.StatusOK, e.do("PUT", webPath, e.chen, map[string]any{"rules": []map[string]any{
		trRule("Web intake", nil, map[string]any{"priority": 2, "addLabelIds": []uuid.UUID{label.ID}}),
	}}))

	a, _ := e.trIssue("Backlog", nil)
	var ar struct{ Identifier string }
	if err := e.pool.QueryRow(context.Background(), `SELECT 'ORB-' || number FROM issues WHERE org_id = $1 AND id = $2`, e.orgID, a).Scan(&ar.Identifier); err != nil {
		t.Fatal(err)
	}
	res, r := e.moveIssue(e.chen, ar.Identifier, map[string]any{"team": "WEB", "state": "Triage"})
	if r.status != http.StatusOK || res.Issue.Priority != 2 {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	if f := e.trRead(a); f.priority != 2 || f.labels != 1 {
		t.Fatalf("rule did not run on the move: %+v", f)
	}
	if e.trRuleActivity(a) != 2 {
		t.Fatalf("rule activity rows = %d, want 2 (priority, label)", e.trRuleActivity(a))
	}
	var payload string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload::text FROM events WHERE org_id = $1 AND type = 'issue.moved' AND entity_id = $2 AND payload->>'direction' = 'in'`, e.orgID, a).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, "triageRuleId") || strings.Contains(payload, "Web intake") {
		t.Fatalf("moved-in payload = %s", payload)
	}

	// A priority the issue has is kept (a move fills only empty fields).
	b, _ := e.trIssue("Backlog", map[string]any{"priority": 4})
	var bid string
	if err := e.pool.QueryRow(context.Background(), `SELECT 'ORB-' || number FROM issues WHERE org_id = $1 AND id = $2`, e.orgID, b).Scan(&bid); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusOK, e.do("POST", "/api/v1/orgs/orbit/issues/"+bid+"/move", e.chen, map[string]any{"team": "WEB", "state": "Triage"}))
	if f := e.trRead(b); f.priority != 4 {
		t.Fatalf("priority overwritten by the move: %+v", f)
	}

	// A move to a non-triage state meets no rule.
	c, _ := e.trIssue("Backlog", nil)
	var cid string
	if err := e.pool.QueryRow(context.Background(), `SELECT 'ORB-' || number FROM issues WHERE org_id = $1 AND id = $2`, e.orgID, c).Scan(&cid); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusOK, e.do("POST", "/api/v1/orgs/orbit/issues/"+cid+"/move", e.chen, map[string]any{"team": "WEB", "state": "Todo"}))
	if f := e.trRead(c); f.priority != 0 || f.labels != 0 {
		t.Fatalf("a move to Todo ran a rule: %+v", f)
	}
}

// LAUN-390: a move into another team's Triage in mode all: two rules, an
// earlier_rule skip, an assignee who cannot see the target team and a project
// that is not open to it (both skipped at run time), one version bump.
func TestTriageRules_MoveAllModeSkips(t *testing.T) {
	e := newEnv(t)
	e.mvTeam("WEB")
	ctx := context.Background()
	var webID, orbID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'WEB'`, e.orgID).Scan(&webID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'ORB'`, e.orgID).Scan(&orbID); err != nil {
		t.Fatal(err)
	}
	agent := e.user("claude")
	// The agent sees WEB when the rules are saved, and loses it afterwards.
	e.exec(`UPDATE org_members SET role = 'member', team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, agent.ID)
	e.exec(`INSERT INTO team_members (org_id, user_id, team_id) VALUES ($1, $2, $3)`, e.orgID, agent.ID, webID)
	var proj tracker.Project
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/projects", e.chen, map[string]any{"name": "web intake", "teams": []string{"WEB"}})).json(t, &proj)
	l1 := e.mkLabel(e.chen, map[string]any{"name": "One"})
	l2 := e.mkLabel(e.chen, map[string]any{"name": "Two"})
	webPath := "/api/v1/orgs/orbit/teams/WEB/triage-rules"
	e.must(http.StatusOK, e.do("PUT", webPath, e.chen, map[string]any{"mode": "all", "rules": []map[string]any{
		trRule("One", nil, map[string]any{"priority": 2, "assigneeId": agent.ID, "projectId": proj.ID, "addLabelIds": []uuid.UUID{l1.ID}}),
		trRule("Two", nil, map[string]any{"priority": 3, "addLabelIds": []uuid.UUID{l2.ID}}),
	}}))
	e.exec(`DELETE FROM team_members WHERE org_id = $1 AND user_id = $2 AND team_id = $3`, e.orgID, agent.ID, webID)
	e.exec(`DELETE FROM project_teams WHERE org_id = $1 AND project_id = $2`, e.orgID, proj.ID)
	e.exec(`INSERT INTO project_teams (org_id, project_id, team_id) VALUES ($1, $2, $3)`, e.orgID, proj.ID, orbID)

	is := e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "to move"})
	old := e.trRead(is.ID)
	res, r := e.moveIssue(e.chen, is.Identifier, map[string]any{"team": "WEB", "state": "Triage"})
	if r.status != http.StatusOK {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	f := e.trRead(is.ID)
	if f.priority != 2 || f.assignee != nil || f.project != nil || f.labels != 2 {
		t.Fatalf("after the move: %+v (rule One keeps the priority; assignee and project skipped; both labels added)", f)
	}
	if f.version != old.version+1 || res.Issue.Version != old.version+1 {
		t.Fatalf("version = %d (answer %d), want %d", f.version, res.Issue.Version, old.version+1)
	}
	names := map[string]int{}
	for _, a := range e.issueActivity(res.Issue.Identifier) {
		if a.Source == "triage_rule" && a.RuleName != nil {
			names[*a.RuleName]++
		}
	}
	if names["One"] != 2 || names["Two"] != 1 {
		t.Fatalf("activity by rule = %v, want One: priority and label, Two: label", names)
	}

	// The preview of a WEB issue names each rule's skips.
	w := e.createIssue(e.chen, map[string]any{"team": "WEB", "title": "preview me"})
	var pv tracker.TriagePreview
	e.must(http.StatusOK, e.do("POST", webPath+"/preview", e.chen, map[string]any{"issue": w.Identifier})).json(t, &pv)
	if len(pv.Rules) != 2 {
		t.Fatalf("preview = %+v", pv)
	}
	one, two := pv.Rules[0], pv.Rules[1]
	if one.RuleName != "One" || len(one.Changes) != 2 ||
		!containsSkip(one.Skipped, "assignee", "assignee_no_access") || !containsSkip(one.Skipped, "project", "project_no_access") {
		t.Fatalf("preview rule One = %+v", one)
	}
	if two.RuleName != "Two" || len(two.Changes) != 1 || two.Changes[0] != "labels" || !containsSkip(two.Skipped, "priority", "earlier_rule") {
		t.Fatalf("preview rule Two = %+v", two)
	}
}

func containsSkip(sk []tracker.TriageSkip, field, reason string) bool {
	for _, s := range sk {
		if s.Field == field && s.Reason == reason {
			return true
		}
	}
	return false
}
