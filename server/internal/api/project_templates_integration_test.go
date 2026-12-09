package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-278 (docs/internal/decisions-T98-project-templates.md): project templates.

func (e *env) mkProjectTemplate(token string, body map[string]any) tracker.ProjectTemplate {
	e.t.Helper()
	var tp tracker.ProjectTemplate
	e.must(http.StatusCreated, e.do("POST", O+"/project-templates", token, body)).json(e.t, &tp)
	return tp
}

func ptClock() time.Time { return time.Date(2026, 11, 20, 23, 30, 0, 0, time.UTC) }

// fullTemplate is a template with every kind of content, in ORB.
func fullTemplate(e *env, name string) map[string]any {
	orb := e.teamID("ORB")
	label := e.mkProjectLabel(e.chen, map[string]any{"name": "L-" + name})
	return map[string]any{
		"name": name, "description": "d", "content": "c", "emoji": "🚀",
		"leadId": e.user("chen").ID, "startOffsetDays": 1, "targetOffsetDays": 30,
		"teamIds": []uuid.UUID{orb}, "labelIds": []uuid.UUID{label.ID},
		"milestones": []map[string]any{
			{"name": "Alpha", "description": "", "targetOffsetDays": 10},
			{"name": "Beta", "description": "b"},
		},
		"issues": []map[string]any{
			{"teamId": orb, "title": "Design", "description": "do it", "priority": 2, "estimate": 3, "milestoneIndex": 0, "dueOffsetDays": 5,
				"assigneeId": e.user("chen").ID,
				"subIssues":  []map[string]any{{"teamId": orb, "title": "Sketch", "description": ""}}},
			{"teamId": orb, "title": "Build", "description": "", "milestoneIndex": 1},
		},
	}
}

