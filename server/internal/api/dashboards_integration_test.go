package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"devops/internal/tracker"
)

// LAUN-305 (decisions-T120-dashboards.md): dashboards.

func dashDo[T any](f *teamFixture, status int, method, path, token string, body any) T {
	f.e.t.Helper()
	var out T
	f.e.must(status, f.e.do(method, f.orgPath(path), token, body)).json(f.e.t, &out)
	return out
}

func TestDashboards_VisibilityAndHiddenTeam(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()

	// A hidden or unknown team is the same 400 for the restricted member.
	expectCode(t, e.do("POST", f.orgPath("/dashboards"), f.restricted, map[string]any{"name": "x", "scope": "team", "team": "HID"}), 400, "validation_failed")
	expectCode(t, e.do("POST", f.orgPath("/dashboards"), f.restricted, map[string]any{"name": "x", "scope": "team", "team": "ZZZ"}), 400, "validation_failed")
	expectCode(t, e.do("POST", f.orgPath("/dashboards"), f.restricted, map[string]any{"name": "x", "scope": "org", "team": "ORB"}), 400, "validation_failed")

	// The admin makes a dashboard in the hidden team and one in ORB.
	hid := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", e.chen, map[string]any{"name": "Hidden board", "scope": "team", "team": "HID"})
	orb := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", e.chen, map[string]any{"name": "Orb board", "scope": "team", "team": "ORB"})
	if hid.Team == nil || *hid.Team != "HID" || hid.TeamID == nil {
		t.Fatalf("team %+v", hid)
	}
	list := dashDo[tracker.DashboardList](f, 200, "GET", "/dashboards", f.restricted, nil)
	if len(list.Items) != 1 || list.Items[0].ID != orb.ID {
		t.Fatalf("restricted list %+v", list.Items)
	}
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{{"GET", "", nil}, {"PATCH", "", map[string]any{"name": "n"}}, {"DELETE", "", nil},
		{"POST", "/widgets", map[string]any{"kind": "chart", "title": "t"}}} {
		expectCode(t, e.do(c.method, f.orgPath("/dashboards/"+hid.ID.String()+c.path), f.restricted, c.body), 404, "not_found")
	}
	e.must(200, e.do("GET", f.orgPath("/dashboards/"+orb.ID.String()), f.restricted, nil))
	if l := dashDo[tracker.DashboardList](f, 200, "GET", "/dashboards", f.member, nil); len(l.Items) != 2 {
		t.Fatalf("all-teams member list %+v", l.Items)
	}
	// A restricted member who is not an admin cannot edit another's dashboard.
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+orb.ID.String()), f.restricted, map[string]any{"name": "x"}), 403, "forbidden")

	// Cross-org: another org's admin gets 404 on every route.
	for _, c := range []struct {
		method, path string
		body         map[string]any
	}{{"GET", "", nil}, {"PATCH", "", map[string]any{"name": "n"}}, {"DELETE", "", nil},
		{"POST", "/widgets", map[string]any{"kind": "chart", "title": "t"}}} {
		expectCode(t, e.do(c.method, f.orgPath("/dashboards/"+orb.ID.String()+c.path), f.outsider, c.body), 404, "not_found")
	}
	expectCode(t, e.do("GET", f.orgPath("/dashboards"), f.outsider, nil), 404, "not_found")

	// Events: ids only, team scope for a team dashboard.
	var payload []byte
	var scope string
	var teams []string
	if err := e.pool.QueryRow(ctx, `SELECT payload, scope, team_ids::text[] FROM events WHERE type = 'dashboard.created' AND entity_id = $1`,
		hid.ID).Scan(&payload, &scope, &teams); err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	_ = json.Unmarshal(payload, &m)
	if len(m) != 1 || scope != "any" || len(teams) != 1 || teams[0] != f.hidID.String() || strings.Contains(string(payload), "Hidden board") {
		t.Fatalf("event %s %s %v", payload, scope, teams)
	}

	// A dashboard stores queries only: no issue text anywhere in its rows.
	dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards/"+hid.ID.String()+"/widgets", e.chen,
		map[string]any{"kind": "chart", "title": "By state", "query": "slice=state"})
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM dashboards d JOIN dashboard_widgets w ON w.dashboard_id = d.id
		WHERE d::text ILIKE '%hidden issue%' OR w::text ILIKE '%hidden issue%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("issue text stored: %d %v", n, err)
	}
}

