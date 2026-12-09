package api

import (
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/tracker"
)

// LAUN-274 (decisions-T76-project-dependencies.md): dependencies between projects.

func depPath(project string) string { return O + "/projects/" + project + "/dependencies" }

func (e *env) depDeps(token, project string) tracker.ProjectDependencies {
	e.t.Helper()
	var d tracker.ProjectDependencies
	e.must(200, e.do("GET", depPath(project), token, nil)).json(e.t, &d)
	return d
}

func (e *env) addDep(token, project, typ, other string) tracker.ProjectDependency {
	e.t.Helper()
	var d tracker.ProjectDependency
	e.must(201, e.do("POST", depPath(project), token, map[string]any{"type": typ, "projectId": other})).json(e.t, &d)
	return d
}

func TestProjectDependencies_AddListRemoveAndViolation(t *testing.T) {
	e := newEnv(t)
	a := e.createProject(e.chen, map[string]any{"name": "A", "startDate": "2026-01-01", "targetDate": "2026-03-31"})
	b := e.createProject(e.chen, map[string]any{"name": "B", "startDate": "2026-03-01", "targetDate": "2026-06-30"})
	c := e.createProject(e.chen, map[string]any{"name": "C"}) // no dates
	as, bs, cs := a.ID.String(), b.ID.String(), c.ID.String()

	// A blocks B; B starts (03-01) before A's target (03-31): violated.
	d := e.addDep(e.chen, as, "blocks", bs)
	if d.Type != "blocks" || d.Project.ID != b.ID || !d.Violated || d.CreatedBy == nil {
		t.Fatalf("created: %+v", d)
	}
	got := e.depDeps(e.chen, bs)
	if len(got.BlockedBy) != 1 || got.BlockedBy[0].Project.ID != a.ID || got.BlockedBy[0].Type != "blockedBy" || !got.BlockedBy[0].Violated || len(got.Blocks) != 0 {
		t.Fatalf("B sees: %+v", got)
	}
	// The same edge, added from the other side, is a duplicate (either direction).
	e.must(409, e.do("POST", depPath(bs), e.chen, map[string]any{"type": "blockedBy", "projectId": as}))
	e.must(409, e.do("POST", depPath(bs), e.chen, map[string]any{"type": "blocks", "projectId": as}))

	// Missing dates: never violated.
	e.addDep(e.chen, bs, "blocks", cs)
	if g := e.depDeps(e.chen, cs); len(g.BlockedBy) != 1 || g.BlockedBy[0].Violated {
		t.Fatalf("no date, no violation: %+v", g)
	}

	// Summary on read and list, and the filter.
	var pb tracker.Project
	e.must(200, e.do("GET", O+"/projects/"+bs, e.chen, nil)).json(t, &pb)
	if s := pb.Dependencies; s.Blocks != 1 || s.BlockedBy != 1 || s.Violated != 1 {
		t.Fatalf("B summary: %+v", s)
	}
	names := func(q string) []string {
		var pg page[tracker.Project]
		e.must(200, e.do("GET", O+"/projects?"+q, e.chen, nil)).json(t, &pg)
		var out []string
		for _, p := range pg.Items {
			out = append(out, p.Name)
		}
		return out
	}
	set := func(v []string) map[string]bool {
		m := map[string]bool{}
		for _, s := range v {
			m[s] = true
		}
		return m
	}
	if m := set(names("dependency=violated")); len(m) != 2 || !m["A"] || !m["B"] {
		t.Fatalf("violated: %v", m)
	}
	if m := set(names("dependency=blockedBy")); len(m) != 2 || !m["B"] || !m["C"] {
		t.Fatalf("blockedBy: %v", m)
	}
	if m := set(names("dependency=blocks")); len(m) != 2 || !m["A"] || !m["B"] {
		t.Fatalf("blocks: %v", m)
	}
	if m := set(names("dependency=any")); len(m) != 3 {
		t.Fatalf("any: %v", m)
	}
	e.must(400, e.do("GET", O+"/projects?dependency=nonsense", e.chen, nil))

	// A completed blocker is no violation (the work is done).
	e.must(200, e.do("PATCH", O+"/projects/"+as, e.chen, map[string]any{"state": "completed"}))
	if g := e.depDeps(e.chen, bs); g.BlockedBy[0].Violated {
		t.Fatal("a completed blocker still flags")
	}
	e.must(200, e.do("PATCH", O+"/projects/"+as, e.chen, map[string]any{"state": "started"}))
	// B starting on the target date is not a violation (strictly before only).
	e.must(200, e.do("PATCH", O+"/projects/"+bs, e.chen, map[string]any{"startDate": "2026-03-31"}))
	if g := e.depDeps(e.chen, bs); g.BlockedBy[0].Violated {
		t.Fatal("start on the target date flags")
	}

	// Events: ids only.
	if n := e.eventCount("project_dependency.created"); n != 2 {
		t.Fatalf("created events %d", n)
	}
	e.must(204, e.do("DELETE", depPath(as)+"/"+d.ID.String(), e.chen, nil))
	e.must(404, e.do("DELETE", depPath(as)+"/"+d.ID.String(), e.chen, nil))
	if n := e.eventCount("project_dependency.deleted"); n != 1 {
		t.Fatalf("deleted events %d", n)
	}
	var payload string
	if err := e.pool.QueryRow(t.Context(), `SELECT payload::text FROM events WHERE type = 'project_dependency.deleted'`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"A"`, `"B"`, "name"} {
		if strings.Contains(payload, bad) {
			t.Fatalf("payload %s holds %s", payload, bad)
		}
	}
	if g := e.depDeps(e.chen, bs); len(g.BlockedBy) != 0 {
		t.Fatalf("after delete: %+v", g)
	}
}

func TestProjectDependencies_Validation(t *testing.T) {
	e := newEnv(t)
	a := e.createProject(e.chen, map[string]any{"name": "A"}).ID.String()
	b := e.createProject(e.chen, map[string]any{"name": "B"}).ID.String()
	c := e.createProject(e.chen, map[string]any{"name": "C"}).ID.String()
	e.must(400, e.do("POST", depPath(a), e.chen, map[string]any{"type": "blocks", "projectId": a}))                // self
	e.must(400, e.do("POST", depPath(a), e.chen, map[string]any{"type": "related", "projectId": b}))               // type
	e.must(400, e.do("POST", depPath(a), e.chen, map[string]any{"type": "blocks"}))                                // no project
	e.must(400, e.do("POST", depPath(a), e.chen, map[string]any{"type": "blocks", "projectId": uuid.NewString()})) // unknown
	e.must(404, e.do("POST", depPath(uuid.NewString()), e.chen, map[string]any{"type": "blocks", "projectId": b}))
	e.must(404, e.do("GET", depPath("not-a-uuid"), e.chen, nil))

	// Loops: A blocks B, B blocks C; C blocks A (and B blocks A) are refused.
	e.addDep(e.chen, a, "blocks", b)
	e.addDep(e.chen, b, "blocks", c)
	e.must(409, e.do("POST", depPath(c), e.chen, map[string]any{"type": "blocks", "projectId": a}))
	e.must(409, e.do("POST", depPath(a), e.chen, map[string]any{"type": "blockedBy", "projectId": c}))
	// A diamond is not a loop.
	e.addDep(e.chen, a, "blocks", c)
	if n := e.countRows(`SELECT count(*) FROM project_dependencies`); n != 3 {
		t.Fatalf("rows %d", n)
	}

	// The cap: 50 edges per project, counted on both sides.
	hub := e.createProject(e.chen, map[string]any{"name": "Hub"}).ID.String()
	for i := 0; i < 50; i++ {
		p := e.createProject(e.chen, map[string]any{"name": "P"}).ID
		if _, err := e.pool.Exec(t.Context(), `INSERT INTO project_dependencies (org_id, blocker_id, blocked_id) VALUES ($1, $2, $3)`, e.orgID, hub, p); err != nil {
			t.Fatal(err)
		}
	}
	e.must(400, e.do("POST", depPath(hub), e.chen, map[string]any{"type": "blocks", "projectId": a}))
	e.must(400, e.do("POST", depPath(a), e.chen, map[string]any{"type": "blockedBy", "projectId": hub}))

	// Idempotency-Key replays the create.
	x := e.createProject(e.chen, map[string]any{"name": "X"}).ID.String()
	y := e.createProject(e.chen, map[string]any{"name": "Y"}).ID.String()
	body := map[string]any{"type": "blocks", "projectId": y}
	e.must(201, e.do("POST", depPath(x), e.chen, body, "Idempotency-Key", "dep1"))
	e.must(201, e.do("POST", depPath(x), e.chen, body, "Idempotency-Key", "dep1"))
	if n := e.countRows(`SELECT count(*) FROM project_dependencies WHERE blocker_id = $1`, uuid.MustParse(x)); n != 1 {
		t.Fatalf("rows %d", n)
	}

	// A project delete takes its edges with it (T26) and the other project stays.
	// It emits project.deleted only: no per-edge event.
	depDeleted, projDeleted := e.eventCount("project_dependency.deleted"), e.eventCount("project.deleted")
	e.must(204, e.do("DELETE", O+"/projects/"+x, e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM project_dependencies WHERE blocker_id = $1 OR blocked_id = $1`, uuid.MustParse(x)); n != 0 {
		t.Fatalf("edges left: %d", n)
	}
	if g := e.depDeps(e.chen, y); len(g.BlockedBy) != 0 {
		t.Fatalf("%+v", g)
	}
	if e.eventCount("project_dependency.deleted") != depDeleted || e.eventCount("project.deleted") != projDeleted+1 {
		t.Fatal("a project delete must emit project.deleted only")
	}
}

