package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"devops/internal/events"
	"devops/internal/tracker"
)

// LAUN-253 (decisions-T58-views.md): saved issue views.

const svPath = "/api/v1/orgs/orbit/views"

func svBody(name, scope string, cfg map[string]any) map[string]any {
	return map[string]any{"name": name, "scope": scope, "config": cfg}
}

func svCfg() map[string]any {
	return map[string]any{"version": 1, "filters": map[string]any{"state": []string{"Todo"}}, "layout": "board", "sort": "priority", "groupBy": "assignee"}
}

func (e *env) svCreate(token, name, scope string) tracker.SavedView {
	e.t.Helper()
	var v tracker.SavedView
	e.must(201, e.do("POST", svPath, token, svBody(name, scope, svCfg()))).json(e.t, &v)
	return v
}

func (e *env) svList(token string) []tracker.SavedView {
	e.t.Helper()
	var l tracker.SavedViewList
	e.must(200, e.do("GET", svPath, token, nil)).json(e.t, &l)
	return l.Items
}

func TestSavedViews_PersonalAndWorkspace(t *testing.T) {
	e := newEnv(t)
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{})

	// A personal view keeps the whole config, is owner-only and emits nothing.
	pv := e.svCreate(patTok, "Mine", "personal")
	if pv.Scope != "personal" || pv.Config.Layout != "board" || pv.Config.GroupBy != "assignee" || !pv.CanEdit {
		t.Fatalf("personal %+v", pv)
	}
	if n := e.eventCount("view.created"); n != 0 {
		t.Fatalf("personal view emitted %d events", n)
	}
	if l := e.svList(e.chen); len(l) != 0 {
		t.Fatalf("chen sees pat's personal view: %+v", l)
	}
	expectCode(t, e.do("GET", svPath+"/"+pv.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", svPath+"/"+pv.ID.String(), e.chen, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", svPath+"/"+pv.ID.String(), e.chen, nil), 404, "not_found")

	// A workspace view keeps filters only, every member reads it, an event is written.
	wv := e.svCreate(patTok, "Shared", "workspace")
	if wv.Config.Layout != "" || wv.Config.Sort != "" || wv.Config.GroupBy != "" || len(wv.Config.Filters) == 0 {
		t.Fatalf("workspace config keeps filters only: %+v", wv.Config)
	}
	if n := e.eventCount("view.created"); n != 1 {
		t.Fatalf("view.created = %d", n)
	}
	l := e.svList(e.chen)
	if len(l) != 1 || l[0].ID != wv.ID || !l[0].CanEdit { // chen is an org admin
		t.Fatalf("chen list %+v", l)
	}
	// A non-admin member who is not the owner may not edit; an org admin may.
	other := e.newHuman("sam", "sam@example.com", "member")
	samTok, _ := e.newToken(other.ID, tokenOpts{})
	if l := e.svList(samTok); len(l) != 1 || l[0].CanEdit {
		t.Fatalf("sam list %+v", l)
	}
	expectCode(t, e.do("PATCH", svPath+"/"+wv.ID.String(), samTok, map[string]any{"name": "x"}), 403, "forbidden")
	expectCode(t, e.do("DELETE", svPath+"/"+wv.ID.String(), samTok, nil), 403, "forbidden")
	var up tracker.SavedView
	e.must(200, e.do("PATCH", svPath+"/"+wv.ID.String(), e.chen, map[string]any{"name": "Renamed", "description": "d"})).json(t, &up)
	if up.Name != "Renamed" || up.Description != "d" || !up.CanEdit {
		t.Fatalf("admin patch %+v", up)
	}
	if n := e.eventCount("view.updated"); n != 1 {
		t.Fatalf("view.updated = %d", n)
	}
	// An admin cannot take a workspace view private (only the owner changes scope).
	expectCode(t, e.do("PATCH", svPath+"/"+wv.ID.String(), e.chen, map[string]any{"scope": "personal"}), 403, "forbidden")
	// The owner can; it leaves the feed as a delete and disappears for others.
	e.must(200, e.do("PATCH", svPath+"/"+wv.ID.String(), patTok, map[string]any{"scope": "personal"}))
	if n := e.eventCount("view.deleted"); n != 1 {
		t.Fatalf("view.deleted = %d", n)
	}
	if l := e.svList(e.chen); len(l) != 0 {
		t.Fatalf("still listed: %+v", l)
	}
	// Personal to workspace emits view.created; a delete of a workspace view emits view.deleted.
	e.must(200, e.do("PATCH", svPath+"/"+pv.ID.String(), patTok, map[string]any{"scope": "workspace"}))
	if n := e.eventCount("view.created"); n != 2 {
		t.Fatalf("view.created = %d", n)
	}
	e.must(204, e.do("DELETE", svPath+"/"+pv.ID.String(), e.chen, nil))
	if n := e.eventCount("view.deleted"); n != 2 {
		t.Fatalf("view.deleted = %d", n)
	}
	expectCode(t, e.do("GET", svPath+"/"+pv.ID.String(), patTok, nil), 404, "not_found")
}