func TestProjectTemplates_CRUD(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	body := fullTemplate(e, "Launch")
	tp := e.mkProjectTemplate(e.chen, body)
	if tp.Name != "Launch" || len(tp.Milestones) != 2 || len(tp.Issues) != 2 || len(tp.Issues[0].SubIssues) != 1 ||
		tp.Issues[0].MilestoneIndex == nil || *tp.Issues[0].MilestoneIndex != 0 || tp.Issues[1].MilestoneIndex == nil || *tp.Issues[1].MilestoneIndex != 1 ||
		tp.TeamID != nil || len(tp.TeamIDs) != 1 || tp.Emoji == nil || *tp.Emoji != "🚀" {
		t.Fatalf("created %+v", tp)
	}
	// A team template: the scope team joins the teams on its own.
	team := e.mkProjectTemplate(e.chen, map[string]any{"team": "ORB", "name": "Team one"})
	if team.TeamID == nil || len(team.TeamIDs) != 1 || team.TeamIDs[0] != *team.TeamID {
		t.Fatalf("team template %+v", team)
	}
	// Names are unique per scope, ignoring case; the same name may exist in two scopes.
	expectCode(t, e.do("POST", O+"/project-templates", e.chen, map[string]any{"name": "LAUNCH"}), 409, "conflict")
	e.mkProjectTemplate(e.chen, map[string]any{"name": "Team one"})
	// Scope: a write-scope agent reads but cannot write.
	var l struct {
		Items []tracker.ProjectTemplate `json:"items"`
	}
	e.must(200, e.do("GET", O+"/project-templates", e.claude, nil)).json(t, &l)
	if len(l.Items) != 3 || l.Items[0].TeamID != nil || l.Items[2].TeamID == nil {
		t.Fatalf("list %+v", l.Items)
	}
	p := O + "/project-templates/" + tp.ID.String()
	expectCode(t, e.do("POST", O+"/project-templates", e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", p, e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", p, e.claude, nil), 403, "insufficient_scope")
	e.must(200, e.do("GET", p, e.claude, nil))
	// ?team= : the org templates plus that team's; an unknown team is 404.
	e.must(200, e.do("GET", O+"/project-templates?team=ORB", e.chen, nil)).json(t, &l)
	if len(l.Items) != 3 {
		t.Fatalf("?team=ORB %d", len(l.Items))
	}
	expectCode(t, e.do("GET", O+"/project-templates?team=ZZZ", e.chen, nil), 404, "not_found")

	// Validation.
	bad := []map[string]any{
		{"name": " "},
		{"name": strings.Repeat("x", 101)},
		{"name": "v", "startOffsetDays": -1},
		{"name": "v", "startOffsetDays": 5, "targetOffsetDays": 2},
		{"name": "v", "emoji": "not an emoji"},
		{"name": "v", "statusId": uuid.NewString()},
		{"name": "v", "leadId": uuid.NewString()},
		{"name": "v", "labelIds": []string{uuid.NewString()}},
		{"name": "v", "teamIds": []string{uuid.NewString()}},
		{"name": "v", "issues": []map[string]any{{"teamId": uuid.NewString(), "title": "x", "description": ""}}},
		{"name": "v", "teamIds": []uuid.UUID{e.teamID("ORB")}, "issues": []map[string]any{{"teamId": e.teamID("ORB"), "title": " ", "description": ""}}},
		{"name": "v", "teamIds": []uuid.UUID{e.teamID("ORB")}, "issues": []map[string]any{{"teamId": e.teamID("ORB"), "title": "x", "description": "", "milestoneIndex": 0}}},
		{"name": "v", "teamIds": []uuid.UUID{e.teamID("ORB")}, "issues": []map[string]any{{"teamId": e.teamID("ORB"), "title": "x", "description": "", "stateId": uuid.NewString()}}},
		{"name": "v", "teamIds": []uuid.UUID{e.teamID("ORB")}, "issues": []map[string]any{{"teamId": e.teamID("ORB"), "title": "x", "description": "", "priority": 9}}},
	}
	for i, b := range bad {
		if r := e.do("POST", O+"/project-templates", e.chen, b); r.status != 400 {
			t.Fatalf("bad %d: status %d %s", i, r.status, r.body)
		}
	}
	// Caps.
	many := make([]map[string]any, 21)
	for i := range many {
		many[i] = map[string]any{"name": fmt.Sprintf("m%d", i), "description": ""}
	}
	expectCode(t, e.do("POST", O+"/project-templates", e.chen, map[string]any{"name": "cap", "milestones": many}), 400, "validation_failed")

	// Update: a field changes, the rest stays; sets replace whole.
	var up tracker.ProjectTemplate
	e.must(200, e.do("PATCH", p, e.chen, map[string]any{"name": "Launch v2", "emoji": nil, "targetOffsetDays": nil})).json(t, &up)
	if up.Name != "Launch v2" || up.Emoji != nil || up.TargetOffsetDays != nil || len(up.Issues) != 2 || len(up.Milestones) != 2 || up.StartOffsetDays == nil {
		t.Fatalf("updated %+v", up)
	}
	// Milestones alone would orphan the issues' milestone names: refused.
	expectCode(t, e.do("PATCH", p, e.chen, map[string]any{"milestones": []any{}}), 400, "validation_failed")
	e.must(200, e.do("PATCH", p, e.chen, map[string]any{"milestones": []any{}, "issues": []any{}})).json(t, &up)
	if len(up.Milestones) != 0 || len(up.Issues) != 0 {
		t.Fatalf("emptied %+v", up)
	}
	// A team that preset issues use cannot be dropped silently.
	e.must(200, e.do("PATCH", p, e.chen, map[string]any{"issues": body["issues"], "milestones": body["milestones"]}))
	expectCode(t, e.do("PATCH", p, e.chen, map[string]any{"teamIds": []uuid.UUID{}}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", p, e.chen, map[string]any{"name": nil}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", p, e.chen, map[string]any{"name": "Team one"}), 409, "conflict")

	// Events: created x3, updated, deleted; each is the last of its transaction and names ids only.
	if e.eventCount("project_template.created") != 3 {
		t.Fatalf("created events %d", e.eventCount("project_template.created"))
	}
	e.must(204, e.do("DELETE", p, e.chen, nil))
	expectCode(t, e.do("DELETE", p, e.chen, nil), 404, "not_found")
	if e.eventCount("project_template.deleted") != 1 || e.eventCount("project_template.updated") < 3 {
		t.Fatal("template events missing")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE seq > (SELECT max(seq) FROM events WHERE type = 'project_template.deleted')`); n != 0 {
		t.Fatal("project_template.deleted is not the last event")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'project_template.%' AND (payload::text ILIKE '%Launch%' OR payload::text ILIKE '%Team one%')`); n != 0 {
		t.Fatal("an event names a template")
	}
	// The children went with the template.
	if n := e.countRows(`SELECT count(*) FROM project_template_issues WHERE template_id = $1`, tp.ID); n != 0 {
		t.Fatalf("%d preset issues left", n)
	}
}