// Two opposite edges at once: the org lock lets exactly one in, the other is a loop (409).
func TestProjectDependencies_ConcurrentOppositeEdges(t *testing.T) {
	e := newEnv(t)
	for round := 0; round < 5; round++ {
		a := e.createProject(e.chen, map[string]any{"name": "A"}).ID.String()
		b := e.createProject(e.chen, map[string]any{"name": "B"}).ID.String()
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, c := range []struct{ from, to string }{{a, b}, {b, a}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r, err := e.request("POST", depPath(c.from), e.chen, map[string]any{"type": "blocks", "projectId": c.to})
				if err != nil {
					t.Error(err)
					return
				}
				codes[i] = r.status
			}()
		}
		wg.Wait()
		if !(codes[0] == 201 && codes[1] == 409) && !(codes[0] == 409 && codes[1] == 201) {
			t.Fatalf("round %d: statuses %v, want one 201 and one 409", round, codes)
		}
	}
}

func TestProjectDependencies_CrossOrg(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	mine := e.createProject(e.chen, map[string]any{"name": "Mine"}).ID.String()
	var theirs tracker.Project
	e.must(201, e.do("POST", "/api/v1/orgs/elsewhere/projects", f.outsider, map[string]any{"name": "Theirs"})).json(t, &theirs)
	// In a body: 400. In a path: 404.
	e.must(400, e.do("POST", depPath(mine), e.chen, map[string]any{"type": "blocks", "projectId": theirs.ID}))
	e.must(404, e.do("GET", depPath(theirs.ID.String()), e.chen, nil))
	e.must(404, e.do("POST", depPath(theirs.ID.String()), e.chen, map[string]any{"type": "blocks", "projectId": mine}))
	e.must(404, e.do("GET", depPath(mine), f.outsider, nil))
	if n := e.countRows(`SELECT count(*) FROM project_dependencies`); n != 0 {
		t.Fatalf("rows %d", n)
	}
}

