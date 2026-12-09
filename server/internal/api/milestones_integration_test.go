package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-279 (docs/internal/decisions-T66-milestones.md): milestone counts, the
// milestone issue filter, delete and convert.

func (e *env) mkMilestone(token string, project uuid.UUID, name string, extra map[string]any) tracker.Milestone {
	e.t.Helper()
	body := map[string]any{"projectId": project, "name": name}
	for k, v := range extra {
		body[k] = v
	}
	var m tracker.Milestone
	e.must(201, e.do("POST", O+"/milestones", token, body)).json(e.t, &m)
	return m
}

func TestMilestone_CountsFilterDelete(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Roadmap", "teams": []string{"ORB"}})
	m1 := e.mkMilestone(e.chen, p.ID, "Alpha", nil)
	m2 := e.mkMilestone(e.chen, p.ID, "Beta", nil)
	a := e.createIssue(e.chen, map[string]any{"title": "a", "projectId": p.ID, "milestoneId": m1.ID})
	b := e.createIssue(e.chen, map[string]any{"title": "b", "projectId": p.ID, "milestoneId": m1.ID})
	c := e.createIssue(e.chen, map[string]any{"title": "c", "projectId": p.ID, "milestoneId": m1.ID})
	e.createIssue(e.chen, map[string]any{"title": "d", "projectId": p.ID, "milestoneId": m2.ID})
	loose := e.createIssue(e.chen, map[string]any{"title": "loose", "projectId": p.ID})
	e.setState(a.Identifier, "Done")
	e.setState(b.Identifier, "Canceled")

	// Counts: done 1, canceled 1 (out of scope), total 3.
	var got tracker.Milestone
	e.must(200, e.do("GET", O+"/milestones/"+m1.ID.String(), e.chen, nil)).json(t, &got)
	if want := (tracker.IssueCounts{Total: 3, Scope: 2, Done: 1, Canceled: 1}); got.IssueCounts != want {
		t.Fatalf("counts %+v, want %+v", got.IssueCounts, want)
	}
	var list page[tracker.Milestone]
	e.must(200, e.do("GET", O+"/milestones?project="+p.ID.String(), e.chen, nil)).json(t, &list)
	for _, m := range list.Items {
		if m.ID == m2.ID && m.IssueCounts.Total != 1 {
			t.Fatalf("list counts of Beta: %+v", m.IssueCounts)
		}
	}

	// Filter: by id, by none, a bad value, an unknown id.
	ids := func(q string) []string {
		var l page[tracker.Issue]
		e.must(200, e.do("GET", O+"/issues?limit=200&"+q, e.chen, nil)).json(t, &l)
		return identifiers(l.Items)
	}
	if got := ids("milestone=" + m1.ID.String()); len(got) != 3 {
		t.Fatalf("milestone filter: %v", got)
	}
	if got := ids("project=" + p.ID.String() + "&milestone=none"); len(got) != 1 || got[0] != loose.Identifier {
		t.Fatalf("milestone=none: %v", got)
	}
	if got := ids("milestone=" + uuid.NewString()); len(got) != 0 {
		t.Fatalf("unknown milestone: %v", got)
	}
	expectCode(t, e.do("GET", O+"/issues?milestone=Alpha", e.chen, nil), 400, "validation_failed")

	// Delete: read scope refused; a write token may; a repeat is 404.
	readTok, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("DELETE", O+"/milestones/"+m1.ID.String(), readTok, nil), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", O+"/milestones/not-a-uuid", e.chen, nil), 404, "not_found")
	e.must(204, e.do("DELETE", O+"/milestones/"+m1.ID.String(), e.chen, nil))
	expectCode(t, e.do("GET", O+"/milestones/"+m1.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", O+"/milestones/"+m1.ID.String(), e.chen, nil), 404, "not_found")

	// The issues keep the project and lose the milestone; Beta is untouched.
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = ANY($1) AND project_id = $2 AND milestone_id IS NULL`,
		[]uuid.UUID{a.ID, b.ID, c.ID}, p.ID); n != 3 {
		t.Fatalf("issues not detached: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM milestones WHERE id = $1`, m2.ID); n != 1 {
		t.Fatal("another milestone changed")
	}
	// One event, ids and the name only, the last of the transaction.
	if e.eventCount("milestone.deleted") != 1 {
		t.Fatal("want one milestone.deleted")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'milestone.deleted' AND entity_id = $1
		AND (SELECT array_agg(k ORDER BY k) FROM jsonb_object_keys(payload) k) = ARRAY['id','name','projectId']`, m1.ID); n != 1 {
		t.Fatal("payload is not ids and the name")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE seq > (SELECT seq FROM events WHERE type = 'milestone.deleted')`); n != 0 {
		t.Fatal("milestone.deleted is not the last event")
	}
}

func TestMilestone_Convert(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Roadmap", "teams": []string{"ORB"}, "lead": "chen"})
	m := e.mkMilestone(e.chen, p.ID, "Launch", map[string]any{"description": "ship it", "targetDate": "2030-01-31"})
	keep := e.mkMilestone(e.chen, p.ID, "Later", nil)
	a := e.createIssue(e.chen, map[string]any{"title": "a", "projectId": p.ID, "milestoneId": m.ID})
	e.setState(a.Identifier, "Done")
	arch := e.createIssue(e.chen, map[string]any{"title": "archived", "projectId": p.ID, "milestoneId": m.ID})
	e.exec(`UPDATE issues SET archived_at = now() WHERE id = $1`, arch.ID)
	stay := e.createIssue(e.chen, map[string]any{"title": "stay", "projectId": p.ID, "milestoneId": keep.ID})

	readTok, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("POST", O+"/milestones/"+m.ID.String()+"/convert", readTok, nil), 403, "insufficient_scope")
	expectCode(t, e.do("POST", O+"/milestones/"+uuid.NewString()+"/convert", e.chen, nil), 404, "not_found")

	var np tracker.Project
	e.must(201, e.do("POST", O+"/milestones/"+m.ID.String()+"/convert", e.chen, nil, "Idempotency-Key", "conv-1")).json(t, &np)
	if np.Name != "Launch" || np.Description != "ship it" || np.TargetDate == nil || *np.TargetDate != "2030-01-31" {
		t.Fatalf("new project %+v", np)
	}
	if np.Lead == nil || np.Lead.Username != "chen" || len(np.Teams) != 1 || np.Teams[0].Key != "ORB" || np.ID == p.ID {
		t.Fatalf("lead or teams not copied: %+v", np)
	}
	// A retry with the same key replays; no second project.
	var again tracker.Project
	e.must(201, e.do("POST", O+"/milestones/"+m.ID.String()+"/convert", e.chen, nil, "Idempotency-Key", "conv-1")).json(t, &again)
	if again.ID != np.ID {
		t.Fatal("retry made a second project")
	}
	if n := e.countRows(`SELECT count(*) FROM projects WHERE name = 'Launch'`); n != 1 {
		t.Fatalf("projects named Launch: %d", n)
	}
	expectCode(t, e.do("GET", O+"/milestones/"+m.ID.String(), e.chen, nil), 404, "not_found")

	// Both issues (the archived one too) moved and lost the milestone; the other milestone is untouched.
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = ANY($1) AND project_id = $2 AND milestone_id IS NULL`,
		[]uuid.UUID{a.ID, arch.ID}, np.ID); n != 2 {
		t.Fatalf("issues not moved: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = $1 AND project_id = $2 AND milestone_id = $3`, stay.ID, p.ID, keep.ID); n != 1 {
		t.Fatal("an issue of another milestone changed")
	}
	if np.IssueCounts.Total != 1 || np.IssueCounts.Done != 1 {
		t.Fatalf("new project counts %+v", np.IssueCounts)
	}
	// Events: project.created, then milestone.converted last, with ids and the name.
	if e.eventCount("milestone.converted") != 1 {
		t.Fatal("want one milestone.converted")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'milestone.converted' AND entity_id = $1
		AND (SELECT array_agg(k ORDER BY k) FROM jsonb_object_keys(payload) k) = ARRAY['id','name','newProjectId','projectId']`, m.ID); n != 1 {
		t.Fatal("payload is not ids and the name")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE seq > (SELECT seq FROM events WHERE type = 'milestone.converted')`); n != 0 {
		t.Fatal("milestone.converted is not the last event")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'project.created' AND entity_id = $1`, np.ID); n != 1 {
		t.Fatal("want project.created for the new project")
	}
}

// Cross-org: another org's milestone is 404 for delete and convert (a path); its
// id in the issue filter is the empty list.
func TestMilestone_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{}) // unpinned, a member of both

	A := "/api/v1/orgs/acme"
	var ap tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "acme project"})).json(t, &ap)
	var am tracker.Milestone
	e.must(201, e.do("POST", A+"/milestones", tok, map[string]any{"projectId": ap.ID, "name": "acme ms"})).json(t, &am)
	e.must(201, e.do("POST", A+"/issues", tok, map[string]any{"team": "ACM", "title": "a", "projectId": ap.ID, "milestoneId": am.ID}))

	expectCode(t, e.do("DELETE", O+"/milestones/"+am.ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", O+"/milestones/"+am.ID.String()+"/convert", tok, nil), 404, "not_found")
	var l page[tracker.Issue]
	e.must(200, e.do("GET", O+"/issues?milestone="+am.ID.String(), tok, nil)).json(t, &l)
	if len(l.Items) != 0 {
		t.Fatalf("another org's milestone matched: %v", identifiers(l.Items))
	}
	if n := e.countRows(`SELECT count(*) FROM milestones WHERE id = $1`, am.ID); n != 1 {
		t.Fatal("another org's milestone was deleted")
	}
}

// LAUN-279 fix round (decisions-T66 #3, #4): convert is refused for a caller who does not see every
// team of the project or of the milestone's issues, and nothing moves.
func TestMilestone_ConvertRestricted(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	// mk makes a project with the given teams, one milestone, and one visible (ORB) issue in it.
	mk := func(name string, teams []string, hiddenIssue bool) (tracker.Project, tracker.Milestone, []uuid.UUID) {
		p := e.createProject(e.chen, map[string]any{"name": name, "teams": teams})
		m := e.mkMilestone(e.chen, p.ID, name+" ms", nil)
		vis := e.createIssue(e.chen, map[string]any{"title": name + " visible", "projectId": p.ID, "milestoneId": m.ID})
		ids := []uuid.UUID{vis.ID}
		if hiddenIssue {
			hid := e.createIssue(e.chen, map[string]any{"title": name + " hidden", "team": "HID"})
			// A team of the issue need not be a team of the project in the table: force the state a
			// race or an old import could leave, so the issue-level guard is tested on its own.
			e.exec(`UPDATE issues SET project_id = $1, milestone_id = $2 WHERE id = $3`, p.ID, m.ID, hid.ID)
			ids = append(ids, hid.ID)
		}
		return p, m, ids
	}
	convert := func(tok string, m tracker.Milestone) resp {
		return e.do("POST", O+"/milestones/"+m.ID.String()+"/convert", tok, nil)
	}
	unchanged := func(p tracker.Project, m tracker.Milestone, ids []uuid.UUID) {
		t.Helper()
		if n := e.countRows(`SELECT count(*) FROM milestones WHERE id = $1`, m.ID); n != 1 {
			t.Fatal("milestone was deleted")
		}
		if n := e.countRows(`SELECT count(*) FROM issues WHERE id = ANY($1) AND project_id = $2 AND milestone_id = $3`, ids, p.ID, m.ID); n != len(ids) {
			t.Fatalf("issues moved: %d of %d unchanged", n, len(ids))
		}
		if n := e.countRows(`SELECT count(*) FROM projects WHERE name = $1`, m.Name); n != 0 {
			t.Fatal("a project was made")
		}
		if e.eventCount("milestone.converted") != 0 {
			t.Fatal("milestone.converted was emitted")
		}
	}

	// Hidden-team issue in the milestone: 400, the fixed text, nothing moved.
	p, m, ids := mk("Held", []string{"ORB"}, true)
	r := convert(f.restricted, m)
	expectCode(t, r, 400, "validation_failed")
	if strings.Contains(string(r.body), "HID") || strings.Contains(strings.ToLower(string(r.body)), "hidden") {
		t.Fatalf("the refusal names the hidden team: %s", r.body)
	}
	unchanged(p, m, ids)

	// A hidden team on the project: 400 too.
	p2, m2, ids2 := mk("Wide", []string{"ORB", "HID"}, false)
	expectCode(t, convert(f.restricted, m2), 400, "validation_failed")
	unchanged(p2, m2, ids2)

	// An org-wide project (no team): 400 for the restricted caller (T20 #39).
	p3, m3, ids3 := mk("Open", nil, false)
	expectCode(t, convert(f.restricted, m3), 400, "validation_failed")
	unchanged(p3, m3, ids3)

	// Only visible issues and teams: it works, and the new project has the same teams.
	_, m4, ids4 := mk("Clean", []string{"ORB"}, false)
	var np tracker.Project
	e.must(201, convert(f.restricted, m4)).json(t, &np)
	if len(np.Teams) != 1 || np.Teams[0].Key != "ORB" {
		t.Fatalf("teams %+v", np.Teams)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = ANY($1) AND project_id = $2 AND milestone_id IS NULL`, ids4, np.ID); n != len(ids4) {
		t.Fatal("visible issues did not move")
	}

	// An all-access member converts the held milestone, hidden issue and all.
	var mp tracker.Project
	e.must(201, convert(f.member, m)).json(t, &mp)
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = ANY($1) AND project_id = $2 AND milestone_id IS NULL`, ids, mp.ID); n != len(ids) {
		t.Fatal("the all-access member's convert did not move every issue")
	}
	_ = p
}

// A write that names a milestone that a delete or convert removed under it is a clean 4xx, never 500
// (issues_milestone_fk is in database.goneFKs). The first part names a deleted milestone; the second
// races the writers against delete and convert.
func TestMilestone_LostRaceIsClean(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Race", "teams": []string{"ORB"}})
	iss := e.createIssue(e.chen, map[string]any{"title": "mover"})
	// After the delete, a writer that names the milestone is 400 (a body reference), never 500.
	m := e.mkMilestone(e.chen, p.ID, "gone", nil)
	e.must(204, e.do("DELETE", O+"/milestones/"+m.ID.String(), e.chen, nil))
	expectCode(t, e.do("POST", O+"/issues", e.chen,
		map[string]any{"title": "late", "projectId": p.ID, "milestoneId": m.ID}), 400, "validation_failed")
	e.must(200, e.do("PATCH", O+"/issues/"+iss.Identifier, e.chen, map[string]any{"projectId": p.ID}))
	expectCode(t, e.do("PATCH", O+"/issues/"+iss.Identifier, e.chen, map[string]any{"milestoneId": m.ID}), 400, "validation_failed")

	req := func(method, path string, body any) func() (resp, error) {
		return func() (resp, error) { return e.request(method, O+path, e.chen, body) }
	}
	for _, op := range []string{"delete", "convert"} {
		for i := 0; i < 20; i++ {
			m := e.mkMilestone(e.chen, p.ID, fmt.Sprintf("%s-%d", op, i), nil)
			first := req("DELETE", "/milestones/"+m.ID.String(), nil)
			if op == "convert" {
				first = req("POST", "/milestones/"+m.ID.String()+"/convert", nil)
			}
			a, b := e.raceOnce(i, first, req("POST", "/issues",
				map[string]any{"title": "x", "projectId": p.ID, "milestoneId": m.ID}))
			for _, x := range []resp{a, b} {
				if x.status >= 500 && x.status != 503 {
					t.Fatalf("%s round %d: %d %s", op, i, x.status, x.body)
				}
			}
			c, d := e.raceOnce(i, first, req("PATCH", "/issues/"+iss.Identifier, map[string]any{"milestoneId": m.ID}))
			_ = c
			if d.status >= 500 && d.status != 503 {
				t.Fatalf("%s patch round %d: %d %s", op, i, d.status, d.body)
			}
		}
	}
}

// LAUN-411: a milestone of a project that only a hidden team holds is 404 for delete and convert (T20
// #38, never 400 or 403), and nothing changes. A project with a visible team is not hidden.
func TestMilestone_HiddenProjectIs404(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	p := e.createProject(e.chen, map[string]any{"name": "Secret plan", "teams": []string{"HID"}})
	m := e.mkMilestone(e.chen, p.ID, "Secret step", nil)
	iss := e.createIssue(e.chen, map[string]any{"title": "secret", "team": "HID", "projectId": p.ID, "milestoneId": m.ID})

	expectCode(t, e.do("POST", O+"/milestones/"+m.ID.String()+"/convert", f.restricted, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", O+"/milestones/"+m.ID.String(), f.restricted, nil), 404, "not_found")
	if n := e.countRows(`SELECT count(*) FROM milestones WHERE id = $1`, m.ID); n != 1 {
		t.Fatal("a hidden milestone was deleted")
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = $1 AND project_id = $2 AND milestone_id = $3`, iss.ID, p.ID, m.ID); n != 1 {
		t.Fatal("a hidden issue moved")
	}
	if e.eventCount("milestone.converted") != 0 || e.eventCount("milestone.deleted") != 0 {
		t.Fatal("an event was emitted for a hidden milestone")
	}
}