func TestSavedViews_EventsHoldIdsOnly(t *testing.T) {
	e := newEnv(t)
	v := e.svCreate(e.chen, "Secret name", "workspace")
	var typ string
	var payload []byte
	var scope string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT type, payload, scope FROM events WHERE org_id = $1 AND type = 'view.created'`, e.orgID).Scan(&typ, &payload, &scope); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(payload, &m); err != nil {
		t.Fatal(err)
	}
	if len(m) != 1 || m["id"] != v.ID.String() || scope != events.ScopeKindOrg || strings.Contains(string(payload), "Secret") {
		t.Fatalf("payload %s scope %s", payload, scope)
	}
}

func TestSavedViews_Validation(t *testing.T) {
	e := newEnv(t)
	bad := []map[string]any{
		svBody("", "personal", svCfg()),
		svBody(strings.Repeat("n", 101), "personal", svCfg()),
		svBody("x", "team", svCfg()),
		svBody("x", "personal", map[string]any{"version": 2}),
		svBody("x", "personal", map[string]any{"version": 1, "layout": "grid"}),
		svBody("x", "personal", map[string]any{"version": 1, "sort": "name"}),
		svBody("x", "personal", map[string]any{"version": 1, "groupBy": "cycle"}),
		svBody("x", "personal", map[string]any{"version": 1, "filters": []string{"a"}}),
		svBody("nul\x00name", "personal", svCfg()),
		svBody("x", "personal", map[string]any{"version": 1, "filters": map[string]any{"q": "a\x00b"}}),
		{"name": "x", "description": "a\x00b", "config": svCfg()},
		svBody("x", "personal", map[string]any{"version": 1, "hiddenColumns": []string{"a,b"}}),
		svBody("x", "personal", map[string]any{"version": 1, "filters": map[string]any{"q": strings.Repeat("a", 33000)}}),
		{"name": "x"},
	}
	for i, b := range bad {
		r := e.do("POST", svPath, e.chen, b)
		if r.status != 400 {
			t.Errorf("case %d: status %d", i, r.status)
		}
	}
	// An unknown field is refused, a good view stores, a patch of a bad config fails.
	expectCode(t, e.do("POST", svPath, e.chen, map[string]any{"name": "x", "config": svCfg(), "extra": 1}), 400, "bad_request")
	v := e.svCreate(e.chen, "ok", "personal")
	expectCode(t, e.do("PATCH", svPath+"/"+v.ID.String(), e.chen, map[string]any{"config": map[string]any{"version": 9}}), 400, "validation_failed")
	expectCode(t, e.do("GET", svPath+"/not-a-uuid", e.chen, nil), 404, "not_found")
}

func TestSavedViews_AgentsRefused(t *testing.T) {
	e := newEnv(t)
	v := e.svCreate(e.chen, "x", "workspace")
	expectCode(t, e.do("GET", svPath, e.claude, nil), 403, "forbidden")
	expectCode(t, e.do("GET", svPath+"/"+v.ID.String(), e.claude, nil), 403, "forbidden")
	expectCode(t, e.do("POST", svPath, e.claude, svBody("y", "personal", svCfg())), 403, "forbidden")
	expectCode(t, e.do("PATCH", svPath+"/"+v.ID.String(), e.claude, map[string]any{"name": "z"}), 403, "forbidden")
	expectCode(t, e.do("DELETE", svPath+"/"+v.ID.String(), e.claude, nil), 403, "forbidden")
}

func TestSavedViews_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	v := e.svCreate(tok, "orbit view", "workspace")
	A := "/api/v1/orgs/acme/views"
	// Another org's view is 404 in a path, and absent from the other org's list.
	expectCode(t, e.do("GET", A+"/"+v.ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", A+"/"+v.ID.String(), tok, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", A+"/"+v.ID.String(), tok, nil), 404, "not_found")
	var l tracker.SavedViewList
	e.must(200, e.do("GET", A, tok, nil)).json(t, &l)
	if len(l.Items) != 0 {
		t.Fatalf("acme list %+v", l.Items)
	}
	// The row-level backstop: the owner must be a member of the view's org.
	other := e.newHuman("lone", "lone@example.com", "member")
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO saved_views (org_id, owner_id, name) VALUES ($1, $2, 'x')`, acmeID, other.ID); err == nil {
		t.Fatal("the database accepted a view owned by a non-member")
	}
	// No body of this resource names another org's row: scope and config are plain values.
}