func TestProjectTemplates_CreateProject(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	tp := e.mkProjectTemplate(e.chen, fullTemplate(e, "Launch"))
	evBefore := e.countRows(`SELECT count(*) FROM events`)
	var pr tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Apollo", "templateId": tp.ID})).json(t, &pr)
	if pr.Name != "Apollo" || pr.Description != "d" || pr.Content != "c" || pr.Emoji == nil || *pr.Emoji != "🚀" ||
		pr.Lead == nil || pr.Lead.Username != "chen" || len(pr.Teams) != 1 || len(pr.Labels) != 1 ||
		pr.StartDate == nil || *pr.StartDate != "2026-11-21" || pr.TargetDate == nil || *pr.TargetDate != "2026-12-20" {
		t.Fatalf("project %+v", pr)
	}
	// Milestones, in order, with dates relative to the day of creation.
	var ms struct {
		Items []tracker.Milestone `json:"items"`
	}
	e.must(200, e.do("GET", O+"/milestones?project="+pr.ID.String(), e.chen, nil)).json(t, &ms)
	if len(ms.Items) != 2 {
		t.Fatalf("milestones %+v", ms.Items)
	}
	var alpha, beta *tracker.Milestone
	for i := range ms.Items {
		switch ms.Items[i].Name {
		case "Alpha":
			alpha = &ms.Items[i]
		case "Beta":
			beta = &ms.Items[i]
		}
	}
	if alpha == nil || beta == nil || alpha.TargetDate == nil || *alpha.TargetDate != "2026-11-30" || beta.TargetDate != nil {
		t.Fatalf("milestones %+v", ms.Items)
	}
	// Issues: one parent with a sub-issue, one more; numbers are in template order.
	var is struct {
		Items []tracker.Issue `json:"items"`
	}
	e.must(200, e.do("GET", O+"/issues?project="+pr.ID.String()+"&limit=50", e.chen, nil)).json(t, &is)
	if len(is.Items) != 3 {
		t.Fatalf("issues %d", len(is.Items))
	}
	by := map[string]tracker.Issue{}
	for _, i := range is.Items {
		by[i.Title] = i
	}
	design, sketch, build := by["Design"], by["Sketch"], by["Build"]
	if design.Number >= sketch.Number || sketch.Number >= build.Number {
		t.Fatalf("numbers %d %d %d", design.Number, sketch.Number, build.Number)
	}
	if design.Priority != 2 || design.Estimate == nil || *design.Estimate != 3 || design.Assignee == nil || design.Assignee.Username != "chen" ||
		design.DueDate == nil || *design.DueDate != "2026-11-25" {
		t.Fatalf("design %+v", design)
	}
	if sketch.Parent == nil || sketch.Parent.Identifier != design.Identifier {
		t.Fatalf("sketch %+v", sketch)
	}
	if design.MilestoneID == nil || *design.MilestoneID != alpha.ID || sketch.MilestoneID == nil || *sketch.MilestoneID != alpha.ID ||
		build.MilestoneID == nil || *build.MilestoneID != beta.ID {
		t.Fatalf("milestone links %+v %+v %+v", design.MilestoneID, sketch.MilestoneID, build.MilestoneID)
	}
	// Events: project, 2 milestones, 3 issues, in that order, after nothing else.
	rows, err := e.pool.Query(context.Background(), `SELECT type FROM events WHERE org_id = $1 ORDER BY seq OFFSET $2`, e.orgID, evBefore)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		got = append(got, s)
	}
	rows.Close()
	want := "project.created milestone.created milestone.created issue.created issue.created issue.created"
	if strings.Join(got, " ") != want {
		t.Fatalf("events %v, want %s", got, want)
	}
	// Each issue has its first state-change row (the activity).
	if n := e.countRows(`SELECT count(*) FROM issue_state_changes WHERE org_id = $1 AND issue_id IN (SELECT id FROM issues WHERE project_id = $2)`, e.orgID, pr.ID); n != 3 {
		t.Fatalf("state changes %d", n)
	}

	// An explicit field wins; both dates in the request drop the offsets; labelIds [] clears.
	var pr2 tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "B", "templateId": tp.ID, "description": "mine", "emoji": "🎯",
		"startDate": "2027-01-01", "labelIds": []string{}, "lead": "claude", "state": "started"})).json(t, &pr2)
	if pr2.Description != "mine" || *pr2.Emoji != "🎯" || *pr2.StartDate != "2027-01-01" || pr2.TargetDate != nil || len(pr2.Labels) != 0 ||
		pr2.Lead == nil || pr2.Lead.Username != "claude" || pr2.State != "started" || pr2.Content != "c" {
		t.Fatalf("override %+v", pr2)
	}

	// Idempotency: the same key makes one project.
	n0 := e.countRows(`SELECT count(*) FROM projects WHERE org_id = $1`, e.orgID)
	r1 := e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Idem", "templateId": tp.ID}, "Idempotency-Key", "pt-1"))
	r2 := e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Idem", "templateId": tp.ID}, "Idempotency-Key", "pt-1"))
	if string(r1.body) != string(r2.body) || e.countRows(`SELECT count(*) FROM projects WHERE org_id = $1`, e.orgID) != n0+1 {
		t.Fatal("the key did not replay")
	}

	// Unknown template: 400; the name is not taken from the template.
	expectCode(t, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "X", "templateId": uuid.NewString()}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/projects", e.chen, map[string]any{"templateId": tp.ID}), 400, "validation_failed")
	// The template change does not touch the project made before.
	e.must(204, e.do("DELETE", O+"/project-templates/"+tp.ID.String(), e.chen, nil))
	e.must(200, e.do("GET", O+"/projects/"+pr.ID.String(), e.chen, nil))
}

