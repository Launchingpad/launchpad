package api

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-252 (decisions-T53-favorites.md): a member's favourite projects and teams.

func favPath(rest string) string { return O + "/me/favorites" + rest }

func (e *env) favorites(t *testing.T, token string) tracker.FavoriteList {
	t.Helper()
	var out tracker.FavoriteList
	e.must(200, e.do("GET", favPath(""), token, nil)).json(t, &out)
	return out
}

func favNames(l tracker.FavoriteList) []string {
	out := []string{}
	for _, f := range l.Items {
		out = append(out, f.Name)
	}
	return out
}

func TestFavorites_AddListOrderDelete(t *testing.T) {
	e := newEnv(t)
	a := e.createProject(e.chen, map[string]any{"name": "Alpha", "emoji": "\U0001F680"})
	b := e.createProject(e.chen, map[string]any{"name": "Beta"})
	if l := e.favorites(t, e.chen); l.Limit != 50 || l.Items == nil || len(l.Items) != 0 {
		t.Fatalf("empty list: %+v", l)
	}
	var fa, fb, ft tracker.Favorite
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": a.ID})).json(t, &fa)
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": b.ID})).json(t, &fb)
	var team tracker.Team
	e.must(200, e.do("GET", O+"/teams/ORB", e.chen, nil)).json(t, &team)
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "team", "targetId": team.ID})).json(t, &ft)
	if fa.Kind != "project" || fa.Name != "Alpha" || fa.Emoji == nil || fa.Key != nil || fa.TargetID != a.ID {
		t.Fatalf("project favourite: %+v", fa)
	}
	if ft.Kind != "team" || ft.Key == nil || *ft.Key != "ORB" || ft.Emoji != nil {
		t.Fatalf("team favourite: %+v", ft)
	}
	// A repeat is a 200 with the same row and no new one.
	var again tracker.Favorite
	e.must(200, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": a.ID})).json(t, &again)
	if again.ID != fa.ID || e.countRows(`SELECT count(*) FROM favorites`) != 3 {
		t.Fatalf("repeat: %+v", again)
	}
	if got := favNames(e.favorites(t, e.chen)); fmt.Sprint(got) != fmt.Sprint([]string{"Alpha", "Beta", team.Name}) {
		t.Fatalf("order of adding: %v", got)
	}

	// Reorder: the listed first; a partial list keeps the rest after it.
	var l tracker.FavoriteList
	e.must(200, e.do("PUT", favPath("/order"), e.chen, map[string]any{"ids": []uuid.UUID{ft.ID, fb.ID, fa.ID}})).json(t, &l)
	if got := favNames(l); fmt.Sprint(got) != fmt.Sprint([]string{team.Name, "Beta", "Alpha"}) {
		t.Fatalf("after order: %v", got)
	}
	e.must(200, e.do("PUT", favPath("/order"), e.chen, map[string]any{"ids": []uuid.UUID{fa.ID}})).json(t, &l)
	if got := favNames(l); fmt.Sprint(got) != fmt.Sprint([]string{"Alpha", team.Name, "Beta"}) {
		t.Fatalf("after partial order: %v", got)
	}
	// A repeat id, an unknown id: 400.
	expectCode(t, e.do("PUT", favPath("/order"), e.chen, map[string]any{"ids": []uuid.UUID{fa.ID, fa.ID}}), 400, "validation_failed")
	expectCode(t, e.do("PUT", favPath("/order"), e.chen, map[string]any{"ids": []uuid.UUID{uuid.New()}}), 400, "validation_failed")
	// A new favourite goes last.
	c := e.createProject(e.chen, map[string]any{"name": "Gamma"})
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": c.ID}))
	if got := favNames(e.favorites(t, e.chen)); got[len(got)-1] != "Gamma" {
		t.Fatalf("new favourite is last: %v", got)
	}

	// Delete: 204; the target stays; a second delete is 404.
	e.must(204, e.do("DELETE", favPath("/"+fb.ID.String()), e.chen, nil))
	expectCode(t, e.do("DELETE", favPath("/"+fb.ID.String()), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", favPath("/not-a-uuid"), e.chen, nil), 404, "not_found")
	e.must(200, e.do("GET", O+"/projects/"+b.ID.String(), e.chen, nil))
	// Deleting the project removes its favourite.
	e.must(204, e.do("DELETE", O+"/projects/"+a.ID.String(), e.chen, nil))
	if got := favNames(e.favorites(t, e.chen)); fmt.Sprint(got) != fmt.Sprint([]string{team.Name, "Gamma"}) {
		t.Fatalf("after project delete: %v", got)
	}

	// Bad input.
	expectCode(t, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "issue", "targetId": a.ID}), 400, "validation_failed")
	expectCode(t, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project"}), 400, "validation_failed")
	expectCode(t, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": uuid.New()}), 400, "validation_failed")
	expectCode(t, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "team", "targetId": a.ID}), 400, "validation_failed")

	// No route emits an event.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'favorite%'`); n != 0 {
		t.Fatalf("favourites emitted %d events", n)
	}
}