func TestSavedViews_CapAndCascade(t *testing.T) {
	e := newEnv(t)
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{})
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO saved_views (org_id, owner_id, name) SELECT $1, $2, 'v' || g FROM generate_series(1, 200) g`, e.orgID, pat.ID); err != nil {
		t.Fatal(err)
	}
	expectCode(t, e.do("POST", svPath, patTok, svBody("one more", "personal", svCfg())), 400, "validation_failed")
	// A member who leaves the org takes their views.
	if _, err := e.pool.Exec(context.Background(), `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.orgID, pat.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.countRows(`SELECT count(*) FROM saved_views`); n != 0 {
		t.Fatalf("views left: %d", n)
	}
}

// A view whose filter names a hidden team shows no hidden issue: the filters
// run as the viewer through the ordinary issue list (T20).
func TestSavedViews_HiddenTeamFilter(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hidKey := f.hidden["team"]
	var v tracker.SavedView
	e.must(201, e.do("POST", f.orgPath("/views"), e.chen, map[string]any{"name": "hidden team", "scope": "workspace",
		"config": map[string]any{"version": 1, "filters": map[string]any{"team": hidKey}}})).json(t, &v)
	// The restricted member reads the view (it names no issue) ...
	e.must(200, e.do("GET", f.orgPath("/views/"+v.ID.String()), f.restricted, nil))
	// ... and the re-run of its filter as that member shows nothing of the hidden team.
	// T20 #17: a hidden team in a filter is answered as an unknown team, which the issue list
	// answers with 200 and no rows. Pinned, so a change of that rule shows here.
	var hiddenRun page[tracker.Issue]
	e.must(200, e.do("GET", f.orgPath("/issues?team="+hidKey), f.restricted, nil)).json(t, &hiddenRun)
	if len(hiddenRun.Items) != 0 {
		t.Fatalf("the hidden team filter shows %d issues", len(hiddenRun.Items))
	}
	all := e.do("GET", f.orgPath("/issues?limit=250"), f.restricted, nil)
	e.must(200, all)
	for _, m := range f.marks {
		if strings.Contains(string(all.body), m) {
			t.Fatalf("a hidden mark %q is in the restricted list", m)
		}
	}
	// The event of the workspace view is for every member and carries no issue.
	found := false
	for _, row := range f.eventRows() {
		if row.typ == events.ViewCreated {
			found = true
			if row.scope != events.ScopeKindOrg || !row.visibleTo(f.orbID) {
				t.Fatalf("view.created scope %s", row.scope)
			}
		}
	}
	if !found {
		t.Fatal("no view.created event")
	}
}

