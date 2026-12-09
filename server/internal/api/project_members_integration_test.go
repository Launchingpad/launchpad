package api

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Project members (LAUN-357, docs/internal/decisions-T114-project-members.md).

const pmBase = "/api/v1/orgs/orbit/projects/"

func (e *env) projectMembers(token, project string) []tracker.ProjectMember {
	e.t.Helper()
	var out tracker.ProjectMemberList
	e.must(200, e.do("GET", pmBase+project+"/members", token, nil)).json(e.t, &out)
	return out.Items
}

// followRow reads the stored follow of a user: whether it exists and whether
// the membership made it.
func (e *env) followRow(userID, projectID uuid.UUID) (exists, fromMembership bool) {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*), coalesce(bool_or(from_membership), false) FROM project_follows
		WHERE org_id = $1 AND user_id = $2 AND project_id = $3`, e.orgID, userID, projectID).Scan(&n, &fromMembership); err != nil {
		e.t.Fatal(err)
	}
	return n == 1, fromMembership
}

// Add, repeat, list, remove; who may change whom; the follow that comes with
// a membership; the "my projects" filter; the events hold ids only.
func TestProjectMembers_Routes(t *testing.T) {
	e := newEnv(t)
	dana, eve := e.newUser("dana"), e.newUser("eve")
	e.addMember(e.orgID, dana.ID, "member")
	e.addMember(e.orgID, eve.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	etok, _ := e.newToken(eve.ID, tokenOpts{pin: &e.orgID})
	p := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	path := pmBase + p.ID.String() + "/members"
	followPath := "/api/v1/orgs/orbit/me/projects/" + p.ID.String() + "/follow"
	count := func(typ string) int { return e.countRows(`SELECT count(*) FROM events WHERE type = $1`, typ) }

	// An org admin adds a member: 201, a follow with the defaults made by the membership.
	var m tracker.ProjectMember
	e.must(201, e.do("POST", path, e.chen, map[string]any{"user": "dana"})).json(t, &m)
	if m.ID != dana.ID || m.Username != "dana" {
		t.Fatalf("member %+v", m)
	}
	if ex, fm := e.followRow(dana.ID, p.ID); !ex || !fm {
		t.Fatalf("follow exists %v from membership %v", ex, fm)
	}
	var newIssues, closed, desc, updates bool
	if err := e.pool.QueryRow(context.Background(), `SELECT new_issues, closed_issues, description_changes, updates FROM project_follows
		WHERE user_id = $1`, dana.ID).Scan(&newIssues, &closed, &desc, &updates); err != nil {
		t.Fatal(err)
	}
	if !newIssues || !closed || desc || !updates {
		t.Fatalf("default choices %v %v %v %v", newIssues, closed, desc, updates)
	}
	if n := count("project.member_added"); n != 1 {
		t.Fatalf("added events %d", n)
	}
	// A repeat: 200, no new event.
	e.must(200, e.do("POST", path, e.chen, map[string]any{"user": "dana"}))
	if n := count("project.member_added"); n != 1 {
		t.Fatalf("a repeat wrote an event: %d", n)
	}
	// The event holds ids only.
	var raw []byte
	if err := e.pool.QueryRow(context.Background(), `SELECT payload FROM events WHERE type = 'project.member_added'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var pl map[string]any
	if err := json.Unmarshal(raw, &pl); err != nil {
		t.Fatal(err)
	}
	if len(pl) != 2 || pl["projectId"] != p.ID.String() || pl["userId"] != dana.ID.String() {
		t.Fatalf("payload %v", pl)
	}

	// Refusals: an agent, an unknown user, a missing field, an unknown field.
	e.must(400, e.do("POST", path, e.chen, map[string]any{"user": "claude"})).errCode(t)
	e.must(400, e.do("POST", path, e.chen, map[string]any{"user": "nobody"})).errCode(t)
	e.must(400, e.do("POST", path, e.chen, map[string]any{})).errCode(t)
	e.must(400, e.do("POST", path, e.chen, map[string]any{"user": "dana", "role": "editor"})).errCode(t)
	// Neither admin nor lead: no change of another person; a change of themself is fine.
	e.must(403, e.do("POST", path, dtok, map[string]any{"user": "eve"})).errCode(t)
	// No username oracle: a known and an unknown name get the same 403, on add and on remove.
	for _, method := range []string{"POST", "DELETE"} {
		var known, unknown []byte
		if method == "POST" {
			known = e.must(403, e.do(method, path, dtok, map[string]any{"user": "chen"})).body
			unknown = e.must(403, e.do(method, path, dtok, map[string]any{"user": "no-such-person"})).body
		} else {
			known = e.must(403, e.do(method, path+"/chen", dtok, nil)).body
			unknown = e.must(403, e.do(method, path+"/no-such-person", dtok, nil)).body
		}
		if string(known) != string(unknown) {
			t.Fatalf("%s answers differ: %s vs %s", method, known, unknown)
		}
	}
	e.must(403, e.do("DELETE", path+"/"+eve.ID.String(), dtok, nil)).errCode(t)
	e.must(201, e.do("POST", path, etok, map[string]any{"user": "me"}))
	// The lead may remove others (by username too).
	e.must(200, e.do("PATCH", pmBase+p.ID.String(), e.chen, map[string]any{"lead": "dana"}))
	e.must(204, e.do("DELETE", path+"/eve", dtok, nil))
	if len(e.projectMembers(e.chen, p.ID.String())) != 1 {
		t.Fatalf("members after the lead removed eve")
	}
	if ex, _ := e.followRow(eve.ID, p.ID); ex {
		t.Fatal("eve's membership follow stayed")
	}

	// A follow the person edited is theirs: removing the membership keeps it.
	e.must(201, e.do("POST", path, e.chen, map[string]any{"user": "eve"}))
	e.must(200, e.do("PUT", followPath, etok, map[string]any{"updates": false}))
	if ex, fm := e.followRow(eve.ID, p.ID); !ex || fm {
		t.Fatalf("an edited follow: exists %v fromMembership %v", ex, fm)
	}
	e.must(204, e.do("DELETE", path+"/"+eve.ID.String(), e.chen, nil))
	if ex, _ := e.followRow(eve.ID, p.ID); !ex {
		t.Fatal("the member's own follow was removed with the membership")
	}
	// A follow that exists before the add is not marked as from the membership.
	e.must(201, e.do("POST", path, e.chen, map[string]any{"user": "eve"}))
	if _, fm := e.followRow(eve.ID, p.ID); fm {
		t.Fatal("an existing follow was marked as from the membership")
	}

	// Removing a non-member changes nothing and emits nothing.
	removed := count("project.member_removed")
	e.must(204, e.do("DELETE", path+"/"+uuid.NewString(), e.chen, nil))
	e.must(204, e.do("DELETE", path+"/nobody", e.chen, nil))
	if n := count("project.member_removed"); n != removed {
		t.Fatalf("removing a non-member wrote an event")
	}

	// "My projects" filter.
	var page struct{ Items []tracker.Project }
	e.must(200, e.do("GET", "/api/v1/orgs/orbit/projects?member=me", dtok, nil)).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != p.ID {
		t.Fatalf("member=me %+v", page.Items)
	}
	e.must(200, e.do("GET", "/api/v1/orgs/orbit/projects?member=chen", e.chen, nil)).json(t, &page)
	if len(page.Items) != 0 {
		t.Fatalf("member=chen %+v", page.Items)
	}
}

