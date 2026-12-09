package api

import (
	"net/http"
	"testing"

	"devops/internal/tracker"
)

// LAUN-275 (docs/internal/decisions-T59-project-priority.md): a project priority.

func prioOf(p tracker.Project) int {
	if p.Priority == nil {
		return 0
	}
	return int(*p.Priority)
}

func TestProjectPriority_SetChangeClearFilter(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Urgent one", "priority": 1})
	if prioOf(p) != 1 || p.PriorityLabel != "Urgent" {
		t.Fatalf("created %v %q", p.Priority, p.PriorityLabel)
	}
	plain := e.createProject(e.chen, map[string]any{"name": "Plain"})
	if plain.Priority != nil || plain.PriorityLabel != "No priority" {
		t.Fatalf("plain %v %q", plain.Priority, plain.PriorityLabel)
	}
	if z := e.createProject(e.chen, map[string]any{"name": "Zero", "priority": 0}); z.Priority != nil {
		t.Fatalf("0 on create stored %d", *z.Priority)
	}
	path := O + "/projects/" + p.ID.String()

	before := e.eventCount("project.updated")
	var up tracker.Project
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"priority": 3})).json(t, &up)
	if prioOf(up) != 3 || up.PriorityLabel != "Medium" || up.Version != p.Version+1 {
		t.Fatalf("updated %v %q v%d", up.Priority, up.PriorityLabel, up.Version)
	}
	if n := e.eventCount("project.updated"); n != before+1 {
		t.Fatalf("project.updated %d, want %d", n, before+1)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'project.updated' AND entity_id = $1
		AND payload->'changes' = '["priority"]'::jsonb AND seq = (SELECT max(seq) FROM events)`, p.ID); n != 1 {
		t.Fatal("the priority change is not the last event with changes [\"priority\"]")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE entity_id = $1 AND payload::text LIKE '%Medium%'`, p.ID); n != 0 {
		t.Fatal("an event payload holds the priority")
	}
	// The same value writes nothing.
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"priority": 3}))
	if n := e.eventCount("project.updated"); n != before+1 {
		t.Fatalf("a no-op PATCH emitted: %d", n)
	}
	// Another field leaves it alone; the agent may set it.
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"name": "Renamed"})).json(t, &up)
	if prioOf(up) != 3 {
		t.Fatalf("a rename lost the priority")
	}
	e.must(200, e.do("PATCH", path, e.claude, map[string]any{"priority": 2})).json(t, &up)
	if prioOf(up) != 2 {
		t.Fatalf("agent priority %d", prioOf(up))
	}

	// Filter: 1,2 finds it; 0 finds the projects with none.
	if ps := e.listProjectsQ(e.chen, "priority=1,2"); len(ps) != 1 || ps[0].ID != p.ID {
		t.Fatalf("priority=1,2: %+v", ps)
	}
	if ps := e.listProjectsQ(e.chen, "priority=0"); len(ps) != 2 {
		t.Fatalf("priority=0 found %d", len(ps))
	}
	expectCode(t, e.do("GET", O+"/projects?priority=5", e.chen, nil), 400, "validation_failed")
	expectCode(t, e.do("GET", O+"/projects?priority=x", e.chen, nil), 400, "validation_failed")

	// Clear with 0 and with null.
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"priority": 0})).json(t, &up)
	if up.Priority != nil {
		t.Fatal("0 did not clear")
	}
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"priority": 4}))
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"priority": nil})).json(t, &up)
	if up.Priority != nil {
		t.Fatal("null did not clear")
	}
}

func TestProjectPriority_Validation(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "V", "priority": 2})
	path := O + "/projects/" + p.ID.String()
	for _, v := range []int{-1, 5, 99} {
		expectCode(t, e.do("PATCH", path, e.chen, map[string]any{"priority": v}), 400, "validation_failed")
		expectCode(t, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "N", "priority": v}), 400, "validation_failed")
	}
	// A value that is not an integer is a 400, never a silent 0.
	for name, v := range map[string]any{"string": "high", "fraction": 2.5, "bool": true} {
		t.Run(name, func(t *testing.T) {
			if r := e.do("PATCH", path, e.chen, map[string]any{"priority": v}); r.status != 400 {
				t.Fatalf("PATCH %v: %d", v, r.status)
			}
			if r := e.do("POST", O+"/projects", e.chen, map[string]any{"name": "N2", "priority": v}); r.status != 400 {
				t.Fatalf("POST %v: %d", v, r.status)
			}
		})
	}
	var got tracker.Project
	e.must(200, e.do("GET", path, e.chen, nil)).json(t, &got)
	if prioOf(got) != 2 || got.Version != p.Version {
		t.Fatalf("after refusals: %d v%d", prioOf(got), got.Version)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE projects SET priority = 0 WHERE id = $1`, p.ID); err == nil {
		t.Fatal("the CHECK took 0")
	}
}

func TestProjectPriority_CrossOrgAndTeamAccess(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hidden := f.orgPath("/projects/" + f.hidden["project"])
	expectCode(t, e.do("PATCH", hidden, f.outsider, map[string]any{"priority": 1}), http.StatusNotFound, "not_found")
	expectCode(t, e.do("PATCH", hidden, f.restricted, map[string]any{"priority": 1}), http.StatusNotFound, "not_found")
	if n := e.countRows(`SELECT count(*) FROM projects WHERE id = $1 AND priority IS NOT NULL`, f.hidden["project"]); n != 0 {
		t.Fatal("a refused PATCH set the priority")
	}
	var mine tracker.Project
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/projects"), f.restricted,
		map[string]any{"name": "Rita's P", "teams": []string{"ORB"}, "priority": 2})).json(t, &mine)
	if prioOf(mine) != 2 {
		t.Fatalf("restricted create priority %d", prioOf(mine))
	}
	// A filter does not find a hidden project for the restricted member.
	var lst page[tracker.Project]
	e.must(200, e.do("GET", f.orgPath("/projects?priority=0,1,2,3,4"), f.restricted, nil)).json(t, &lst)
	for _, p := range lst.Items {
		if p.ID.String() == f.hidden["project"] {
			t.Fatal("the filter found a hidden project")
		}
	}
	expectCode(t, e.do("GET", f.orgPath("/projects/"+mine.ID.String()), f.outsider, nil), http.StatusNotFound, "not_found")
}