// Test B samples (decisions-T20 #18) of the saved view routes. A view holds no
// issue and no team, so nothing of team B can appear. The one thing a restricted
// member must not learn is another member's personal view: it answers as a made-up id.
func init() {
	otherPersonalView := func(f *teamFixture) string {
		var id string
		if err := f.e.pool.QueryRow(context.Background(),
			`INSERT INTO saved_views (org_id, owner_id, name) VALUES ($1, $2, 'chen private') RETURNING id::text`,
			f.e.orgID, f.e.user("chen").ID).Scan(&id); err != nil {
			f.e.t.Fatal(err)
		}
		return id
	}
	const made = "01a00000-0000-7000-8000-0000000000ee"
	byPath := func(method string, body any) func(f *teamFixture) teamSample {
		return func(f *teamFixture) teamSample {
			id := otherPersonalView(f)
			return teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/views/" + id), MissingPath: f.orgPath("/views/" + made),
				Body: body, MissingBody: body, HiddenRef: id, Made: made}
		}
	}
	for k, v := range map[string]func(f *teamFixture) teamSample{
		"GET /views": func(f *teamFixture) teamSample { return teamSample{Method: "GET", Path: f.orgPath("/views")} },
		// The body is refused the same way whatever it names: a view body names no other row.
		"POST /views": func(f *teamFixture) teamSample {
			// A valid config: the one refusal is the empty name, so both answers are the same 400.
			bad := map[string]any{"name": "", "config": svCfg()}
			return teamSample{Kind: ruleBody, Method: "POST", Path: f.orgPath("/views"), MissingPath: f.orgPath("/views"), Body: bad, MissingBody: bad}
		},
		"GET /views/{view}":    byPath("GET", nil),
		"PATCH /views/{view}":  byPath("PATCH", map[string]any{"name": "x"}),
		"DELETE /views/{view}": byPath("DELETE", nil),
	} {
		if _, dup := teamRuleSamples[k]; dup {
			panic("sample " + k + " is in teamRuleSamples twice")
		}
		teamRuleSamples[k] = v
	}
}

// PATCH with an empty scope is a 400, not a silent "personal"; POST keeps the default.
func TestSavedViews_EmptyScope(t *testing.T) {
	e := newEnv(t)
	v := e.svCreate(e.chen, "shared", "workspace")
	expectCode(t, e.do("PATCH", svPath+"/"+v.ID.String(), e.chen, map[string]any{"scope": ""}), 400, "validation_failed")
	var got tracker.SavedView
	e.must(200, e.do("GET", svPath+"/"+v.ID.String(), e.chen, nil)).json(t, &got)
	if got.Scope != "workspace" {
		t.Fatalf("scope changed to %q", got.Scope)
	}
	var made tracker.SavedView
	e.must(201, e.do("POST", svPath, e.chen, map[string]any{"name": "d", "config": svCfg()})).json(t, &made)
	if made.Scope != "personal" {
		t.Fatalf("POST default scope %q", made.Scope)
	}
}