// A project of another org is the 404 of a missing project, for each route.
func TestProjectMembers_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{}) // a member of both orgs
	var ap tracker.Project
	e.must(201, e.do("POST", "/api/v1/orgs/acme/projects", tok, map[string]any{"name": "acme project"})).json(t, &ap)
	e.must(404, e.do("GET", pmBase+ap.ID.String()+"/members", tok, nil)).errCode(t)
	e.must(404, e.do("POST", pmBase+ap.ID.String()+"/members", tok, map[string]any{"user": "me"})).errCode(t)
	e.must(404, e.do("DELETE", pmBase+ap.ID.String()+"/members/me", tok, nil)).errCode(t)
	if n := e.countRows(`SELECT count(*) FROM project_members`); n != 0 {
		t.Fatalf("a cross-org call wrote %d rows", n)
	}
	// The members of one org do not show in another.
	e.must(201, e.do("POST", "/api/v1/orgs/acme/projects/"+ap.ID.String()+"/members", tok, map[string]any{"user": "me"}))
	op := e.createProject(e.chen, map[string]any{"name": "orbit project"})
	if got := e.projectMembers(e.chen, op.ID.String()); len(got) != 0 {
		t.Fatalf("an acme member shows in orbit: %+v", got)
	}
}

// Membership grants no access: a restricted member added to a project of a
// hidden team still gets 404 on it and sees nothing of it; the members and
// their events follow the project's teams.
func TestProjectMembers_HiddenTeam(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hid := f.hidden["project"]
	hp := f.orgPath("/projects/" + hid + "/members")
	var rname string
	if err := e.pool.QueryRow(context.Background(), `SELECT username FROM users WHERE id = $1`, f.restrictedID).Scan(&rname); err != nil {
		t.Fatal(err)
	}
	// The admin adds the restricted member (and another person) to the hidden project.
	e.must(201, e.do("POST", hp, e.chen, map[string]any{"user": "hank"}))
	e.must(201, e.do("POST", hp, e.chen, map[string]any{"user": rname}))
	// The restricted member: 404 on every route, not in "my projects", no follow listed.
	e.must(404, e.do("GET", hp, f.restricted, nil)).errCode(t)
	e.must(404, e.do("POST", hp, f.restricted, map[string]any{"user": "me"})).errCode(t)
	e.must(404, e.do("DELETE", hp+"/me", f.restricted, nil)).errCode(t)
	var page struct{ Items []tracker.Project }
	e.must(200, e.do("GET", f.orgPath("/projects?member=me&limit=200"), f.restricted, nil)).json(t, &page)
	for _, p := range page.Items {
		if p.ID.String() == hid {
			t.Fatal("the restricted member sees the hidden project through the membership")
		}
	}
	var fl struct{ Items []struct{ ProjectID string } }
	e.must(200, e.do("GET", f.orgPath("/me/project-follows"), f.restricted, nil)).json(t, &fl)
	for _, it := range fl.Items {
		if it.ProjectID == hid {
			t.Fatal("the hidden project is in the restricted member's follow list")
		}
	}
	// A member with all teams sees both members.
	var ml tracker.ProjectMemberList
	e.must(200, e.do("GET", hp, f.member, nil)).json(t, &ml)
	if len(ml.Items) != 2 {
		t.Fatalf("members %+v", ml.Items)
	}
	// Remove one, then check the events: scope any with the hidden team, never visible to the restricted member.
	e.must(204, e.do("DELETE", hp+"/hank", e.chen, nil))
	seen := map[string]int{}
	for _, r := range f.eventRows() {
		if r.typ != events.ProjectMemberAdded && r.typ != events.ProjectMemberRemoved {
			continue
		}
		seen[r.typ]++
		if r.scope != events.ScopeKindAny || !slices.Contains(r.teams, f.hidID) || r.visibleTo(f.orbID) {
			t.Errorf("event %d %s has scope %s %v", r.seq, r.typ, r.scope, r.teams)
		}
	}
	if seen[events.ProjectMemberAdded] != 2 || seen[events.ProjectMemberRemoved] != 1 {
		t.Fatalf("events %v", seen)
	}
}

// An archived project takes no member change (409), also from an org admin;
// reading the list still works.
func TestProjectMembers_Archived(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Old"})
	path := pmBase + p.ID.String() + "/members"
	e.must(201, e.do("POST", path, e.chen, map[string]any{"user": "me"}))
	testdb.MustExec(t, e.pool, `UPDATE projects SET archived_at = now() WHERE id = $1`, p.ID)
	if c := e.must(409, e.do("POST", path, e.chen, map[string]any{"user": "me"})).errCode(t); c != "conflict" {
		t.Fatalf("code %s", c)
	}
	e.must(409, e.do("DELETE", path+"/me", e.chen, nil)).errCode(t)
	if n := len(e.projectMembers(e.chen, p.ID.String())); n != 1 {
		t.Fatalf("members %d", n)
	}
}