func TestFavorites_AgentsRefused(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	var fav tracker.Favorite
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": p.ID})).json(t, &fav)
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"GET", favPath(""), nil},
		{"POST", favPath(""), map[string]any{"kind": "project", "targetId": p.ID}},
		{"PUT", favPath("/order"), map[string]any{"ids": []uuid.UUID{fav.ID}}},
		{"DELETE", favPath("/" + fav.ID.String()), nil},
	} {
		expectCode(t, e.do(c.method, c.path, e.claude, c.body), 403, "forbidden")
	}
	if n := e.countRows(`SELECT count(*) FROM favorites`); n != 1 {
		t.Fatalf("rows %d", n)
	}
}

func TestFavorites_Cap(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	var first uuid.UUID
	for i := 0; i < tracker.MaxFavorites+1; i++ {
		p := e.createProject(e.chen, map[string]any{"name": fmt.Sprintf("P%d", i)})
		if i == 0 {
			first = p.ID
		}
		res := e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": p.ID})
		if i < tracker.MaxFavorites {
			e.must(201, res)
			continue
		}
		expectCode(t, res, 409, "conflict")
	}
	if n := e.countRows(`SELECT count(*) FROM favorites WHERE user_id = $1`, chen.ID); n != tracker.MaxFavorites {
		t.Fatalf("rows %d", n)
	}
	// A repeat at the cap is still a 200.
	e.must(200, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": first}))
}

func TestFavorites_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	op := e.createProject(tok, map[string]any{"name": "orbit plan"})
	A := "/api/v1/orgs/acme"
	var ap tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "acme plan"})).json(t, &ap)
	var orbit tracker.Team
	e.must(200, e.do("GET", O+"/teams/ORB", tok, nil)).json(t, &orbit)

	// Another org's project and team are the 400 of a made-up one.
	expectCode(t, e.do("POST", A+"/me/favorites", tok, map[string]any{"kind": "project", "targetId": op.ID}), 400, "validation_failed")
	expectCode(t, e.do("POST", A+"/me/favorites", tok, map[string]any{"kind": "team", "targetId": orbit.ID}), 400, "validation_failed")
	// Same user, two orgs: each org has its own list.
	var f1 tracker.Favorite
	e.must(201, e.do("POST", favPath(""), tok, map[string]any{"kind": "project", "targetId": op.ID})).json(t, &f1)
	e.must(201, e.do("POST", A+"/me/favorites", tok, map[string]any{"kind": "project", "targetId": ap.ID}))
	var l tracker.FavoriteList
	e.must(200, e.do("GET", A+"/me/favorites", tok, nil)).json(t, &l)
	if len(l.Items) != 1 || l.Items[0].Name != "acme plan" {
		t.Fatalf("acme list: %+v", l)
	}
	// An orbit favourite id under acme's path is 404, and stays.
	expectCode(t, e.do("DELETE", A+"/me/favorites/"+f1.ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("PUT", A+"/me/favorites/order", tok, map[string]any{"ids": []uuid.UUID{f1.ID}}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM favorites`); n != 2 {
		t.Fatalf("rows %d", n)
	}
	// The row-level backstop: the composite FK refuses a target of another org.
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO favorites (org_id, user_id, kind, project_id) VALUES ($1, $2, 'project', $3)`, acmeID, chen.ID, op.ID); err == nil {
		t.Fatal("the database accepted a favourite of another org's project")
	}
}

// A favourite of a project or team the member can no longer see is left out of
// the list, names nothing, and returns with the access (T20).
func TestFavorites_HiddenTargets(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hidProject := f.hidden["project"]
	// The restricted member cannot favourite the hidden project or team.
	expectCode(t, e.do("POST", f.orgPath("/me/favorites"), f.restricted, map[string]any{"kind": "project", "targetId": hidProject}), 400, "validation_failed")
	expectCode(t, e.do("POST", f.orgPath("/me/favorites"), f.restricted, map[string]any{"kind": "team", "targetId": f.hidID}), 400, "validation_failed")
	// A visible team can be favourited.
	e.must(201, e.do("POST", f.orgPath("/me/favorites"), f.restricted, map[string]any{"kind": "team", "targetId": f.orbID}))

	// Rows that exist from before the access was lost.
	e.exec(`INSERT INTO favorites (org_id, user_id, kind, project_id, position) VALUES ($1, $2, 'project', $3, 5)`, e.orgID, f.restrictedID, hidProject)
	e.exec(`INSERT INTO favorites (org_id, user_id, kind, team_id, position) VALUES ($1, $2, 'team', $3, 6)`, e.orgID, f.restrictedID, f.hidID)
	res := e.do("GET", f.orgPath("/me/favorites"), f.restricted, nil)
	var l tracker.FavoriteList
	e.must(200, res).json(t, &l)
	if len(l.Items) != 1 || l.Items[0].Kind != "team" {
		t.Fatalf("restricted list: %s", res.body)
	}
	for _, m := range f.marks {
		if bytes.Contains(res.body, []byte(m)) {
			t.Fatalf("the list holds %q of the hidden team: %s", m, res.body)
		}
	}
	// An order request keeps the hidden rows after the listed ones, and the
	// cap and the order never name them.
	e.must(200, e.do("PUT", f.orgPath("/me/favorites/order"), f.restricted, map[string]any{"ids": []uuid.UUID{l.Items[0].ID}}))
	if n := e.countRows(`SELECT count(*) FROM favorites WHERE user_id = $1`, f.restrictedID); n != 3 {
		t.Fatalf("rows %d", n)
	}
	// An admin sees all of them for their own list; the member with access to
	// everything sees the hidden project once they favourite it.
	e.must(201, e.do("POST", f.orgPath("/me/favorites"), f.member, map[string]any{"kind": "project", "targetId": hidProject}))
	var ml tracker.FavoriteList
	e.must(200, e.do("GET", f.orgPath("/me/favorites"), f.member, nil)).json(t, &ml)
	if len(ml.Items) != 1 || ml.Items[0].Name != "Hidden plan" {
		t.Fatalf("member list: %+v", ml)
	}
	// Access loss deletes nothing: the restricted member keeps the hidden rows.
	if n := e.countRows(`SELECT count(*) FROM favorites WHERE user_id = $1 AND (project_id IS NOT NULL OR team_id = $2)`, f.restrictedID, f.hidID); n != 2 {
		t.Fatalf("hidden rows %d", n)
	}
	// Another member's favourite is 404.
	var mine tracker.Favorite
	e.must(200, e.do("POST", f.orgPath("/me/favorites"), f.member, map[string]any{"kind": "project", "targetId": hidProject})).json(t, &mine)
	expectCode(t, e.do("DELETE", f.orgPath("/me/favorites/"+mine.ID.String()), f.restricted, nil), 404, "not_found")
	// The other org's admin: 404 on the path of this org (not a member).
	if res := e.do("GET", f.orgPath("/me/favorites"), f.outsider, nil); res.status != http.StatusNotFound {
		t.Fatalf("outsider: %d %s", res.status, res.body)
	}
}

// Two POSTs at 49 favorites race for the last place: exactly one wins, the cap holds, positions stay unique.
func TestFavorites_CapRace(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	ids := make([]uuid.UUID, 0, tracker.MaxFavorites+1)
	for i := 0; i < tracker.MaxFavorites+1; i++ {
		p := e.createProject(e.chen, map[string]any{"name": fmt.Sprintf("R%d", i)})
		ids = append(ids, p.ID)
		if i < tracker.MaxFavorites-1 {
			e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": p.ID}))
		}
	}
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": ids[tracker.MaxFavorites-1+i]}).status
		}()
	}
	wg.Wait()
	slices.Sort(statuses)
	if statuses[0] != 201 || statuses[1] != 409 {
		t.Fatalf("statuses %v, want one 201 and one 409", statuses)
	}
	if n := e.countRows(`SELECT count(*) FROM favorites WHERE user_id = $1`, chen.ID); n != tracker.MaxFavorites {
		t.Fatalf("rows %d, want %d", n, tracker.MaxFavorites)
	}
	if n := e.countRows(`SELECT count(DISTINCT position) FROM favorites WHERE user_id = $1`, chen.ID); n != tracker.MaxFavorites {
		t.Fatalf("distinct positions %d, want %d", n, tracker.MaxFavorites)
	}
}

// Deleting a project or a team removes its favorites, for every member.
func TestFavorites_DeleteCascades(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Doomed"})
	var team tracker.Team
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "DOO", "name": "Doomed team"})).json(t, &team)
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "project", "targetId": p.ID}))
	e.must(201, e.do("POST", favPath(""), e.chen, map[string]any{"kind": "team", "targetId": team.ID}))
	if n := e.countRows(`SELECT count(*) FROM favorites`); n != 2 {
		t.Fatalf("rows %d", n)
	}
	e.must(204, e.do("DELETE", O+"/projects/"+p.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM favorites WHERE project_id IS NOT NULL`); n != 0 {
		t.Fatalf("project favorites left: %d", n)
	}
	e.must(204, e.do("DELETE", O+"/teams/DOO", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM favorites`); n != 0 {
		t.Fatalf("favorites left: %d", n)
	}
	if l := e.favorites(t, e.chen); len(l.Items) != 0 {
		t.Fatalf("list %+v", l)
	}
}
