package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-273 (docs/internal/decisions-T145-sub-initiatives.md): sub-initiatives.

// chain makes n initiatives, each the child of the one before, and returns them root first.
func (e *env) initiativeChain(token string, n int) []tracker.Initiative {
	e.t.Helper()
	out := make([]tracker.Initiative, 0, n)
	for i := 0; i < n; i++ {
		body := map[string]any{"name": fmt.Sprintf("L%d", i+1)}
		if i > 0 {
			body["parentId"] = out[i-1].ID.String()
		}
		out = append(out, e.mkInitiative(token, body))
	}
	return out
}

func parentOf(in tracker.Initiative) string {
	if in.ParentID == nil {
		return "-"
	}
	return in.ParentID.String()
}

func TestInitiatives_TreeBasics(t *testing.T) {
	e := newEnv(t)
	root := e.mkInitiative(e.chen, map[string]any{"name": "Root"})
	if root.ParentID != nil || root.ChildCount != 0 {
		t.Fatalf("a new root: %+v", root)
	}
	kid := e.mkInitiative(e.chen, map[string]any{"name": "Kid", "parentId": root.ID.String()})
	if kid.ParentID == nil || *kid.ParentID != root.ID {
		t.Fatalf("the child names parent %s", parentOf(kid))
	}
	if got := e.getInitiative(e.claude, root.ID); got.ChildCount != 1 {
		t.Fatalf("child count %d, want 1", got.ChildCount)
	}
	// Move a root under another and back to a root; the change names "parent" only, with ids.
	other := e.mkInitiative(e.chen, map[string]any{"name": "Other"})
	moved := e.patchInitiative(e.chen, other.ID, map[string]any{"parentId": root.ID.String()})
	if moved.ParentID == nil || *moved.ParentID != root.ID || moved.Version != other.Version+1 {
		t.Fatalf("moved %+v", moved)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'initiative.updated' AND entity_id = $1 AND payload->'changes' = '["parent"]'::jsonb AND NOT (payload ? 'parentId')`, other.ID); n != 1 {
		t.Fatalf("the parent change event: %d row(s)", n)
	}
	// A repeat of the same parent writes nothing: same version, no event.
	before := e.countRows(`SELECT count(*) FROM events WHERE entity_id = $1`, other.ID)
	same := e.patchInitiative(e.chen, other.ID, map[string]any{"parentId": root.ID.String()})
	if same.Version != moved.Version || e.countRows(`SELECT count(*) FROM events WHERE entity_id = $1`, other.ID) != before {
		t.Fatalf("a repeat wrote: version %d, events %d", same.Version, before)
	}
	cleared := e.patchInitiative(e.chen, other.ID, map[string]any{"parentId": nil})
	if cleared.ParentID != nil || cleared.Version != moved.Version+1 {
		t.Fatalf("cleared %+v", cleared)
	}

	// Filters: ?parent=<id> is the direct children, ?parent=none the roots.
	if got := initiativeNames(e.listInitiativesQ(e.claude, "parent="+root.ID.String())); got != "Kid" {
		t.Fatalf("children of root: %q", got)
	}
	if got := initiativeNames(e.listInitiativesQ(e.claude, "parent=none")); got != "Other,Root" {
		t.Fatalf("roots: %q", got)
	}
	if got := e.listInitiativesQ(e.claude, "parent="+uuid.NewString()); len(got) != 0 {
		t.Fatalf("a made-up parent matched %s", initiativeNames(got))
	}
	expectCode(t, e.do("GET", O+"/initiatives?parent=nope", e.claude, nil), 400, "validation_failed")

	// Bad input: 400 for an unknown or malformed parent, never a write.
	expectCode(t, e.do("PATCH", O+"/initiatives/"+other.ID.String(), e.chen, map[string]any{"parentId": uuid.NewString()}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/initiatives/"+other.ID.String(), e.chen, map[string]any{"parentId": "nope"}), 400, "validation_failed")
	// Only an admin writes it (the route is admin scope); an agent token gets 403.
	expectCode(t, e.do("PATCH", O+"/initiatives/"+other.ID.String(), e.claude, map[string]any{"parentId": root.ID.String()}), 403, "insufficient_scope")
}

func TestInitiatives_TreeDepthAndLoops(t *testing.T) {
	e := newEnv(t)
	c := e.initiativeChain(e.chen, 5) // five levels is the limit
	// A sixth level is refused, on create and on a move.
	expectCode(t, e.do("POST", O+"/initiatives", e.chen, map[string]any{"name": "L6", "parentId": c[4].ID.String()}), 409, "conflict")
	lone := e.mkInitiative(e.chen, map[string]any{"name": "Lone"})
	expectCode(t, e.do("PATCH", O+"/initiatives/"+lone.ID.String(), e.chen, map[string]any{"parentId": c[4].ID.String()}), 409, "conflict")
	// The depth counts the WHOLE subtree under the moved initiative: a two-level subtree cannot go under level 4.
	sub := e.mkInitiative(e.chen, map[string]any{"name": "Sub"})
	e.mkInitiative(e.chen, map[string]any{"name": "SubKid", "parentId": sub.ID.String()})
	expectCode(t, e.do("PATCH", O+"/initiatives/"+sub.ID.String(), e.chen, map[string]any{"parentId": c[3].ID.String()}), 409, "conflict")
	e.patchInitiative(e.chen, sub.ID, map[string]any{"parentId": c[2].ID.String()}) // levels 4 and 5: fits
	// A loop is refused at any length: itself, a child, a grandchild, the leaf of a chain of five.
	expectCode(t, e.do("PATCH", O+"/initiatives/"+c[0].ID.String(), e.chen, map[string]any{"parentId": c[0].ID.String()}), 409, "conflict")
	expectCode(t, e.do("PATCH", O+"/initiatives/"+c[0].ID.String(), e.chen, map[string]any{"parentId": c[1].ID.String()}), 409, "conflict")
	expectCode(t, e.do("PATCH", O+"/initiatives/"+c[0].ID.String(), e.chen, map[string]any{"parentId": c[2].ID.String()}), 409, "conflict")
	expectCode(t, e.do("PATCH", O+"/initiatives/"+c[0].ID.String(), e.chen, map[string]any{"parentId": c[4].ID.String()}), 409, "conflict")
	if got := e.getInitiative(e.chen, c[0].ID); got.ParentID != nil || got.Version != c[0].Version {
		t.Fatalf("a refused move changed the root: %+v", got)
	}
	// The database refuses a self parent even without the service.
	if _, err := e.pool.Exec(t.Context(), `UPDATE initiatives SET parent_id = id WHERE id = $1`, lone.ID); err == nil {
		t.Fatal("the database accepted an initiative under itself")
	}
}

// Two moves that would close a loop together: the tree lock lets exactly one win.
func TestInitiatives_TreeConcurrentLoop(t *testing.T) {
	e := newEnv(t)
	for round := 0; round < 5; round++ {
		a := e.mkInitiative(e.chen, map[string]any{"name": fmt.Sprintf("A%d", round)})
		b := e.mkInitiative(e.chen, map[string]any{"name": fmt.Sprintf("B%d", round)})
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, pair := range [][2]uuid.UUID{{a.ID, b.ID}, {b.ID, a.ID}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = e.do("PATCH", O+"/initiatives/"+pair[0].String(), e.chen, map[string]any{"parentId": pair[1].String()}).status
			}()
		}
		wg.Wait()
		ok, bad := 0, 0
		for _, c := range codes {
			switch c {
			case http.StatusOK:
				ok++
			case http.StatusConflict:
				bad++
			}
		}
		if ok != 1 || bad != 1 {
			t.Fatalf("round %d: statuses %v, want one 200 and one 409", round, codes)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM initiatives x JOIN initiatives y ON y.id = x.parent_id AND x.id = y.parent_id`); n != 0 {
		t.Fatalf("%d loop(s) in the table", n)
	}
}