// Stale references are dropped at use: a deleted project label, a deactivated
// lead and assignee, an archived state.
func TestProjectTemplates_StaleReferencesAreDropped(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	orb := e.teamID("ORB")
	bob := e.newUser("bob")
	e.addMember(e.orgID, bob.ID, "member")
	var stateID uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM workflow_states WHERE org_id = $1 AND team_id = $2 AND type = 'started' LIMIT 1`, e.orgID, orb).Scan(&stateID); err != nil {
		t.Fatal(err)
	}
	pl := e.mkProjectLabel(e.chen, map[string]any{"name": "gone"})
	il := e.mkLabel(e.chen, map[string]any{"name": "stale-label"}).ID
	tp := e.mkProjectTemplate(e.chen, map[string]any{
		"name": "stale", "leadId": bob.ID, "labelIds": []uuid.UUID{pl.ID}, "teamIds": []uuid.UUID{orb},
		"issues": []map[string]any{{"teamId": orb, "title": "I", "description": "", "stateId": stateID, "assigneeId": bob.ID, "labelIds": []uuid.UUID{il}}},
	})
	// Write-time: an archived label and a deactivated member are accepted.
	testExec(t, e, `UPDATE workflow_states SET archived_at = now() WHERE id = $1`, stateID)
	testExec(t, e, `UPDATE labels SET archived_at = now() WHERE id = $1`, il)
	testExec(t, e, `UPDATE users SET deactivated_at = now() WHERE id = $1`, bob.ID)
	e.must(200, e.do("PATCH", O+"/project-templates/"+tp.ID.String(), e.chen, map[string]any{"name": "stale2"}))
	e.must(204, e.do("DELETE", O+"/project-labels/"+pl.ID.String(), e.chen, nil))
	var pr tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "S", "templateId": tp.ID})).json(t, &pr)
	if pr.Lead != nil || len(pr.Labels) != 0 {
		t.Fatalf("project %+v", pr)
	}
	var is struct {
		Items []tracker.Issue `json:"items"`
	}
	e.must(200, e.do("GET", O+"/issues?project="+pr.ID.String(), e.chen, nil)).json(t, &is)
	if len(is.Items) != 1 || is.Items[0].Assignee != nil || len(is.Items[0].Labels) != 0 || is.Items[0].State.ID == stateID {
		t.Fatalf("issue %+v", is.Items)
	}
	// A deleted status clears the template's status: the default applies.
	var st tracker.ProjectStatusRef
	e.must(201, e.do("POST", O+"/project-statuses", e.chen, map[string]any{"kind": "started", "name": "Doing", "color": "#112233"})).json(t, &st)
	tp2 := e.mkProjectTemplate(e.chen, map[string]any{"name": "withstatus", "statusId": st.ID})
	e.must(204, e.do("DELETE", O+"/project-statuses/"+st.ID.String(), e.chen, nil))
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "S2", "templateId": tp2.ID})).json(t, &pr)
	if pr.State != "planned" {
		t.Fatalf("state %s", pr.State)
	}
}

// One transaction: when a later preset issue cannot be made, nothing stays.
func TestProjectTemplates_CreateIsAtomic(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	var zzz tracker.Team
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "ZZZ", "name": "Z"})).json(t, &zzz)
	orb := e.teamID("ORB")
	tp := e.mkProjectTemplate(e.chen, map[string]any{
		"name": "atomic", "teamIds": []uuid.UUID{orb, zzz.ID},
		"milestones": []map[string]any{{"name": "M", "description": ""}},
		"issues": []map[string]any{
			{"teamId": orb, "title": "first", "description": "", "milestoneIndex": 0},
			{"teamId": zzz.ID, "title": "second", "description": ""},
		},
	})
	// The second team loses every state: its issue cannot be made.
	testExec(t, e, `UPDATE teams SET default_state_id = NULL WHERE id = $1`, zzz.ID)
	testExec(t, e, `DELETE FROM workflow_states WHERE team_id = $1`, zzz.ID)
	projects := e.countRows(`SELECT count(*) FROM projects WHERE org_id = $1`, e.orgID)
	issues := e.countRows(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID)
	ms := e.countRows(`SELECT count(*) FROM milestones WHERE org_id = $1`, e.orgID)
	evs := e.countRows(`SELECT count(*) FROM events WHERE org_id = $1`, e.orgID)
	number := e.countRows(`SELECT next_number FROM issue_counters WHERE team_id = $1`, orb)
	r := e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Doomed", "templateId": tp.ID})
	if r.status != 400 {
		t.Fatalf("status %d %s", r.status, r.body)
	}
	if e.countRows(`SELECT count(*) FROM projects WHERE org_id = $1`, e.orgID) != projects ||
		e.countRows(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID) != issues ||
		e.countRows(`SELECT count(*) FROM milestones WHERE org_id = $1`, e.orgID) != ms ||
		e.countRows(`SELECT count(*) FROM events WHERE org_id = $1`, e.orgID) != evs ||
		e.countRows(`SELECT next_number FROM issue_counters WHERE team_id = $1`, orb) != number {
		t.Fatal("a failed create left rows behind")
	}
}

// Two instantiations that touch two teams in opposite order, at once: the rank
// locks in team id order keep them from deadlocking.
func TestProjectTemplates_ConcurrentCreates(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	var zzz tracker.Team
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "ZZZ", "name": "Z"})).json(t, &zzz)
	orb := e.teamID("ORB")
	mk := func(name string, a, b uuid.UUID) tracker.ProjectTemplate {
		return e.mkProjectTemplate(e.chen, map[string]any{"name": name, "teamIds": []uuid.UUID{orb, zzz.ID},
			"issues": []map[string]any{{"teamId": a, "title": "a", "description": ""}, {"teamId": b, "title": "b", "description": ""}}})
	}
	t1, t2 := mk("fwd", orb, zzz.ID), mk("rev", zzz.ID, orb)
	var wg sync.WaitGroup
	fails := make(chan string, 16)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id := t1.ID
			if i%2 == 1 {
				id = t2.ID
			}
			r, err := e.request("POST", O+"/projects", e.chen, map[string]any{"name": fmt.Sprintf("P%d", i), "templateId": id})
			if err != nil || r.status != 201 {
				fails <- fmt.Sprintf("%d: %v %s", r.status, err, r.body)
			}
		}()
	}
	wg.Wait()
	close(fails)
	for f := range fails {
		t.Error(f)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE org_id = $1`, e.orgID); n != 16 {
		t.Fatalf("issues %d", n)
	}
}

