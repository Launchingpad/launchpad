package api

import (
	"testing"

	"github.com/google/uuid"

	"devops/internal/notify"
	"devops/internal/tracker"
)

// The project follow routes (LAUN-277, docs/internal/decisions-T73-project-follow.md).

const pfBase = "/api/v1/orgs/orbit/me/projects/"

func (e *env) projectFollows(token string) []notify.ProjectFollow {
	e.t.Helper()
	var out notify.ProjectFollowList
	e.must(200, e.do("GET", "/api/v1/orgs/orbit/me/project-follows", token, nil)).json(e.t, &out)
	return out.Items
}

// Follow and unfollow are idempotent; a choice left out keeps its value; the
// defaults are all on but descriptionChanges; an unknown project and an
// unknown field are refused; the follow writes no event.
func TestProjectFollow_Routes(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	path := pfBase + p.ID.String() + "/follow"
	events := e.countRows(`SELECT count(*) FROM events`)

	var f notify.ProjectFollow
	e.must(200, e.do("PUT", path, e.chen, nil)).json(t, &f)
	if f.ProjectID != p.ID || f.ProjectName != "Alpha" || !f.NewIssues || !f.ClosedIssues || f.DescriptionChanges || !f.Updates {
		t.Fatalf("new follow %+v", f)
	}
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"updates": false, "descriptionChanges": true})).json(t, &f)
	if !f.NewIssues || !f.ClosedIssues || !f.DescriptionChanges || f.Updates {
		t.Fatalf("changed follow %+v", f)
	}
	// A repeat with no body keeps the choices.
	e.must(200, e.do("PUT", path, e.chen, nil)).json(t, &f)
	if !f.DescriptionChanges || f.Updates {
		t.Fatalf("repeat changed the choices: %+v", f)
	}
	if n := e.countRows(`SELECT count(*) FROM project_follows`); n != 1 {
		t.Fatalf("rows %d", n)
	}
	if got := e.projectFollows(e.chen); len(got) != 1 || got[0].ProjectID != p.ID || got[0].ProjectName != "Alpha" || got[0].Updates {
		t.Fatalf("list %+v", got)
	}
	// Another member lists their own follows only.
	dana := e.newUser("dana")
	e.addMember(e.orgID, dana.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	if got := e.projectFollows(dtok); len(got) != 0 {
		t.Fatalf("another member sees %+v", got)
	}
	e.must(400, e.do("PUT", path, e.chen, map[string]any{"nope": true})).errCode(t)
	e.must(400, e.do("PUT", path, e.chen, map[string]any{"updates": "yes"}))
	for i := 0; i < 2; i++ {
		e.must(204, e.do("DELETE", path, e.chen, nil))
	}
	if got := e.projectFollows(e.chen); len(got) != 0 {
		t.Fatalf("list after delete %+v", got)
	}
	missing := pfBase + uuid.NewString() + "/follow"
	e.must(404, e.do("PUT", missing, e.chen, nil)).errCode(t)
	e.must(404, e.do("DELETE", missing, e.chen, nil)).errCode(t)
	if n := e.countRows(`SELECT count(*) FROM events`); n != events {
		t.Fatalf("a follow wrote %d events", n-events)
	}
}

// A project of another org is the 404 of a missing project; the follows of
// one org do not show in another.
func TestProjectFollow_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{}) // unpinned: a member of both orgs
	var ap tracker.Project
	e.must(201, e.do("POST", "/api/v1/orgs/acme/projects", tok, map[string]any{"name": "acme project"})).json(t, &ap)
	e.must(404, e.do("PUT", pfBase+ap.ID.String()+"/follow", tok, nil)).errCode(t)
	e.must(404, e.do("DELETE", pfBase+ap.ID.String()+"/follow", tok, nil)).errCode(t)
	if n := e.countRows(`SELECT count(*) FROM project_follows`); n != 0 {
		t.Fatalf("a cross-org call wrote %d rows", n)
	}
	e.must(200, e.do("PUT", "/api/v1/orgs/acme/me/projects/"+ap.ID.String()+"/follow", tok, nil))
	if got := e.projectFollows(tok); len(got) != 0 {
		t.Fatalf("an acme follow shows in orbit: %+v", got)
	}
}