func TestInitiatives_TreeRollupAndProjects(t *testing.T) {
	e := newEnv(t)
	pRoot := e.createProject(e.chen, map[string]any{"name": "P root", "teams": []string{"ORB"}, "state": "started"})
	pKid := e.createProject(e.chen, map[string]any{"name": "P kid", "teams": []string{"ORB"}, "state": "completed"})
	pBoth := e.createProject(e.chen, map[string]any{"name": "P both", "teams": []string{"ORB"}, "state": "started"})
	pGone := e.createProject(e.chen, map[string]any{"name": "P archived kid", "teams": []string{"ORB"}, "state": "started"})
	e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "i1", "projectId": pKid.ID})
	e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "i2", "projectId": pBoth.ID})

	root := e.mkInitiative(e.chen, map[string]any{"name": "Root", "projectIds": []string{pRoot.ID.String(), pBoth.ID.String()}})
	kid := e.mkInitiative(e.chen, map[string]any{"name": "Kid", "parentId": root.ID.String(), "projectIds": []string{pKid.ID.String(), pBoth.ID.String()}})
	grand := e.mkInitiative(e.chen, map[string]any{"name": "Grand", "parentId": kid.ID.String()})
	gone := e.mkInitiative(e.chen, map[string]any{"name": "Gone", "parentId": root.ID.String(), "projectIds": []string{pGone.ID.String()}})
	e.patchInitiative(e.chen, gone.ID, map[string]any{"archived": true})
	_ = grand

	r := e.getInitiative(e.claude, root.ID)
	// P root, P kid and P both (linked twice, counted once); the archived child adds nothing.
	if r.Rollup.ProjectCount != 3 || r.Rollup.DirectProjectCount != 2 || r.Rollup.States.Started != 2 || r.Rollup.States.Completed != 1 {
		t.Fatalf("root rollup %+v", r.Rollup)
	}
	if r.Rollup.IssueCounts.Total != 2 {
		t.Fatalf("root issue counts %+v, want the two issues of the sub tree", r.Rollup.IssueCounts)
	}
	if r.ChildCount != 1 { // the archived child is not counted
		t.Fatalf("child count %d, want 1", r.ChildCount)
	}
	k := e.getInitiative(e.claude, kid.ID)
	if k.Rollup.ProjectCount != 2 || k.Rollup.DirectProjectCount != 2 || k.ChildCount != 1 {
		t.Fatalf("kid %+v", k.Rollup)
	}
	if g := e.getInitiative(e.claude, grand.ID); g.Rollup.ProjectCount != 0 {
		t.Fatalf("grand rollup %+v", g.Rollup)
	}
	// The list gives the same numbers as the read.
	for _, in := range e.listInitiativesQ(e.claude, "includeArchived=true&limit=50") {
		if in.ID == root.ID && in.Rollup != r.Rollup {
			t.Fatalf("list rollup %+v != %+v", in.Rollup, r.Rollup)
		}
	}

	names := func(path string) string {
		var pg page[tracker.Project]
		e.must(200, e.do("GET", O+path, e.claude, nil)).json(t, &pg)
		out := make([]string, len(pg.Items))
		for i, p := range pg.Items {
			out[i] = p.Name
		}
		return strings.Join(out, ",")
	}
	nested := "/initiatives/" + root.ID.String() + "/projects?limit=50"
	if got := names(nested); !sameSet(got, "P root,P kid,P both") {
		t.Fatalf("nested route: %q", got)
	}
	if got := names(nested + "&initiativeDirect=true"); !sameSet(got, "P root,P both") {
		t.Fatalf("nested route, direct: %q", got)
	}
	if got := names("/projects?limit=50&initiative=" + root.ID.String()); !sameSet(got, "P root,P kid,P both") {
		t.Fatalf("GET /projects?initiative=: %q", got)
	}
	if got := names("/projects?limit=50&initiative=" + root.ID.String() + "&initiativeDirect=true"); !sameSet(got, "P root,P both") {
		t.Fatalf("GET /projects?initiative=, direct: %q", got)
	}
	expectCode(t, e.do("GET", O+"/projects?initiativeDirect=maybe", e.claude, nil), 400, "validation_failed")
}