func TestProjectTemplates_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme"
	var theirs tracker.ProjectTemplate
	var acmeTeam uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM teams WHERE org_id = $1`, acmeID).Scan(&acmeTeam); err != nil {
		t.Fatal(err)
	}
	e.must(201, e.do("POST", A+"/project-templates", tok, map[string]any{"name": "Theirs", "teamIds": []uuid.UUID{acmeTeam}})).json(t, &theirs)
	mine := e.mkProjectTemplate(tok, map[string]any{"name": "Mine"})
	// Another org's template in a path is 404 (read and write); in a body 400.
	p := O + "/project-templates/" + theirs.ID.String()
	expectCode(t, e.do("GET", p, tok, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", p, tok, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", p, tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", O+"/projects", tok, map[string]any{"name": "X", "templateId": theirs.ID}), 400, "validation_failed")
	// Another org's team, label, status, member and state in a template body are 400.
	other := e.mkProjectLabel(tok, map[string]any{"name": "o"})
	_ = other
	expectCode(t, e.do("POST", O+"/project-templates", tok, map[string]any{"name": "t", "teamIds": []uuid.UUID{acmeTeam}}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/project-templates/"+mine.ID.String(), tok, map[string]any{"teamIds": []uuid.UUID{acmeTeam}}), 400, "validation_failed")
	var acmeLabel tracker.ProjectLabel
	e.must(201, e.do("POST", A+"/project-labels", tok, map[string]any{"name": "AL"})).json(t, &acmeLabel)
	expectCode(t, e.do("POST", O+"/project-templates", tok, map[string]any{"name": "t", "labelIds": []uuid.UUID{acmeLabel.ID}}), 400, "validation_failed")
	var acmeStatus uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM project_statuses WHERE org_id = $1 LIMIT 1`, acmeID).Scan(&acmeStatus); err != nil {
		t.Fatal(err)
	}
	expectCode(t, e.do("POST", O+"/project-templates", tok, map[string]any{"name": "t", "statusId": acmeStatus}), 400, "validation_failed")
	var acmeState uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM workflow_states WHERE org_id = $1 LIMIT 1`, acmeID).Scan(&acmeState); err != nil {
		t.Fatal(err)
	}
	orb := e.teamID("ORB")
	expectCode(t, e.do("POST", O+"/project-templates", tok, map[string]any{"name": "t", "teamIds": []uuid.UUID{orb},
		"issues": []map[string]any{{"teamId": orb, "title": "x", "description": "", "stateId": acmeState}}}), 400, "validation_failed")
	// Lists never mix.
	var l struct {
		Items []tracker.ProjectTemplate `json:"items"`
	}
	e.must(200, e.do("GET", O+"/project-templates", tok, nil)).json(t, &l)
	if len(l.Items) != 1 || l.Items[0].ID != mine.ID {
		t.Fatalf("orbit templates %+v", l.Items)
	}
	if n := e.countRows(`SELECT count(*) FROM project_templates WHERE org_id = $1`, acmeID); n != 1 {
		t.Fatalf("acme templates %d", n)
	}
}

// A restricted member: a template with only visible teams is read and usable;
// a template that names a hidden team (alone or with a visible one) is neither
// listed nor readable, and cannot be used.
func TestProjectTemplates_TeamAccess(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var ok tracker.ProjectTemplate
	e.must(201, e.do("POST", f.orgPath("/project-templates"), e.chen, map[string]any{"team": "ORB", "name": "visible-ptemplate",
		"issues": []map[string]any{{"teamId": f.orbID, "title": "visible preset", "description": ""}}})).json(t, &ok)
	var l struct {
		Items []tracker.ProjectTemplate `json:"items"`
	}
	r := e.must(200, e.do("GET", f.orgPath("/project-templates"), f.restricted, nil))
	r.json(t, &l)
	if len(l.Items) != 1 || l.Items[0].ID != ok.ID {
		t.Fatalf("restricted list %s", r.body)
	}
	for _, mark := range []string{"secret-ptemplate", "mixed-ptemplate", f.hidden["ptemplate"], "HID"} {
		if strings.Contains(string(r.body), mark) {
			t.Fatalf("the list names %q", mark)
		}
	}
	e.must(200, e.do("GET", f.orgPath("/project-templates/"+ok.ID.String()), f.restricted, nil))
	// An admin and an all-access member see all four.
	e.must(200, e.do("GET", f.orgPath("/project-templates"), f.member, nil)).json(t, &l)
	if len(l.Items) != 3 {
		t.Fatalf("member list %d", len(l.Items))
	}
	// Writes are admin only.
	expectCode(t, e.do("POST", f.orgPath("/project-templates"), f.restricted, map[string]any{"name": "x"}), 403, "forbidden")
	expectCode(t, e.do("DELETE", f.orgPath("/project-templates/"+ok.ID.String()), f.restricted, nil), 403, "forbidden")
	// The restricted member creates from the visible template.
	var pr tracker.Project
	e.must(201, e.do("POST", f.orgPath("/projects"), f.restricted, map[string]any{"name": "From visible", "templateId": ok.ID})).json(t, &pr)
	if len(pr.Teams) != 1 || pr.Teams[0].Key != "ORB" {
		t.Fatalf("teams %+v", pr.Teams)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE project_id = $1`, pr.ID); n != 1 {
		t.Fatalf("issues %d", n)
	}
	// ... and a hidden template is the 400 of an unknown one.
	n0 := e.countRows(`SELECT count(*) FROM projects`)
	for _, id := range []string{f.hidden["ptemplate"]} {
		expectCode(t, e.do("POST", f.orgPath("/projects"), f.restricted, map[string]any{"name": "x", "templateId": id, "teams": []string{"ORB"}}), 400, "validation_failed")
	}
	if e.countRows(`SELECT count(*) FROM projects`) != n0 {
		t.Fatal("a refused create left a project")
	}
}