func TestProjectDependencies_HiddenProjects(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hidden := f.hidden["project"]
	shared := f.plan.shared.String() // ORB + HID: visible to the restricted member
	open := e.createProject(e.chen, map[string]any{"name": "Open"}).ID.String()
	orbOnly := e.createProject(e.chen, map[string]any{"name": "ORB only", "teams": []string{"ORB"}}).ID.String()

	// The restricted member: a hidden project is 404 in the path, 400 in the body.
	e.must(404, e.do("GET", depPath(hidden), f.restricted, nil))
	e.must(404, e.do("POST", depPath(hidden), f.restricted, map[string]any{"type": "blocks", "projectId": shared}))
	e.must(400, e.do("POST", depPath(shared), f.restricted, map[string]any{"type": "blocks", "projectId": hidden}))
	if n := e.countRows(`SELECT count(*) FROM project_dependencies`); n != 0 {
		t.Fatalf("a refused write left %d rows", n)
	}

	// An admin joins the shared project to the hidden one, and to a visible one.
	hd := e.addDep(e.chen, shared, "blocks", hidden)
	e.addDep(e.chen, shared, "blockedBy", orbOnly)
	e.addDep(e.chen, open, "blocks", shared)

	got := e.depDeps(f.restricted, shared)
	if len(got.Blocks) != 0 || len(got.BlockedBy) != 2 || got.BlockedBy[0].Project.Name != "ORB only" || got.BlockedBy[1].Project.Name != "Open" {
		t.Fatalf("the restricted member reads %+v", got)
	}
	// "open" has no team: visible; the edge is to shared (visible too).
	if g := e.depDeps(f.restricted, open); len(g.Blocks) != 1 {
		t.Fatalf("open: %+v", g)
	}
	// The summary never counts the hidden end.
	var p tracker.Project
	e.must(200, e.do("GET", O+"/projects/"+shared, f.restricted, nil)).json(t, &p)
	if s := p.Dependencies; s.Blocks != 0 || s.BlockedBy != 2 {
		t.Fatalf("restricted summary: %+v", s)
	}
	var admin tracker.Project
	e.must(200, e.do("GET", O+"/projects/"+shared, e.chen, nil)).json(t, &admin)
	if s := admin.Dependencies; s.Blocks != 1 || s.BlockedBy != 2 {
		t.Fatalf("admin summary: %+v", s)
	}
	// The filter does not find a project through its hidden end: "blocks" holds
	// only "open" for the restricted member (shared blocks only the hidden one).
	var pg page[tracker.Project]
	e.must(200, e.do("GET", O+"/projects?dependency=blocks", f.restricted, nil)).json(t, &pg)
	for _, it := range pg.Items {
		if it.ID.String() == shared {
			t.Fatalf("the hidden edge made %s match", it.Name)
		}
	}
	if len(pg.Items) != 2 { // open blocks shared; orbOnly blocks shared
		t.Fatalf("filter items %d", len(pg.Items))
	}
	// The restricted member cannot remove the edge to the hidden project: 404, row kept.
	e.must(404, e.do("DELETE", depPath(shared)+"/"+hd.ID.String(), f.restricted, nil))
	if n := e.countRows(`SELECT count(*) FROM project_dependencies WHERE id = $1`, hd.ID); n != 1 {
		t.Fatal("the edge was removed")
	}
	// Nothing in the answers names the hidden project.
	for _, r := range []resp{e.do("GET", depPath(shared), f.restricted, nil), e.do("GET", O+"/projects/"+shared, f.restricted, nil)} {
		if strings.Contains(string(r.body), hidden) || strings.Contains(string(r.body), "Hidden plan") {
			t.Fatalf("a body names the hidden project: %s", r.body)
		}
	}

	// Event scope: all teams of both projects; the restricted member never reads it.
	for _, r := range f.eventRows() {
		if r.typ != events.ProjectDependencyCreated {
			continue
		}
		if r.scope != events.ScopeKindAll && r.scope != events.ScopeKindOrg {
			t.Errorf("event %d has scope %s", r.seq, r.scope)
		}
	}
	for _, s := range f.feedSeqs(f.restricted) {
		var typ string
		var id uuid.UUID
		if err := e.pool.QueryRow(t.Context(), `SELECT type, entity_id FROM events WHERE org_id = $1 AND seq = $2`, e.orgID, s).Scan(&typ, &id); err != nil {
			t.Fatal(err)
		}
		if typ == events.ProjectDependencyCreated && id == hd.ID {
			t.Fatal("the restricted member read the event of an edge to a hidden project")
		}
	}
}