func sameSet(got, want string) bool {
	g, w := strings.Split(got, ","), strings.Split(want, ",")
	if len(g) != len(w) {
		return false
	}
	have := map[string]bool{}
	for _, x := range g {
		have[x] = true
	}
	for _, x := range w {
		if !have[x] {
			return false
		}
	}
	return true
}

// A delete keeps the children as roots, gives each a new version, and touches no project.
func TestInitiatives_TreeDelete(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P", "teams": []string{"ORB"}})
	root := e.mkInitiative(e.chen, map[string]any{"name": "Root"})
	kid := e.mkInitiative(e.chen, map[string]any{"name": "Kid", "parentId": root.ID.String(), "projectIds": []string{p.ID.String()}})
	grand := e.mkInitiative(e.chen, map[string]any{"name": "Grand", "parentId": kid.ID.String()})
	e.must(204, e.do("DELETE", O+"/initiatives/"+root.ID.String(), e.chen, nil))
	k := e.getInitiative(e.chen, kid.ID)
	if k.ParentID != nil || k.Version != kid.Version+1 || k.Rollup.ProjectCount != 1 {
		t.Fatalf("the child after the delete: %+v (parent %s)", k, parentOf(k))
	}
	if g := e.getInitiative(e.chen, grand.ID); g.ParentID == nil || *g.ParentID != kid.ID || g.Version != grand.Version {
		t.Fatalf("the grandchild changed: %+v", g)
	}
	if got := initiativeNames(e.listInitiativesQ(e.chen, "parent=none")); got != "Kid" {
		t.Fatalf("roots after the delete: %q", got)
	}
	// A delete of the middle one: the grandchild becomes a root too.
	e.must(204, e.do("DELETE", O+"/initiatives/"+kid.ID.String(), e.chen, nil))
	if g := e.getInitiative(e.chen, grand.ID); g.ParentID != nil || g.Version != grand.Version+1 {
		t.Fatalf("the grandchild after the second delete: %+v", g)
	}
}