// A template at every cap is accepted, one past it is 400 (decisions-T98 #4).
func TestProjectTemplates_BoundaryCaps(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	orb := e.teamID("ORB")
	// 20 labels per preset issue; 21 is refused.
	lbls := make([]uuid.UUID, 21)
	for i := range lbls {
		lbls[i] = e.mkLabel(e.chen, map[string]any{"name": fmt.Sprintf("cap-%d", i)}).ID
	}
	mk := func(name string, ls []uuid.UUID) map[string]any {
		return map[string]any{"name": name, "teamIds": []uuid.UUID{orb},
			"issues": []map[string]any{{"teamId": orb, "title": "x", "description": "", "labelIds": ls}}}
	}
	e.mkProjectTemplate(e.chen, mk("labels 20", lbls[:20]))
	expectCode(t, e.do("POST", O+"/project-templates", e.chen, mk("labels 21", lbls)), 400, "validation_failed")
	// 100 issues, sub-issues included; 101 is refused.
	issues := func(n int) []map[string]any {
		out := []map[string]any{}
		for len(out) < n/2 {
			out = append(out, map[string]any{"teamId": orb, "title": fmt.Sprintf("p%d", len(out)), "description": "",
				"subIssues": []map[string]any{{"teamId": orb, "title": "s", "description": ""}}})
		}
		return out
	}
	e.mkProjectTemplate(e.chen, map[string]any{"name": "issues 100", "teamIds": []uuid.UUID{orb}, "issues": issues(100)})
	over := issues(100)
	over = append(over, map[string]any{"teamId": orb, "title": "one more", "description": ""})
	expectCode(t, e.do("POST", O+"/project-templates", e.chen, map[string]any{"name": "issues 101", "teamIds": []uuid.UUID{orb}, "issues": over}), 400, "validation_failed")
	// 50 templates per scope (three exist: labels 20, issues 100 and none else in the org scope).
	n := e.countRows(`SELECT count(*) FROM project_templates WHERE team_id IS NULL`)
	for i := int(n); i < 50; i++ {
		e.mkProjectTemplate(e.chen, map[string]any{"name": fmt.Sprintf("fill %d", i)})
	}
	expectCode(t, e.do("POST", O+"/project-templates", e.chen, map[string]any{"name": "fifty-one"}), 400, "validation_failed")
	// A second scope has its own count.
	e.mkProjectTemplate(e.chen, map[string]any{"team": "ORB", "name": "fifty-one"})
}