// LAUN-412: a milestone delete clears milestone_id on its issues, so each issue gets version + 1 and a
// fresh updated_at; an issue of another milestone is untouched.
func TestMilestone_DeleteBumpsIssueVersion(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Roadmap", "teams": []string{"ORB"}})
	m := e.mkMilestone(e.chen, p.ID, "Alpha", nil)
	other := e.mkMilestone(e.chen, p.ID, "Beta", nil)
	a := e.createIssue(e.chen, map[string]any{"title": "a", "projectId": p.ID, "milestoneId": m.ID})
	o := e.createIssue(e.chen, map[string]any{"title": "o", "projectId": p.ID, "milestoneId": other.ID})
	e.exec(`UPDATE issues SET updated_at = now() - interval '1 day' WHERE id = ANY($1)`, []uuid.UUID{a.ID, o.ID})
	var vA, vO int
	if err := e.pool.QueryRow(context.Background(), `SELECT (SELECT version FROM issues WHERE id = $1), (SELECT version FROM issues WHERE id = $2)`, a.ID, o.ID).Scan(&vA, &vO); err != nil {
		t.Fatal(err)
	}
	e.must(204, e.do("DELETE", O+"/milestones/"+m.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = $1 AND milestone_id IS NULL AND version = $2 AND updated_at > now() - interval '1 hour'`, a.ID, vA+1); n != 1 {
		t.Fatal("the detached issue got no version bump and fresh updated_at")
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = $1 AND milestone_id = $2 AND version = $3 AND updated_at < now() - interval '1 hour'`, o.ID, other.ID, vO); n != 1 {
		t.Fatal("an issue of another milestone changed")
	}
}