func TestDashboards_PersonalOrgAndOwner(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	pd := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", f.member, map[string]any{"name": "Mine"})
	if pd.Scope != "personal" || !pd.CanEdit {
		t.Fatalf("personal %+v", pd)
	}
	if n := e.eventCount("dashboard.created"); n != 0 {
		t.Fatalf("personal emitted %d", n)
	}
	// Not even an org admin reads another member's personal dashboard.
	expectCode(t, e.do("GET", f.orgPath("/dashboards/"+pd.ID.String()), e.chen, nil), 404, "not_found")
	if l := dashDo[tracker.DashboardList](f, 200, "GET", "/dashboards", e.chen, nil); len(l.Items) != 0 {
		t.Fatalf("admin sees %+v", l.Items)
	}
	// Org scope refuses a filter that names a team-owned row (and so do its widgets).
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+pd.ID.String()), f.member, map[string]any{"scope": "org", "filters": "team=HID"}), 400, "validation_failed")
	expectCode(t, e.do("POST", f.orgPath("/dashboards"), f.member, map[string]any{"name": "o", "scope": "org", "filters": "project=x"}), 400, "validation_failed")
	e.must(201, e.do("POST", f.orgPath("/dashboards/"+pd.ID.String()+"/widgets"), f.member, map[string]any{"kind": "chart", "title": "t", "query": "cycle=1"}))
	// ...which then blocks the move to org.
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+pd.ID.String()), f.member, map[string]any{"scope": "org"}), 400, "validation_failed")
	// Filters must be filter parameters, valid for insights.
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+pd.ID.String()), f.member, map[string]any{"filters": "measure=count"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+pd.ID.String()), f.member, map[string]any{"filters": "bogus=1"}), 400, "validation_failed")

	od := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", f.member, map[string]any{"name": "Shared", "scope": "org", "filters": "priority=2"})
	if n := e.eventCount("dashboard.created"); n != 1 {
		t.Fatalf("created %d", n)
	}
	// The restricted member reads it but cannot change it; the admin can.
	if g := dashDo[tracker.Dashboard](f, 200, "GET", "/dashboards/"+od.ID.String(), f.restricted, nil); g.CanEdit {
		t.Fatal("restricted can edit")
	}
	expectCode(t, e.do("DELETE", f.orgPath("/dashboards/"+od.ID.String()), f.restricted, nil), 403, "forbidden")
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+od.ID.String()), e.chen, map[string]any{"scope": "personal"}), 403, "forbidden")
	// Owner change: the admin hands it to a human member; not to an agent or a stranger.
	up := dashDo[tracker.Dashboard](f, 200, "PATCH", "/dashboards/"+od.ID.String(), e.chen, map[string]any{"owner": "rita"})
	if up.OwnerID != f.restrictedID || !up.CanEdit {
		t.Fatalf("owner %+v", up)
	}
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+od.ID.String()), e.chen, map[string]any{"owner": "claude"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+od.ID.String()), e.chen, map[string]any{"owner": "nobody"}), 400, "validation_failed")
	if n := e.eventCount("dashboard.updated"); n != 1 {
		t.Fatalf("updated %d", n)
	}
	// The new owner takes it private: it leaves the feed as a delete.
	dashDo[tracker.Dashboard](f, 200, "PATCH", "/dashboards/"+od.ID.String(), f.restricted, map[string]any{"scope": "personal"})
	if n := e.eventCount("dashboard.deleted"); n != 1 {
		t.Fatalf("deleted %d", n)
	}
	expectCode(t, e.do("GET", f.orgPath("/dashboards/"+od.ID.String()), f.member, nil), 404, "not_found")
	e.must(204, e.do("DELETE", f.orgPath("/dashboards/"+od.ID.String()), f.restricted, nil))
	expectCode(t, e.do("DELETE", f.orgPath("/dashboards/"+od.ID.String()), f.restricted, nil), 404, "not_found")
}