// A template at the cap (100 issues, 20 milestones) is made in one request.
// The time is logged (T98 #13a); the bound is generous so a loaded machine passes.
func TestProjectTemplates_CreateAtCap(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	orb := e.teamID("ORB")
	ms := make([]map[string]any, 20)
	for i := range ms {
		ms[i] = map[string]any{"name": fmt.Sprintf("M%d", i), "description": "", "targetOffsetDays": i}
	}
	issues := make([]map[string]any, 50)
	for i := range issues {
		issues[i] = map[string]any{"teamId": orb, "title": fmt.Sprintf("p%d", i), "description": "", "milestoneIndex": i % 20,
			"assigneeId": e.user("chen").ID, "priority": 2,
			"subIssues": []map[string]any{{"teamId": orb, "title": "s", "description": ""}}}
	}
	tp := e.mkProjectTemplate(e.chen, map[string]any{"name": "Big", "teamIds": []uuid.UUID{orb}, "milestones": ms, "issues": issues})
	start := time.Now()
	var pr tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Big one", "templateId": tp.ID})).json(t, &pr)
	d := time.Since(start)
	t.Logf("create at cap: %v", d)
	if n := e.countRows(`SELECT count(*) FROM issues WHERE project_id = $1`, pr.ID); n != 100 {
		t.Fatalf("issues %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM milestones WHERE project_id = $1`, pr.ID); n != 20 {
		t.Fatalf("milestones %d", n)
	}
	if d > 10*time.Second {
		t.Fatalf("create at cap took %v", d)
	}
}

// Free text: a NUL in any name, title or text is 400, never 500 (T98 L1).
func TestProjectTemplates_NulIsRefused(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	orb := e.teamID("ORB")
	base := func() map[string]any {
		return map[string]any{"name": "ok", "teamIds": []uuid.UUID{orb}}
	}
	cases := map[string]func(m map[string]any){
		"name":        func(m map[string]any) { m["name"] = "a\x00b" },
		"description": func(m map[string]any) { m["description"] = "a\x00b" },
		"content":     func(m map[string]any) { m["content"] = "a\x00b" },
		"milestone name": func(m map[string]any) {
			m["milestones"] = []map[string]any{{"name": "a\x00b", "description": ""}}
		},
		"milestone description": func(m map[string]any) {
			m["milestones"] = []map[string]any{{"name": "m", "description": "a\x00b"}}
		},
		"issue title": func(m map[string]any) {
			m["issues"] = []map[string]any{{"teamId": orb, "title": "a\x00b", "description": ""}}
		},
		"issue description": func(m map[string]any) {
			m["issues"] = []map[string]any{{"teamId": orb, "title": "t", "description": "a\x00b"}}
		},
		"sub-issue title": func(m map[string]any) {
			m["issues"] = []map[string]any{{"teamId": orb, "title": "t", "description": "",
				"subIssues": []map[string]any{{"teamId": orb, "title": "a\x00b", "description": ""}}}}
		},
		"sub-issue description": func(m map[string]any) {
			m["issues"] = []map[string]any{{"teamId": orb, "title": "t", "description": "",
				"subIssues": []map[string]any{{"teamId": orb, "title": "s", "description": "a\x00b"}}}}
		},
	}
	for name, mod := range cases {
		b := base()
		mod(b)
		if r := e.do("POST", O+"/project-templates", e.chen, b); r.status != 400 {
			t.Fatalf("%s: status %d %s", name, r.status, r.body)
		}
	}
	// The same on PATCH.
	tp := e.mkProjectTemplate(e.chen, map[string]any{"name": "p", "teamIds": []uuid.UUID{orb}})
	expectCode(t, e.do("PATCH", O+"/project-templates/"+tp.ID.String(), e.chen,
		map[string]any{"milestones": []map[string]any{{"name": "a\x00b", "description": ""}}}), 400, "validation_failed")
}

// A repeated Idempotency-Key on POST /projects with templateId replays the
// first answer: one project, one set of milestones and issues.
func TestProjectTemplates_IdempotentReplay(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	tp := e.mkProjectTemplate(e.chen, fullTemplate(e, "Launch"))
	body := map[string]any{"name": "Once", "templateId": tp.ID}
	r1 := e.must(201, e.do("POST", O+"/projects", e.chen, body, "Idempotency-Key", "pt-1"))
	r2 := e.must(201, e.do("POST", O+"/projects", e.chen, body, "Idempotency-Key", "pt-1"))
	if string(r1.body) != string(r2.body) {
		t.Fatalf("replay differs:\n%s\n%s", r1.body, r2.body)
	}
	if n := e.countRows(`SELECT count(*) FROM projects WHERE name = 'Once'`); n != 1 {
		t.Fatalf("projects %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE project_id IN (SELECT id FROM projects WHERE name = 'Once')`); n != 3 {
		t.Fatalf("issues %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM milestones WHERE project_id IN (SELECT id FROM projects WHERE name = 'Once')`); n != 2 {
		t.Fatalf("milestones %d", n)
	}
}

// A template the caller cannot see answers exactly as a made-up id does, on
// POST /projects (400), and on PATCH and DELETE (the admin scope check first).
func TestProjectTemplates_HiddenEqualsMadeUp(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hid := f.hidden["ptemplate"]
	made := uuid.NewString()
	a := e.do("POST", f.orgPath("/projects"), f.restricted, map[string]any{"name": "x", "templateId": hid, "teams": []string{"ORB"}})
	b := e.do("POST", f.orgPath("/projects"), f.restricted, map[string]any{"name": "x", "templateId": made, "teams": []string{"ORB"}})
	if a.status != 400 || a.status != b.status || string(a.body) != string(b.body) {
		t.Fatalf("hidden %d %s, made-up %d %s", a.status, a.body, b.status, b.body)
	}
	for _, m := range []string{"PATCH", "DELETE"} {
		var body any
		if m == "PATCH" {
			body = map[string]any{"name": "z"}
		}
		a := e.do(m, f.orgPath("/project-templates/"+hid), f.restricted, body)
		b := e.do(m, f.orgPath("/project-templates/"+made), f.restricted, body)
		if a.status != b.status || string(a.body) != string(b.body) {
			t.Fatalf("%s hidden %d %s, made-up %d %s", m, a.status, a.body, b.status, b.body)
		}
	}
}

// A create from a template waits for a writer that holds the template row, and
// then reads the template as that writer left it, whole (M1: the row is read
// FOR SHARE, a PATCH takes FOR UPDATE).
func TestProjectTemplates_CreateWaitsForWriter(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	tp := e.mkProjectTemplate(e.chen, fullTemplate(e, "Launch"))
	ctx := context.Background()
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck
	if _, err := tx.Exec(ctx, `SELECT 1 FROM project_templates WHERE id = $1 FOR UPDATE`, tp.ID); err != nil {
		t.Fatal(err)
	}
	// The writer clears the children, as a PATCH with empty sets does.
	for _, q := range []string{`DELETE FROM project_template_issues WHERE template_id = $1`, `DELETE FROM project_template_milestones WHERE template_id = $1`} {
		if _, err := tx.Exec(ctx, q, tp.ID); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan resp, 1)
	go func() {
		done <- e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Waits", "templateId": tp.ID})
	}()
	select {
	case r := <-done:
		t.Fatalf("the create did not wait for the writer: %d %s", r.status, r.body)
	case <-time.After(500 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	r := <-done
	if r.status != 201 {
		t.Fatalf("create: %d %s", r.status, r.body)
	}
	var pr tracker.Project
	r.json(t, &pr)
	if n := e.countRows(`SELECT count(*) FROM issues WHERE project_id = $1`, pr.ID); n != 0 {
		t.Fatalf("issues %d, want the writer's empty set", n)
	}
	if n := e.countRows(`SELECT count(*) FROM milestones WHERE project_id = $1`, pr.ID); n != 0 {
		t.Fatalf("milestones %d", n)
	}
}

// LAUN-380 (decisions-T142): save a project as a template over the API.
func TestProjectTemplates_SaveFromProject(t *testing.T) {
	e := newEnvWith(t, envOpts{now: ptClock})
	var pr tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Src", "description": "d", "teams": []string{"ORB"}, "startDate": "2026-11-01"})).json(t, &pr)
	p := O + "/projects/" + pr.ID.String() + "/save-as-template"
	// Admin scope only.
	expectCode(t, e.do("POST", p, e.claude, map[string]any{"name": "x"}), 403, "insufficient_scope")
	var tp tracker.ProjectTemplate
	e.must(201, e.do("POST", p, e.chen, map[string]any{"name": "Saved", "team": "ORB"})).json(t, &tp)
	if tp.Name != "Saved" || tp.Description != "d" || tp.TeamID == nil || len(tp.TeamIDs) != 1 {
		t.Fatalf("saved %+v", tp)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE org_id = $1 AND type = 'project_template.created'`, e.orgID); n != 1 {
		t.Fatalf("events %d", n)
	}
	expectCode(t, e.do("POST", p, e.chen, map[string]any{"name": "saved", "team": "ORB"}), 409, "conflict")
	expectCode(t, e.do("POST", p, e.chen, map[string]any{"name": " "}), 400, "validation_failed")
	// An unknown team in the body is 400, and nothing is made.
	expectCode(t, e.do("POST", p, e.chen, map[string]any{"name": "Other", "team": "ZZZ"}), 400, "validation_failed")
	// The same name in another scope is allowed; in the same team scope it is 409.
	e.must(201, e.do("POST", p, e.chen, map[string]any{"name": "Saved"}))
	expectCode(t, e.do("POST", p, e.chen, map[string]any{"name": "SAVED"}), 409, "conflict")
	expectCode(t, e.do("POST", O+"/projects/"+uuid.NewString()+"/save-as-template", e.chen, map[string]any{"name": "y"}), 404, "not_found")
}