func TestInitiatives_TreeCrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme"
	var theirs tracker.Initiative
	e.must(201, e.do("POST", A+"/initiatives", tok, map[string]any{"name": "Theirs"})).json(t, &theirs)
	mine := e.mkInitiative(tok, map[string]any{"name": "Mine"})
	// Another org's initiative as a parent: 400, in a create and in a PATCH; nothing is written.
	expectCode(t, e.do("POST", O+"/initiatives", tok, map[string]any{"name": "X", "parentId": theirs.ID.String()}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/initiatives/"+mine.ID.String(), tok, map[string]any{"parentId": theirs.ID.String()}), 400, "validation_failed")
	if got := e.getInitiative(tok, mine.ID); got.ParentID != nil || got.Version != mine.Version {
		t.Fatalf("a refused request changed the row: %+v", got)
	}
	// The composite foreign key refuses it even if the service did not.
	if _, err := e.pool.Exec(t.Context(), `UPDATE initiatives SET parent_id = $1 WHERE id = $2`, theirs.ID, mine.ID); err == nil {
		t.Fatal("the database accepted a parent of another org")
	}
	// ?parent= with another org's id matches nothing.
	if got := e.listInitiativesQ(tok, "parent="+theirs.ID.String()); len(got) != 0 {
		t.Fatalf("parent filter crossed orgs: %s", initiativeNames(got))
	}
}

// A restricted member sees no hidden sub-initiative: it adds nothing to a number, it is not counted as a child,
// a visible child of a hidden parent shows no parent, and a visible grandchild below a hidden child is
// not reached by the parent's rollup (T145 #5, #7).
func TestInitiatives_TreeRestrictedMember(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	open := f.inits.open
	kidProj := e.createProject(e.chen, map[string]any{"name": "Visible kid project", "teams": []string{"ORB"}})
	deepProj := e.createProject(e.chen, map[string]any{"name": "Visible deep project", "teams": []string{"ORB"}})
	hiddenKid := e.mkInitiative(e.chen, map[string]any{"name": "Hidden kid", "team": "HID", "parentId": open.String(), "projectIds": []string{kidProj.ID.String()}})
	deep := e.mkInitiative(e.chen, map[string]any{"name": "Deep kid", "parentId": hiddenKid.ID.String(), "projectIds": []string{deepProj.ID.String()}})
	shownKid := e.mkInitiative(e.chen, map[string]any{"name": "Shown kid", "parentId": open.String()})

	read := func(token string, id uuid.UUID) tracker.Initiative {
		var in tracker.Initiative
		e.must(200, e.do("GET", f.orgPath("/initiatives/"+id.String()), token, nil)).json(t, &in)
		return in
	}
	// The all-teams member sees the whole tree: open links the hidden and the shared project (2 visible to it),
	// plus the project of Hidden kid and of Deep kid.
	m := read(f.member, open)
	if m.Rollup.ProjectCount != 4 || m.ChildCount != 2 {
		t.Fatalf("all-teams member: rollup %+v children %d, want 4 projects and 2 children", m.Rollup, m.ChildCount)
	}
	// The restricted member: only the shared project; Hidden kid and what hangs under it are out; one child.
	r := read(f.restricted, open)
	if r.Rollup.ProjectCount != 1 || r.ChildCount != 1 {
		t.Fatalf("restricted member: rollup %+v children %d, want 1 project and 1 child", r.Rollup, r.ChildCount)
	}
	if d := read(f.restricted, deep.ID); d.ParentID != nil {
		t.Fatalf("Deep kid names its hidden parent %s", parentOf(d))
	}
	if d := read(f.member, deep.ID); d.ParentID == nil || *d.ParentID != hiddenKid.ID {
		t.Fatalf("the all-teams member does not see Deep kid's parent: %s", parentOf(d))
	}
	if s := read(f.restricted, shownKid.ID); s.ParentID == nil || *s.ParentID != open {
		t.Fatalf("Shown kid lost its visible parent: %s", parentOf(s))
	}
	// Filters: the children of open are the shown one only; ?parent=none holds Deep kid (its parent is hidden).
	var pg page[tracker.Initiative]
	e.must(200, e.do("GET", f.orgPath("/initiatives?limit=200&parent="+open.String()), f.restricted, nil)).json(t, &pg)
	if got := initiativeNames(pg.Items); got != "Shown kid" {
		t.Fatalf("children of open for the restricted member: %q", got)
	}
	pg = page[tracker.Initiative]{}
	e.must(200, e.do("GET", f.orgPath("/initiatives?limit=200&parent=none"), f.restricted, nil)).json(t, &pg)
	if got := initiativeNames(pg.Items); !strings.Contains(got, "Deep kid") || strings.Contains(got, "Hidden kid") || strings.Contains(got, "Shown kid") {
		t.Fatalf("roots for the restricted member: %q", got)
	}
	// The project list of open: no project of a hidden sub-initiative, no name of one.
	body := string(e.do("GET", f.orgPath("/initiatives/"+open.String()+"/projects?limit=50"), f.restricted, nil).body)
	if strings.Contains(body, "Visible kid project") || strings.Contains(body, "Visible deep project") || strings.Contains(body, "Hidden kid") {
		t.Fatalf("the project list reaches a hidden sub-initiative: %s", body)
	}
	// ?initiative= on GET /projects follows the same rule.
	body = string(e.do("GET", f.orgPath("/projects?limit=50&initiative="+open.String()), f.restricted, nil).body)
	if strings.Contains(body, "Visible kid project") || strings.Contains(body, "Visible deep project") {
		t.Fatalf("GET /projects?initiative= reaches a hidden sub-initiative: %s", body)
	}
	// A restricted member cannot move anything (admin scope, 403 first).
	expectCode(t, e.do("PATCH", f.orgPath("/initiatives/"+shownKid.ID.String()), f.restricted, map[string]any{"parentId": nil}), 403, "forbidden")
}