func TestDashboards_Widgets(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	d := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", e.chen,
		map[string]any{"name": "Orb", "scope": "team", "team": "ORB", "filters": "priority=2&createdFrom=-P30D"})
	add := func(title, q string) tracker.Dashboard {
		return dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards/"+d.ID.String()+"/widgets", e.chen,
			map[string]any{"kind": "chart", "title": title, "query": q})
	}
	add("A", "slice=state&team=HID&priority=1")
	g := add("B", "measure=cycleTime&slice=assignee")
	if len(g.Widgets) != 2 || g.Widgets[0].Title != "A" || g.Widgets[1].Position != 1 {
		t.Fatalf("widgets %+v", g.Widgets)
	}
	// The dashboard filters win and a team dashboard is its team.
	v, _ := url.ParseQuery(g.Widgets[0].ResolvedQuery)
	if v.Get("team") != "ORB" || v.Get("priority") != "2" || v.Get("slice") != "state" || v.Get("createdFrom") != "-P30D" {
		t.Fatalf("resolved %s", g.Widgets[0].ResolvedQuery)
	}
	// Bad queries, kinds and positions.
	for _, b := range []map[string]any{
		{"kind": "pie", "title": "t", "query": ""},
		{"kind": "chart", "title": "", "query": ""},
		{"kind": "chart", "title": "t", "query": "measure=bogus"},
		{"kind": "chart", "title": "t", "query": "limit=5"},
	} {
		expectCode(t, e.do("POST", f.orgPath("/dashboards/"+d.ID.String()+"/widgets"), e.chen, b), 400, "validation_failed")
	}
	// Move B first, then rename.
	w := g.Widgets[1].ID.String()
	m := dashDo[tracker.Dashboard](f, 200, "PATCH", "/dashboards/"+d.ID.String()+"/widgets/"+w, e.chen, map[string]any{"position": 0, "title": "B2"})
	if m.Widgets[0].Title != "B2" || m.Widgets[1].Title != "A" || m.Widgets[1].Position != 1 {
		t.Fatalf("moved %+v", m.Widgets)
	}
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+d.ID.String()+"/widgets/"+w), e.chen, map[string]any{"position": 5}), 400, "validation_failed")
	// A dashboard filter that clashes with a widget (a range that ends before it starts) is refused.
	dashDo[tracker.Dashboard](f, 200, "PATCH", "/dashboards/"+d.ID.String(), e.chen, map[string]any{"filters": "priority=2"})
	add("Old", "createdTo=-P90D")
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+d.ID.String()), e.chen, map[string]any{"filters": "createdFrom=-P30D"}), 400, "validation_failed")
	oldID := dashDo[tracker.Dashboard](f, 200, "GET", "/dashboards/"+d.ID.String(), e.chen, nil).Widgets[2].ID.String()
	e.must(204, e.do("DELETE", f.orgPath("/dashboards/"+d.ID.String()+"/widgets/"+oldID), e.chen, nil))
	// Delete closes the gap; the dashboard delete takes the rest.
	e.must(204, e.do("DELETE", f.orgPath("/dashboards/"+d.ID.String()+"/widgets/"+w), e.chen, nil))
	expectCode(t, e.do("DELETE", f.orgPath("/dashboards/"+d.ID.String()+"/widgets/"+w), e.chen, nil), 404, "not_found")
	r := dashDo[tracker.Dashboard](f, 200, "GET", "/dashboards/"+d.ID.String(), e.chen, nil)
	if len(r.Widgets) != 1 || r.Widgets[0].Position != 0 || r.WidgetCount != 1 {
		t.Fatalf("after delete %+v", r)
	}
	// The cap.
	for i := 1; i < 24; i++ {
		add("W", "")
	}
	expectCode(t, e.do("POST", f.orgPath("/dashboards/"+d.ID.String()+"/widgets"), e.chen, map[string]any{"kind": "metric", "title": "x"}), 400, "validation_failed")
	e.must(204, e.do("DELETE", f.orgPath("/dashboards/"+d.ID.String()), e.chen, nil))
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM dashboard_widgets`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("widgets left %d %v", n, err)
	}
}

func TestDashboards_AgentRefused(t *testing.T) {
	e := newEnv(t)
	tok := e.claude
	for _, c := range []struct{ m, p string }{{"GET", "/dashboards"}, {"POST", "/dashboards"}} {
		res := e.do(c.m, "/api/v1/orgs/orbit"+c.p, tok, map[string]any{"name": "x"})
		if res.status != http.StatusForbidden {
			t.Fatalf("%s %s = %d", c.m, c.p, res.status)
		}
	}
}

// Test B samples (decisions-T20 #18): a dashboard of the hidden team answers the restricted member as a
// made-up id does, and a hidden team in a body is the same 400 as an unknown one.
func init() {
	const made, madeW = "01a00000-0000-7000-8000-0000000000ee", "01a00000-0000-7000-8000-0000000000ef"
	hiddenDash := func(f *teamFixture) string {
		var d tracker.Dashboard
		f.e.must(201, f.e.do("POST", f.orgPath("/dashboards"), f.e.chen,
			map[string]any{"name": "hidden board", "scope": "team", "team": "HID"})).json(f.e.t, &d)
		return d.ID.String()
	}
	byPath := func(method, suffix, missing string, body any) func(f *teamFixture) teamSample {
		return func(f *teamFixture) teamSample {
			id := hiddenDash(f)
			return teamSample{Kind: rulePath, Method: method, Path: f.orgPath("/dashboards/" + id + suffix),
				MissingPath: f.orgPath("/dashboards/" + made + missing), Body: body, MissingBody: body, HiddenRef: id, Made: made}
		}
	}
	wbody := map[string]any{"kind": "chart", "title": "t"}
	for k, v := range map[string]func(f *teamFixture) teamSample{
		"GET /dashboards": func(f *teamFixture) teamSample {
			hiddenDash(f)
			return teamSample{Kind: ruleList, Method: "GET", Path: f.orgPath("/dashboards")}
		},
		"POST /dashboards": func(f *teamFixture) teamSample {
			return teamSample{Kind: ruleBody, Method: "POST", Path: f.orgPath("/dashboards"), MissingPath: f.orgPath("/dashboards"),
				Body:        map[string]any{"name": "x", "scope": "team", "team": "HID"},
				MissingBody: map[string]any{"name": "x", "scope": "team", "team": "ZZZ"}, HiddenRef: "HID", Made: "ZZZ"}
		},
		"GET /dashboards/{dashboard}":          byPath("GET", "", "", nil),
		"PATCH /dashboards/{dashboard}":        byPath("PATCH", "", "", map[string]any{"name": "x"}),
		"DELETE /dashboards/{dashboard}":       byPath("DELETE", "", "", nil),
		"POST /dashboards/{dashboard}/widgets": byPath("POST", "/widgets", "/widgets", wbody),
		"PATCH /dashboards/{dashboard}/widgets/{widget}": byPath("PATCH", "/widgets/"+madeW, "/widgets/"+madeW,
			map[string]any{"title": "x"}),
		"DELETE /dashboards/{dashboard}/widgets/{widget}": byPath("DELETE", "/widgets/"+madeW, "/widgets/"+madeW, nil),
	} {
		if _, dup := teamRuleSamples[k]; dup {
			panic("sample " + k + " is in teamRuleSamples twice")
		}
		teamRuleSamples[k] = v
	}
}

func TestDashboards_OrgRefsGuard(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	bad := func(filters string) {
		t.Helper()
		expectCode(t, e.do("POST", f.orgPath("/dashboards"), f.member, map[string]any{"name": "o", "scope": "org", "filters": filters}), 400, "validation_failed")
	}
	bad("team=&team=HID") // the second value must not ride along
	bad("foo=HID")        // an unknown key
	bad("state=" + f.hiddenState)
	bad("label=" + f.hiddenLabel)
	bad("team=HID")
	o := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", f.member, map[string]any{"name": "o", "scope": "org", "filters": "label=bug&state=Todo"})
	for _, q := range []string{"team=&team=HID", "foo=HID", "state=" + f.hiddenState, "project=" + f.hidden["project"]} {
		expectCode(t, e.do("POST", f.orgPath("/dashboards/"+o.ID.String()+"/widgets"), f.member, map[string]any{"kind": "chart", "title": "t", "query": q}), 400, "validation_failed")
	}
	e.must(201, e.do("POST", f.orgPath("/dashboards/"+o.ID.String()+"/widgets"), f.member, map[string]any{"kind": "chart", "title": "t", "query": "slice=team&label=bug"}))
}

func TestDashboards_OwnerChecksAndTeamMove(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()
	d := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", e.chen, map[string]any{"name": "Hid", "scope": "team", "team": "HID"})
	// rita sees only ORB: she cannot own a HID dashboard; mona sees every team.
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+d.ID.String()), e.chen, map[string]any{"owner": "rita"}), 400, "validation_failed")
	up := dashDo[tracker.Dashboard](f, 200, "PATCH", "/dashboards/"+d.ID.String(), e.chen, map[string]any{"owner": "mona"})
	if up.OwnerID == d.OwnerID {
		t.Fatal("owner not changed")
	}
	// The cap of the new owner.
	od := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", e.chen, map[string]any{"name": "Org", "scope": "org"})
	if _, err := e.pool.Exec(ctx, `INSERT INTO dashboards (org_id, owner_id, name) SELECT $1, $2, 'x' || g FROM generate_series(1, 200) g`, e.orgID, f.restrictedID); err != nil {
		t.Fatal(err)
	}
	expectCode(t, e.do("PATCH", f.orgPath("/dashboards/"+od.ID.String()), e.chen, map[string]any{"owner": "rita"}), 400, "validation_failed")

	// A team move: the old team's viewers get dashboard.deleted, the new team's dashboard.created (last).
	a := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", f.member, map[string]any{"name": "Move", "scope": "team", "team": "ORB"})
	dashDo[tracker.Dashboard](f, 200, "PATCH", "/dashboards/"+a.ID.String(), f.member, map[string]any{"team": "HID"})
	rows, err := e.pool.Query(ctx, `SELECT type, scope, team_ids::text[] FROM events WHERE entity_id = $1 ORDER BY seq`, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var typ, scope string
		var teams []string
		if err := rows.Scan(&typ, &scope, &teams); err != nil {
			t.Fatal(err)
		}
		got = append(got, typ+" "+scope+" "+strings.Join(teams, ","))
	}
	want := []string{"dashboard.created any " + f.orbID.String(), "dashboard.deleted any " + f.orbID.String(), "dashboard.created any " + f.hidID.String()}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events %v, want %v", got, want)
	}
}

func TestDashboards_ResolveError(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	d := dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards", e.chen, map[string]any{"name": "Clash"})
	dashDo[tracker.Dashboard](f, 201, "POST", "/dashboards/"+d.ID.String()+"/widgets", e.chen,
		map[string]any{"kind": "chart", "title": "Old", "query": "createdTo=-P90D"})
	// The stored filters drift into a clash: the widget is flagged and never runs unfiltered.
	if _, err := e.pool.Exec(context.Background(), `UPDATE dashboards SET filters = 'createdFrom=-P30D' WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	g := dashDo[tracker.Dashboard](f, 200, "GET", "/dashboards/"+d.ID.String(), e.chen, nil)
	if len(g.Widgets) != 1 || !g.Widgets[0].ResolveError || g.Widgets[0].ResolvedQuery != "" {
		t.Fatalf("widget %+v", g.Widgets)
	}
}
