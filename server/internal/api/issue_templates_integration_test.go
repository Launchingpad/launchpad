package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-255 (decisions-T79-issue-templates.md): issue templates.

const itPath = O + "/issue-templates"

func (e *env) itCreate(token string, body map[string]any) tracker.IssueTemplate {
	e.t.Helper()
	var t tracker.IssueTemplate
	e.must(201, e.do("POST", itPath, token, body)).json(e.t, &t)
	return t
}

func (e *env) itList(token, query string) []tracker.IssueTemplate {
	e.t.Helper()
	var l struct {
		Items []tracker.IssueTemplate `json:"items"`
	}
	e.must(200, e.do("GET", itPath+query, token, nil)).json(e.t, &l)
	return l.Items
}

func (e *env) itLabel(name, team string) string {
	e.t.Helper()
	body := map[string]any{"name": name}
	if team != "" {
		body["team"] = team
	}
	return e.mkLabel(e.chen, body).ID.String()
}

func TestIssueTemplates_CRUDLimitsAndDefault(t *testing.T) {
	e := newEnv(t)
	lab := e.itLabel("tpl-bug", "")
	tm := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Bug", "title": "Bug: ", "description": "Steps:",
		"priority": 2, "estimate": 3, "labelIds": []string{lab, lab}, "isDefault": true})
	if tm.TeamKey == nil || *tm.TeamKey != "ORB" || !tm.IsDefault || len(tm.LabelIDs) != 1 || tm.Priority == nil || *tm.Priority != 2 {
		t.Fatalf("created %+v", tm)
	}
	org := e.itCreate(e.chen, map[string]any{"name": "Chore", "description": "Do it"})
	if org.TeamID != nil || org.LabelIDs == nil {
		t.Fatalf("org template %+v", org)
	}
	// An agent token (read, write) reads, never writes.
	expectCode(t, e.do("POST", itPath, e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", itPath+"/"+org.ID.String(), e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", itPath+"/"+org.ID.String(), e.claude, nil), 403, "insufficient_scope")
	if l := e.itList(e.claude, ""); len(l) != 2 || l[0].TeamID != nil {
		t.Fatalf("list (org first) %+v", l)
	}
	if l := e.itList(e.chen, "?team=ORB"); len(l) != 2 {
		t.Fatalf("?team=ORB %+v", l)
	}
	expectCode(t, e.do("GET", itPath+"?team=ZZZ", e.chen, nil), 404, "not_found")

	// Names are unique in a scope, ignoring case; the same name in another scope is fine.
	expectCode(t, e.do("POST", itPath, e.chen, map[string]any{"team": "ORB", "name": "bUG"}), 409, "conflict")
	e.itCreate(e.chen, map[string]any{"name": "bug"})
	// Validation: org template rules, ranges, unknown references.
	for name, body := range map[string]map[string]any{
		"blank name":       {"name": " "},
		"org default":      {"name": "x", "isDefault": true},
		"org state":        {"name": "x", "stateId": uuid.NewString()},
		"unknown state":    {"team": "ORB", "name": "x", "stateId": uuid.NewString()},
		"unknown team":     {"team": "ZZZ", "name": "x"},
		"unknown project":  {"name": "x", "projectId": uuid.NewString()},
		"unknown assignee": {"name": "x", "assigneeId": uuid.NewString()},
		"unknown label":    {"name": "x", "labelIds": []string{uuid.NewString()}},
		"priority":         {"name": "x", "priority": 9},
		"estimate":         {"name": "x", "estimate": 5000},
		"long title":       {"name": "x", "title": strings.Repeat("t", 501)},
		"nul":              {"name": "x", "description": "a\x00b"},
	} {
		if r := e.do("POST", itPath, e.chen, body); r.status != 400 {
			t.Errorf("%s: status %d, want 400: %s", name, r.status, r.body)
		}
	}
	// An org template takes no team label.
	teamLab := e.itLabel("orb-only", "ORB")
	expectCode(t, e.do("POST", itPath, e.chen, map[string]any{"name": "x", "labelIds": []string{teamLab}}), 400, "validation_failed")
	e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "With team label", "labelIds": []string{teamLab}})

	// One default per team: a new default clears the old one.
	d2 := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Feature", "isDefault": true})
	var defaults []string
	for _, x := range e.itList(e.chen, "") {
		if x.IsDefault {
			defaults = append(defaults, x.Name)
		}
	}
	if len(defaults) != 1 || defaults[0] != "Feature" {
		t.Fatalf("defaults %v", defaults)
	}
	var got tracker.IssueTemplate
	e.must(200, e.do("PATCH", itPath+"/"+tm.ID.String(), e.chen, map[string]any{"isDefault": true, "priority": nil, "labelIds": nil, "title": "T2"})).json(t, &got)
	if !got.IsDefault || got.Priority != nil || len(got.LabelIDs) != 0 || got.Title != "T2" || got.Estimate == nil {
		t.Fatalf("patched %+v", got)
	}
	if e.itGet(e.chen, d2.ID).IsDefault {
		t.Fatal("the old default stayed")
	}
	expectCode(t, e.do("PATCH", itPath+"/"+org.ID.String(), e.chen, map[string]any{"isDefault": true}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", itPath+"/"+org.ID.String(), e.chen, map[string]any{"name": "bug"}), 409, "conflict")
	expectCode(t, e.do("PATCH", itPath+"/"+org.ID.String(), e.chen, map[string]any{"name": nil}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", itPath+"/not-a-uuid", e.chen, map[string]any{"name": "x"}), 404, "not_found")

	// Events: ids only, never the name or text.
	if n := e.eventCount("issue_template.created"); n < 5 {
		t.Fatalf("created events %d", n)
	}
	if n := e.eventCount("issue_template.updated"); n != 1 {
		t.Fatalf("updated events %d", n)
	}
	for _, p := range e.payloads("issue_template.%") {
		if strings.Contains(p, "Bug") || strings.Contains(p, "Steps") || strings.Contains(p, "title") || strings.Contains(p, "name") {
			t.Fatalf("event payload holds text: %s", p)
		}
	}
	// Delete: the label row goes, the label stays; a repeat is 404.
	e.must(204, e.do("DELETE", itPath+"/"+tm.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", itPath+"/"+tm.ID.String(), e.chen, nil), 404, "not_found")
	if n := e.countRows(`SELECT count(*) FROM issue_template_labels WHERE template_id = $1::uuid`, tm.ID.String()); n != 0 {
		t.Fatalf("%d label rows left", n)
	}
	if n := e.eventCount("issue_template.deleted"); n != 1 {
		t.Fatalf("deleted events %d", n)
	}
	if _, ok := e.labelList(e.chen, "")["tpl-bug"]; !ok {
		t.Fatal("the label went with the template")
	}
}

func (e *env) itGet(token string, id uuid.UUID) tracker.IssueTemplate {
	e.t.Helper()
	var t tracker.IssueTemplate
	e.must(200, e.do("GET", itPath+"/"+id.String(), token, nil)).json(e.t, &t)
	return t
}

func (e *env) payloads(typeLike string) []string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT payload::text FROM events WHERE type LIKE $1`, typeLike)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func TestIssueTemplates_CreateIssueFromTemplate(t *testing.T) {
	e := newEnv(t)
	bug := e.itLabel("tpl-bug", "")
	other := e.itLabel("tpl-other", "")
	var states page[tracker.WorkflowState]
	e.must(200, e.do("GET", O+"/teams/ORB/states", e.chen, nil)).json(t, &states)
	var started tracker.WorkflowState
	for _, s := range states.Items {
		if s.Type == "started" {
			started = s
		}
	}
	var proj tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Tpl project"})).json(t, &proj)
	pat := e.newHuman("pat", "pat@example.com", "member")
	tm := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Bug", "title": "ignored", "description": "Steps:", "priority": 2,
		"estimate": 5, "assigneeId": pat.ID, "projectId": proj.ID, "stateId": started.ID, "labelIds": []string{bug}})

	// Every default applies; the title is the caller's.
	is := e.createIssue(e.claude, map[string]any{"title": "Crash", "templateId": tm.ID})
	if is.Title != "Crash" || is.Description != "Steps:" || is.Priority != 2 || is.Estimate == nil || *is.Estimate != 5 ||
		is.Assignee == nil || is.Assignee.Username != "pat" || is.ProjectID == nil || *is.ProjectID != proj.ID ||
		is.State.ID != started.ID || len(is.Labels) != 1 || is.Labels[0].Name != "tpl-bug" {
		t.Fatalf("from template %+v", is)
	}
	// Explicit fields win (priority 0 and a set of labels included).
	is = e.createIssue(e.chen, map[string]any{"title": "Mine", "templateId": tm.ID, "description": "own", "priority": 0, "estimate": 1,
		"assignee": "chen", "labels": []string{other}})
	if is.Description != "own" || is.Priority != 0 || *is.Estimate != 1 || is.Assignee.Username != "chen" ||
		len(is.Labels) != 1 || is.Labels[0].Name != "tpl-other" || is.State.ID != started.ID {
		t.Fatalf("explicit %+v", is)
	}
	if is = e.createIssue(e.chen, map[string]any{"title": "No template"}); is.Description != "" || is.Priority != 0 {
		t.Fatalf("plain %+v", is)
	}
	// A default that no longer fits is dropped: an archived label, a removed state.
	testExec(t, e, `UPDATE labels SET archived_at = now() WHERE id = $1::uuid`, bug)
	if is = e.createIssue(e.chen, map[string]any{"title": "Late", "templateId": tm.ID}); len(is.Labels) != 0 {
		t.Fatalf("archived label applied: %+v", is.Labels)
	}
	// An org template applies to any team and holds no state.
	chore := e.itCreate(e.chen, map[string]any{"name": "Chore", "description": "chore", "priority": 4})
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "TWO", "name": "Two"}))
	if is = e.createIssue(e.chen, map[string]any{"team": "TWO", "title": "t", "templateId": chore.ID}); is.Description != "chore" || is.Priority != 4 {
		t.Fatalf("org template on TWO %+v", is)
	}
	// A template of another team, an unknown id: 400.
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "TWO", "title": "t", "templateId": tm.ID}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "ORB", "title": "t", "templateId": uuid.NewString()}), 400, "validation_failed")
	// Deleting a state clears that default (a state no issue uses).
	var dup tracker.WorkflowState
	for _, s := range states.Items {
		if s.Name == "Duplicate" {
			dup = s
		}
	}
	withState := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Dup", "stateId": dup.ID})
	testExec(t, e, `DELETE FROM workflow_states WHERE id = $1::uuid`, dup.ID.String())
	if got := e.itGet(e.chen, withState.ID); got.StateID != nil {
		t.Fatalf("state default stayed: %+v", got)
	}
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "THR", "name": "Three"}))
	three := e.itCreate(e.chen, map[string]any{"team": "THR", "name": "Three only"})
	e.must(204, e.do("DELETE", O+"/teams/THR", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM issue_templates WHERE id = $1::uuid`, three.ID.String()); n != 0 {
		t.Fatalf("team delete left %d templates", n)
	}
}

func testExec(t *testing.T, e *env, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

func TestIssueTemplates_CapPerScope(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 50; i++ {
		e.itCreate(e.chen, map[string]any{"name": fmt.Sprintf("t%d", i)})
	}
	expectCode(t, e.do("POST", itPath, e.chen, map[string]any{"name": "one more"}), 400, "validation_failed")
	e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "other scope"})
	e.must(204, e.do("DELETE", itPath+"/"+e.itList(e.chen, "")[0].ID.String(), e.chen, nil))
	e.itCreate(e.chen, map[string]any{"name": "fits again"})
}

func TestIssueTemplates_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	both, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme/issue-templates"
	var at tracker.IssueTemplate
	e.must(201, e.do("POST", A, both, map[string]any{"name": "Acme tpl", "description": "acme secret"})).json(t, &at)
	acmeLabel := e.mkLabelIn(both, "acme", "acme-label")
	mine := e.itCreate(e.chen, map[string]any{"name": "Mine"})

	// A path to another org's template is 404 in both directions.
	expectCode(t, e.do("GET", itPath+"/"+at.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", itPath+"/"+at.ID.String(), e.chen, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", itPath+"/"+at.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("GET", A+"/"+mine.ID.String(), both, nil), 404, "not_found")
	for _, x := range e.itList(e.chen, "") {
		if x.ID == at.ID {
			t.Fatal("the list holds another org's template")
		}
	}
	// A body reference to another org's row is 400.
	expectCode(t, e.do("POST", itPath, e.chen, map[string]any{"name": "x", "labelIds": []string{acmeLabel}}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", itPath+"/"+mine.ID.String(), e.chen, map[string]any{"labelIds": []string{acmeLabel}}), 400, "validation_failed")
	expectCode(t, e.do("POST", itPath, e.chen, map[string]any{"team": "ACM", "name": "x"}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "ORB", "title": "t", "templateId": at.ID}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM issues WHERE title = 't'`); n != 0 {
		t.Fatalf("%d issues made", n)
	}
	if got := e.do("GET", A+"/"+at.ID.String(), both, nil); got.status != http.StatusOK {
		t.Fatalf("acme template: %d", got.status)
	}
}

func (e *env) mkLabelIn(token, org, name string) string {
	e.t.Helper()
	var l tracker.Label
	e.must(201, e.do("POST", "/api/v1/orgs/"+org+"/labels", token, map[string]any{"name": name})).json(e.t, &l)
	return l.ID.String()
}

func TestIssueTemplates_StaleRefsDoNotBlockEdits(t *testing.T) {
	e := newEnv(t)
	lab := e.itLabel("old-label", "")
	live := e.itLabel("live-label", "")
	pat := e.newHuman("pat", "pat@example.com", "member")
	tm := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Stale", "labelIds": []string{lab, live}, "assigneeId": pat.ID})
	testExec(t, e, `UPDATE labels SET archived_at = now() WHERE id = $1::uuid`, lab)
	testExec(t, e, `UPDATE users SET deactivated_at = now() WHERE id = $1`, pat.ID)
	// The name changes although a stored label and the assignee are stale; a full body is fine too.
	var got tracker.IssueTemplate
	e.must(200, e.do("PATCH", itPath+"/"+tm.ID.String(), e.chen, map[string]any{"name": "Renamed"})).json(t, &got)
	if got.Name != "Renamed" || len(got.LabelIDs) != 2 {
		t.Fatalf("renamed %+v", got)
	}
	e.must(200, e.do("PATCH", itPath+"/"+tm.ID.String(), e.chen, map[string]any{"name": "Renamed again", "labelIds": []string{lab, live}, "assigneeId": pat.ID}))
	// A NEW archived label is refused; removing the stale one works, so does clearing the assignee.
	other := e.itLabel("other-old", "")
	testExec(t, e, `UPDATE labels SET archived_at = now() WHERE id = $1::uuid`, other)
	expectCode(t, e.do("PATCH", itPath+"/"+tm.ID.String(), e.chen, map[string]any{"labelIds": []string{lab, live, other}}), 400, "validation_failed")
	e.must(200, e.do("PATCH", itPath+"/"+tm.ID.String(), e.chen, map[string]any{"labelIds": []string{live}, "assigneeId": nil})).json(t, &got)
	if len(got.LabelIDs) != 1 || got.AssigneeID != nil {
		t.Fatalf("cleaned %+v", got)
	}
	// At create, a deactivated assignee is dropped, not an error.
	tm2 := e.itCreate(e.chen, map[string]any{"name": "Gone assignee", "assigneeId": e.user("chen").ID})
	testExec(t, e, `UPDATE users SET deactivated_at = now() WHERE username = 'chen'`)
	is := e.createIssue(e.claude, map[string]any{"title": "x", "templateId": tm2.ID})
	if is.Assignee != nil {
		t.Fatalf("deactivated assignee applied: %+v", is.Assignee)
	}
}

func TestIssueTemplates_HiddenProjectIsDropped(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	var proj tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Secret plan", "teams": []string{"HID"}})).json(t, &proj)
	tm := e.itCreate(e.chen, map[string]any{"name": "With project", "projectId": proj.ID})
	orb, err := e.q.GetTeamByKeySystem(context.Background(), dbq.GetTeamByKeySystemParams{OrgID: e.orgID, Key: "ORB"})
	if err != nil {
		t.Fatal(err)
	}
	rid := testdb.AddMember(t, e.pool, e.orgID, "rita", "member")
	testdb.MakeRestricted(t, e.pool, e.orgID, rid, orb.ID)
	rita, _ := e.newToken(rid, tokenOpts{})
	// The admin sees the project; the restricted member reads null, in the list and by id.
	if got := e.itGet(e.chen, tm.ID); got.ProjectID == nil {
		t.Fatal("the admin lost the project")
	}
	if got := e.itGet(rita, tm.ID); got.ProjectID != nil {
		t.Fatalf("hidden project id exposed: %v", got.ProjectID)
	}
	for _, x := range e.itList(rita, "") {
		if x.ProjectID != nil {
			t.Fatalf("list exposes %v", x.ProjectID)
		}
	}
	// At create the default project is dropped silently.
	is := e.createIssue(rita, map[string]any{"title": "x", "templateId": tm.ID})
	if is.ProjectID != nil {
		t.Fatalf("hidden project applied: %v", is.ProjectID)
	}
}

func TestIssueTemplates_ConcurrentDefaultSwitch(t *testing.T) {
	e := newEnv(t)
	a := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "A", "isDefault": true})
	b := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "B"})
	for round := 0; round < 6; round++ {
		var wg sync.WaitGroup
		codes := make([]int, 4)
		ids := []uuid.UUID{a.ID, b.ID, a.ID, b.ID}
		for i := range ids {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				if i >= 2 && round%2 == 0 { // a rename racing a default switch
					codes[i] = e.doNoFatal("PATCH", itPath+"/"+ids[i].String(), e.chen, map[string]any{"name": fmt.Sprintf("n%d-%d", round, i)}).status
					return
				}
				codes[i] = e.doNoFatal("PATCH", itPath+"/"+ids[i].String(), e.chen, map[string]any{"isDefault": true}).status
			}(i)
		}
		wg.Wait()
		for _, c := range codes {
			if c != 200 {
				t.Fatalf("round %d: statuses %v", round, codes)
			}
		}
		if n := e.countRows(`SELECT count(*) FROM issue_templates WHERE team_id IS NOT NULL AND is_default`); n != 1 {
			t.Fatalf("round %d: %d defaults", round, n)
		}
	}
}

// LAUN-360 (decisions-T112-sub-issue-templates.md): sub-issue templates.
func TestIssueTemplates_SubIssueTemplates(t *testing.T) {
	e := newEnv(t)
	design := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Design", "title": "Design it", "priority": 2})
	build := e.itCreate(e.chen, map[string]any{"name": "Build", "title": "Build it", "description": "org sub"})
	notitle := e.itCreate(e.chen, map[string]any{"name": "No title"})
	parent := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Feature", "subTemplateIds": []string{build.ID.String(), design.ID.String(), build.ID.String()}})
	if len(parent.SubTemplateIDs) != 2 || parent.SubTemplateIDs[0] != build.ID || parent.SubTemplateIDs[1] != design.ID {
		t.Fatalf("subs (ordered, deduped) %+v", parent.SubTemplateIDs)
	}
	if got := e.itGet(e.chen, design.ID); got.SubTemplateIDs == nil || len(got.SubTemplateIDs) != 0 {
		t.Fatalf("no subs must be an empty list: %+v", got.SubTemplateIDs)
	}
	// Rules: a title, one level, own scope, a known template, at most 10.
	for name, body := range map[string]map[string]any{
		"no title":    {"name": "p1", "subTemplateIds": []string{notitle.ID.String()}},
		"unknown":     {"name": "p2", "subTemplateIds": []string{uuid.NewString()}},
		"nested":      {"name": "p3", "subTemplateIds": []string{parent.ID.String()}},
		"org to team": {"name": "p4", "subTemplateIds": []string{design.ID.String()}},
		"too many":    {"name": "p5", "subTemplateIds": manyIDs(11)},
	} {
		if r := e.do("POST", itPath, e.chen, body); r.status != 400 {
			t.Errorf("%s: status %d, want 400: %s", name, r.status, r.body)
		}
	}
	expectCode(t, e.do("PATCH", itPath+"/"+parent.ID.String(), e.chen, map[string]any{"subTemplateIds": []string{parent.ID.String()}}), 400, "validation_failed")
	// A sub cannot list subs; a template with subs cannot be a sub.
	expectCode(t, e.do("PATCH", itPath+"/"+build.ID.String(), e.chen, map[string]any{"subTemplateIds": []string{notitle.ID.String()}}), 400, "validation_failed")
	other := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Other", "title": "other"})
	expectCode(t, e.do("PATCH", itPath+"/"+other.ID.String(), e.chen, map[string]any{"subTemplateIds": []string{parent.ID.String()}}), 400, "validation_failed")
	// Agents with no admin scope cannot write.
	expectCode(t, e.do("PATCH", itPath+"/"+parent.ID.String(), e.claude, map[string]any{"subTemplateIds": []string{}}), 403, "insufficient_scope")

	// Create with subIssueTemplateId: the issue, then one sub-issue per template, in order, each templated.
	is := e.createIssue(e.chen, map[string]any{"title": "Feature X", "subIssueTemplateId": parent.ID})
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid`, is.ID.String()); n != 2 {
		t.Fatalf("%d sub-issues, want 2", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid AND title = 'Design it' AND priority = 2`, is.ID.String()); n != 1 {
		t.Fatalf("design sub-issue missing or not templated")
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid AND title = 'Build it' AND description = 'org sub'`, is.ID.String()); n != 1 {
		t.Fatalf("build sub-issue missing or not templated")
	}
	// Without it, nothing: templateId alone never makes sub-issues. A sub-issue gets no sub-issues.
	is = e.createIssue(e.chen, map[string]any{"title": "Plain", "templateId": parent.ID})
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid`, is.ID.String()); n != 0 {
		t.Fatalf("%d sub-issues without subIssueTemplateId", n)
	}
	// A bad id is 400 and nothing is made.
	before := e.countRows(`SELECT count(*) FROM issues`)
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "ORB", "title": "t", "subIssueTemplateId": uuid.NewString()}), 400, "validation_failed")
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "TWO", "name": "Two"}))
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "TWO", "title": "t", "subIssueTemplateId": parent.ID}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM issues`); n != before {
		t.Fatalf("issues made by a refused create: %d", n-before)
	}
	// Deleting a sub template drops its link; the parent stays. PATCH null clears.
	e.must(204, e.do("DELETE", itPath+"/"+design.ID.String(), e.chen, nil))
	if got := e.itGet(e.chen, parent.ID); len(got.SubTemplateIDs) != 1 || got.SubTemplateIDs[0] != build.ID {
		t.Fatalf("after delete %+v", got.SubTemplateIDs)
	}
	var got tracker.IssueTemplate
	e.must(200, e.do("PATCH", itPath+"/"+parent.ID.String(), e.chen, map[string]any{"subTemplateIds": nil})).json(t, &got)
	if len(got.SubTemplateIDs) != 0 {
		t.Fatalf("null did not clear: %+v", got.SubTemplateIDs)
	}
}

func manyIDs(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = uuid.NewString()
	}
	return out
}

func TestIssueTemplates_SubIssueTemplatesCrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	both, _ := e.newToken(chen.ID, tokenOpts{})
	var at tracker.IssueTemplate
	e.must(201, e.do("POST", "/api/v1/orgs/acme/issue-templates", both, map[string]any{"name": "Acme sub", "title": "acme"})).json(t, &at)
	expectCode(t, e.do("POST", itPath, e.chen, map[string]any{"name": "x", "subTemplateIds": []string{at.ID.String()}}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "ORB", "title": "t", "subIssueTemplateId": at.ID}), 400, "validation_failed")
}

// LAUN-360 review round: refusals, replay, restricted callers and a partial failure.
func (e *env) subTemplatePair() (parent, a, b tracker.IssueTemplate) {
	e.t.Helper()
	a = e.itCreate(e.chen, map[string]any{"name": "Sub A", "title": "Sub A"})
	b = e.itCreate(e.chen, map[string]any{"name": "Sub B", "title": "Sub B"})
	parent = e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Parent", "subTemplateIds": []string{a.ID.String(), b.ID.String()}})
	return
}

func TestIssueTemplates_SubIssuesRefuseParent(t *testing.T) {
	e := newEnv(t)
	parent, _, _ := e.subTemplatePair()
	top := e.createIssue(e.chen, map[string]any{"title": "top"})
	before := e.countRows(`SELECT count(*) FROM issues`)
	expectCode(t, e.do("POST", O+"/issues", e.chen, map[string]any{"team": "ORB", "title": "t", "parent": top.Identifier, "subIssueTemplateId": parent.ID}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM issues`); n != before {
		t.Fatalf("refused create made %d issues", n-before)
	}
}

func TestIssueTemplates_SubIssuesIdempotencyReplay(t *testing.T) {
	e := newEnv(t)
	parent, _, _ := e.subTemplatePair()
	body := map[string]any{"team": "ORB", "title": "once", "subIssueTemplateId": parent.ID}
	r1 := e.must(201, e.do("POST", O+"/issues", e.chen, body, "Idempotency-Key", "sub-1"))
	r2 := e.must(201, e.do("POST", O+"/issues", e.chen, body, "Idempotency-Key", "sub-1"))
	if r2.header.Get("Idempotent-Replayed") != "true" || string(r1.body) != string(r2.body) {
		t.Fatalf("not a replay:\n%s\n%s", r1.body, r2.body)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id IS NOT NULL`); n != 2 {
		t.Fatalf("%d sub-issues after a replay, want 2", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE title = 'once'`); n != 1 {
		t.Fatalf("%d parents after a replay", n)
	}
}

func TestIssueTemplates_SubIssuesPartialFailure(t *testing.T) {
	e := newEnv(t)
	boom := e.itCreate(e.chen, map[string]any{"name": "Boom", "title": "Boom"})
	fine := e.itCreate(e.chen, map[string]any{"name": "Fine", "title": "Fine"})
	parent := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Parent", "subTemplateIds": []string{boom.ID.String(), fine.ID.String()}})
	testExec(t, e, `CREATE FUNCTION tpl_boom() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		IF NEW.title = 'Boom' THEN RAISE EXCEPTION 'boom'; END IF; RETURN NEW; END $$`)
	testExec(t, e, `CREATE TRIGGER tpl_boom BEFORE INSERT ON issues FOR EACH ROW EXECUTE FUNCTION tpl_boom()`)
	is := e.createIssue(e.chen, map[string]any{"title": "Parent issue", "subIssueTemplateId": parent.ID})
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid`, is.ID.String()); n != 1 {
		t.Fatalf("%d sub-issues, want 1 (the failing one skipped)", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid AND title = 'Fine'`, is.ID.String()); n != 1 {
		t.Fatal("the good sub-issue is missing")
	}
}

func TestIssueTemplates_SubIssuesRestrictedMember(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	a := e.itCreate(e.chen, map[string]any{"name": "Sub A", "title": "Sub A"})
	parent := e.itCreate(e.chen, map[string]any{"team": "ORB", "name": "Parent", "subTemplateIds": []string{a.ID.String()}})
	// A hidden team's template as the sub-issue template is the 400 of a made-up id.
	before := e.countRows(`SELECT count(*) FROM issues`)
	for _, id := range []string{f.hidden["template"], uuid.NewString()} {
		r := e.do("POST", f.orgPath("/issues"), f.restricted, map[string]any{"team": "ORB", "title": "t", "subIssueTemplateId": id})
		if r.status != 400 || r.errCode(t) != "validation_failed" || strings.Contains(string(r.body), f.hidden["template"]) {
			t.Fatalf("hidden/unknown sub template: %d %s", r.status, r.body)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM issues`); n != before {
		t.Fatalf("refused creates made %d issues", n-before)
	}
	// A visible template with subs works for the restricted member.
	var is tracker.Issue
	e.must(201, e.do("POST", f.orgPath("/issues"), f.restricted, map[string]any{"team": "ORB", "title": "mine", "subIssueTemplateId": parent.ID})).json(t, &is)
	if n := e.countRows(`SELECT count(*) FROM issues WHERE parent_id = $1::uuid`, is.ID.String()); n != 1 {
		t.Fatalf("%d sub-issues, want 1", n)
	}
}