// The size check is on the jsonb text form, which is longer than the compact JSON: a
// config near the limit is a 400, never a 500, and one well inside it stores.
func TestSavedViews_ConfigSizeNearLimit(t *testing.T) {
	e := newEnv(t)
	big := func(n int) map[string]any {
		return svBody("big", "personal", map[string]any{"version": 1, "filters": map[string]any{"q": strings.Repeat("a", n)}})
	}
	e.must(201, e.do("POST", svPath, e.chen, big(30000)))
	expectCode(t, e.do("POST", svPath, e.chen, big(33000)), 400, "validation_failed")
	// Many small keys: compact JSON under 32 KiB, jsonb text over it.
	filters := map[string]any{}
	for i := 0; i < 2500; i++ {
		filters[fmt.Sprintf("k%04d", i)] = 1
	}
	r := e.do("POST", svPath, e.chen, svBody("many", "personal", map[string]any{"version": 1, "filters": filters}))
	if r.status != 400 && r.status != 201 {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if r.status == 201 {
		var n int
		if err := e.pool.QueryRow(context.Background(), `SELECT max(octet_length(config::text)) FROM saved_views`).Scan(&n); err != nil || n > 32768 {
			t.Fatalf("stored %d bytes: %v", n, err)
		}
	}
	for n := 31000; n < 32800; n += 100 { // none may be a 500
		filters := map[string]any{"q": strings.Repeat("a", 10)}
		for i := 0; i < (n-200)/12; i++ {
			filters[fmt.Sprintf("k%04d", i)] = 1
		}
		if r := e.do("POST", svPath, e.chen, svBody("edge", "personal", map[string]any{"version": 1, "filters": filters})); r.status != 201 && r.status != 400 {
			t.Fatalf("n=%d: status %d: %s", n, r.status, r.body)
		}
	}
}

// An admin's rename racing the owner's "make personal" must not write the scope back:
// the row is locked, so the final state is consistent and the events match it.
func TestSavedViews_ConcurrentRenameAndScopeChange(t *testing.T) {
	e := newEnv(t)
	pat := e.newHuman("pat", "pat@example.com", "member")
	patTok, _ := e.newToken(pat.ID, tokenOpts{})
	for round := 0; round < 12; round++ {
		v := e.svCreate(patTok, fmt.Sprintf("race %d", round), "workspace")
		var wg sync.WaitGroup
		wg.Add(2)
		var renameStatus, scopeStatus int
		go func() {
			defer wg.Done()
			renameStatus = e.do("PATCH", svPath+"/"+v.ID.String(), e.chen, map[string]any{"name": "renamed"}).status
		}()
		go func() {
			defer wg.Done()
			scopeStatus = e.do("PATCH", svPath+"/"+v.ID.String(), patTok, map[string]any{"scope": "personal"}).status
		}()
		wg.Wait()
		if scopeStatus != 200 || (renameStatus != 200 && renameStatus != 404) {
			t.Fatalf("round %d: rename %d scope %d", round, renameStatus, scopeStatus)
		}
		var scope, name string
		if err := e.pool.QueryRow(context.Background(), `SELECT scope, name FROM saved_views WHERE id = $1`, v.ID).Scan(&scope, &name); err != nil {
			t.Fatal(err)
		}
		if scope != "personal" {
			t.Fatalf("round %d: the scope change was undone: %s", round, scope)
		}
		if renameStatus == 200 && name != "renamed" {
			t.Fatalf("round %d: the rename won but the name is %q", round, name)
		}
		counts := map[string]int{}
		rows, err := e.pool.Query(context.Background(), `SELECT type FROM events WHERE org_id = $1 AND payload->>'id' = $2`, e.orgID, v.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var typ string
			if err := rows.Scan(&typ); err != nil {
				t.Fatal(err)
			}
			counts[typ]++
		}
		rows.Close()
		// created, then at most one update (only if the rename went first), then deleted (left the workspace).
		if counts["view.created"] != 1 || counts["view.deleted"] != 1 || counts["view.updated"] > 1 || (renameStatus == 404 && counts["view.updated"] != 0) {
			t.Fatalf("round %d: rename %d events %v", round, renameStatus, counts)
		}
	}
}

// LAUN-365: a personal view holds the display options; a workspace view drops them; a bad value is 400.
func TestSavedViews_Display(t *testing.T) {
	e := newEnv(t)
	cfg := svCfg()
	cfg["display"] = map[string]any{"group": "cycle", "order": "status", "rowProps": []string{"id", "estimate"}}
	var v tracker.SavedView
	e.must(201, e.do("POST", svPath, e.chen, svBody("d", "personal", cfg))).json(t, &v)
	if !strings.Contains(string(v.Config.Display), `"cycle"`) {
		t.Fatalf("display lost: %s", v.Config.Display)
	}
	var w tracker.SavedView
	e.must(201, e.do("POST", svPath, e.chen, svBody("w", "workspace", cfg))).json(t, &w)
	if len(w.Config.Display) != 0 {
		t.Fatalf("workspace view kept display: %s", w.Config.Display)
	}
	// All defaults is not stored.
	cfg["display"] = map[string]any{"order": "default"}
	var z tracker.SavedView
	e.must(201, e.do("POST", svPath, e.chen, svBody("z", "personal", cfg))).json(t, &z)
	if len(z.Config.Display) != 0 {
		t.Fatalf("default display stored: %s", z.Config.Display)
	}
	for _, d := range []any{map[string]any{"group": "label"}, map[string]any{"x": 1}, []int{1}, "s"} {
		cfg["display"] = d
		expectCode(t, e.do("POST", svPath, e.chen, svBody("b", "personal", cfg)), 400, "validation_failed")
	}
}