// The loop walk and the cap count EVERY edge, hidden ones included (decisions-T76 #6, #8).
func TestProjectDependencies_LoopAndCapSeeHiddenEdges(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hidden := f.hidden["project"]
	a := e.createProject(e.chen, map[string]any{"name": "Chain A"}).ID.String()
	c := e.createProject(e.chen, map[string]any{"name": "Chain C"}).ID.String()
	// The admin builds A blocks H blocks C. The restricted member sees A and C, not H.
	e.addDep(e.chen, a, "blocks", hidden)
	e.addDep(e.chen, hidden, "blocks", c)
	if g := e.depDeps(f.restricted, a); len(g.Blocks) != 0 {
		t.Fatalf("the restricted member sees the hidden end: %+v", g)
	}
	// C blocks A would close the loop through H: 409, in the words that name nothing.
	r := e.must(409, e.do("POST", depPath(c), f.restricted, map[string]any{"type": "blocks", "projectId": a}))
	if strings.Contains(string(r.body), hidden) || strings.Contains(string(r.body), "Hidden") {
		t.Fatalf("the refusal names the hidden project: %s", r.body)
	}
	e.must(409, e.do("POST", depPath(a), f.restricted, map[string]any{"type": "blockedBy", "projectId": c}))
	if n := e.countRows(`SELECT count(*) FROM project_dependencies`); n != 2 {
		t.Fatalf("rows %d", n)
	}

	// The cap: V holds 49 visible edges and 1 to the hidden project (admin). The
	// restricted member sees 49, yet the 51st is refused.
	v := e.createProject(e.chen, map[string]any{"name": "Cap V"}).ID
	for i := 0; i < 49; i++ {
		p := e.createProject(e.chen, map[string]any{"name": "Cap P"}).ID
		if _, err := e.pool.Exec(t.Context(), `INSERT INTO project_dependencies (org_id, blocker_id, blocked_id) VALUES ($1, $2, $3)`, e.orgID, v, p); err != nil {
			t.Fatal(err)
		}
	}
	e.addDep(e.chen, v.String(), "blocks", hidden)
	if g := e.depDeps(f.restricted, v.String()); len(g.Blocks) != 49 {
		t.Fatalf("the restricted member sees %d edges, want 49", len(g.Blocks))
	}
	extra := e.createProject(e.chen, map[string]any{"name": "Cap extra"}).ID.String()
	e.must(400, e.do("POST", depPath(v.String()), f.restricted, map[string]any{"type": "blocks", "projectId": extra}))
}

// A project that moves to a team the viewer cannot see drops out of the viewer's lists.
func TestProjectDependencies_TeamMoveChangesVisibility(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	shared := f.plan.shared.String()
	other := e.createProject(e.chen, map[string]any{"name": "Mover", "teams": []string{"ORB"}}).ID.String()
	e.addDep(e.chen, shared, "blockedBy", other)
	if g := e.depDeps(f.restricted, shared); len(g.BlockedBy) != 1 {
		t.Fatalf("before the move: %+v", g)
	}
	e.must(200, e.do("PATCH", O+"/projects/"+other, e.chen, map[string]any{"teams": []string{"HID"}}))
	if g := e.depDeps(f.restricted, shared); len(g.BlockedBy) != 0 {
		t.Fatalf("after the move the edge is still listed: %+v", g)
	}
	var p tracker.Project
	e.must(200, e.do("GET", O+"/projects/"+shared, f.restricted, nil)).json(t, &p)
	if p.Dependencies.BlockedBy != 0 {
		t.Fatalf("summary after the move: %+v", p.Dependencies)
	}
	if g := e.depDeps(e.chen, shared); len(g.BlockedBy) != 1 {
		t.Fatalf("the admin lost the edge: %+v", g)
	}
}
