package api

import (
	"testing"

	"devops/internal/httpx"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Pulse routes (LAUN-296, docs/internal/decisions-T87-pulse.md).

func (e *env) pulse(token, query string) httpx.Page[tracker.PulseItem] {
	e.t.Helper()
	var out httpx.Page[tracker.PulseItem]
	e.must(200, e.do("GET", O+"/pulse"+query, token, nil)).json(e.t, &out)
	return out
}

func (e *env) postUpdate(token string, p tracker.Project, body string) tracker.ProjectUpdate {
	e.t.Helper()
	var u tracker.ProjectUpdate
	e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", token, map[string]any{"health": "on_track", "body": body})).json(e.t, &u)
	return u
}

func pulseBodies(l httpx.Page[tracker.PulseItem]) []string {
	var out []string
	for _, it := range l.Items {
		out = append(out, it.Body)
	}
	return out
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The three tabs, paging, reactions on popular, and the for_me set.
func TestPulse_Tabs(t *testing.T) {
	e := newEnv(t)
	dana := e.newUser("dana")
	e.addMember(e.orgID, dana.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})

	alpha := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	beta := e.createProject(e.chen, map[string]any{"name": "Beta"})
	e.postUpdate(e.chen, alpha, "a1")
	u2 := e.postUpdate(e.chen, alpha, "a2")
	u3 := e.postUpdate(e.chen, beta, "b1")
	e.must(200, e.do("PUT", O+"/me/projects/"+alpha.ID.String()+"/follow", dtok, nil))

	if got := pulseBodies(e.pulse(dtok, "?tab=recent")); !sameList(got, []string{"b1", "a2", "a1"}) {
		t.Fatalf("recent %v", got)
	}
	// The default tab is for_me: dana follows Alpha only.
	if got := pulseBodies(e.pulse(dtok, "")); !sameList(got, []string{"a2", "a1"}) {
		t.Fatalf("for_me %v", got)
	}
	// chen leads nothing and follows nothing: empty.
	if got := e.pulse(e.chen, "?tab=for_me"); len(got.Items) != 0 || got.NextCursor != nil {
		t.Fatalf("chen for_me %+v", got)
	}
	// Paging.
	p1 := e.pulse(dtok, "?tab=recent&limit=2")
	if len(p1.Items) != 2 || p1.NextCursor == nil {
		t.Fatalf("page 1 %+v", p1)
	}
	p2 := e.pulse(dtok, "?tab=recent&limit=2&cursor="+*p1.NextCursor)
	if len(p2.Items) != 1 || p2.NextCursor != nil || p2.Items[0].Body != "a1" {
		t.Fatalf("page 2 %+v", p2)
	}
	// A cursor of another tab is refused.
	e.must(400, e.do("GET", O+"/pulse?tab=for_me&cursor="+*p1.NextCursor, dtok, nil)).errCode(t)
	e.must(400, e.do("GET", O+"/pulse?tab=nope", dtok, nil)).errCode(t)
	e.must(400, e.do("GET", O+"/pulse?x=1", dtok, nil)).errCode(t)

	// Popular: only updates with a reaction, most first.
	if got := e.pulse(dtok, "?tab=popular"); len(got.Items) != 0 {
		t.Fatalf("popular before reactions %v", pulseBodies(got))
	}
	react := func(tok string, projectID, updateID, emoji string) {
		e.must(200, e.do("POST", O+"/projects/"+projectID+"/updates/"+updateID+"/reactions", tok, map[string]any{"emoji": emoji}))
	}
	react(dtok, alpha.ID.String(), u2.ID.String(), "👍")
	react(dtok, beta.ID.String(), u3.ID.String(), "👍")
	react(e.chen, beta.ID.String(), u3.ID.String(), "🎉")
	pop := e.pulse(dtok, "?tab=popular&limit=1")
	if len(pop.Items) != 1 || pop.Items[0].Body != "b1" || pop.NextCursor == nil || len(pop.Items[0].Reactions) == 0 {
		t.Fatalf("popular page 1 %+v", pop)
	}
	pop2 := e.pulse(dtok, "?tab=popular&limit=1&cursor="+*pop.NextCursor)
	if len(pop2.Items) != 1 || pop2.Items[0].Body != "a2" || pop2.NextCursor != nil {
		t.Fatalf("popular page 2 %+v", pop2)
	}
	// The lead sees the project's updates in for_me without a follow.
	e.must(200, e.do("PATCH", O+"/projects/"+beta.ID.String(), e.chen, map[string]any{"lead": "chen"}))
	if got := pulseBodies(e.pulse(e.chen, "?tab=for_me")); !sameList(got, []string{"b1"}) {
		t.Fatalf("lead for_me %v", got)
	}
}

// A project the caller cannot see is absent from every tab (T20 #36); an
// agent token is refused; another org's updates never show.
func TestPulse_AccessAgentsCrossOrg(t *testing.T) {
	e := newEnv(t)
	dana := e.newUser("dana")
	e.addMember(e.orgID, dana.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	secret := e.createProject(e.chen, map[string]any{"name": "Secret", "teams": []string{"HID"}})
	open := e.createProject(e.chen, map[string]any{"name": "Open"})
	su := e.postUpdate(e.chen, secret, "secret-update")
	ou := e.postUpdate(e.chen, open, "open-update")
	// Reactions on both: the popular tab is not empty, so the check below is not vacuous.
	e.must(200, e.do("POST", O+"/projects/"+secret.ID.String()+"/updates/"+su.ID.String()+"/reactions", e.chen, map[string]any{"emoji": "👍"}))
	e.must(200, e.do("POST", O+"/projects/"+open.ID.String()+"/updates/"+ou.ID.String()+"/reactions", e.chen, map[string]any{"emoji": "👍"}))
	e.must(200, e.do("PUT", O+"/me/projects/"+open.ID.String()+"/follow", dtok, nil))
	e.must(200, e.do("PUT", O+"/me/projects/"+secret.ID.String()+"/follow", dtok, nil))
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)
	for _, tab := range []string{"for_me", "recent", "popular"} {
		for _, b := range pulseBodies(e.pulse(dtok, "?tab="+tab)) {
			if b == "secret-update" {
				t.Fatalf("tab %s shows the hidden project", tab)
			}
		}
	}
	if got := pulseBodies(e.pulse(dtok, "?tab=recent")); !sameList(got, []string{"open-update"}) {
		t.Fatalf("recent %v", got)
	}
	if got := pulseBodies(e.pulse(dtok, "?tab=popular")); !sameList(got, []string{"open-update"}) {
		t.Fatalf("popular %v", got)
	}
	// The admin sees both on popular.
	if got := pulseBodies(e.pulse(e.chen, "?tab=popular")); len(got) != 2 {
		t.Fatalf("admin popular %v", got)
	}
	if got := e.countRows(`SELECT count(*) FROM project_updates`); got != 2 {
		t.Fatalf("rows %d", got)
	}
	// Agents: every route is 403.
	for _, c := range []struct{ m, p string }{
		{"GET", "/pulse"}, {"GET", "/me/pulse"}, {"PUT", "/me/pulse"}, {"POST", "/me/pulse/seen"}, {"PUT", "/pulse/default"},
	} {
		var body any
		if c.m == "PUT" {
			body = map[string]any{"cadence": "never", "sidebar": "always"}
		}
		code := "forbidden"
		if c.p == "/pulse/default" {
			code = "insufficient_scope" // the admin scope check comes first; the agent token has no admin scope
		}
		expectCode(t, e.do(c.m, O+c.p, e.claude, body), 403, code)
	}
	// Another org: its updates never show in orbit.
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	var ap tracker.Project
	e.must(201, e.do("POST", "/api/v1/orgs/acme/projects", tok, map[string]any{"name": "acme"})).json(t, &ap)
	e.must(201, e.do("POST", "/api/v1/orgs/acme/projects/"+ap.ID.String()+"/updates", tok, map[string]any{"health": "on_track", "body": "acme-update"}))
	for _, b := range pulseBodies(e.pulse(e.chen, "?tab=recent")) {
		if b == "acme-update" {
			t.Fatal("an acme update shows in orbit")
		}
	}
}

// Settings: defaults, a change, the org default, who may set it, the seen mark and the badge.
func TestPulse_SettingsDefaultAndSeen(t *testing.T) {
	e := newEnv(t)
	dana := e.newUser("dana")
	e.addMember(e.orgID, dana.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	var s tracker.PulseSettings
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.Cadence != nil || s.EffectiveCadence != "never" || s.OrgDefault != "never" || s.Sidebar != "always" || s.Unseen != 0 {
		t.Fatalf("defaults %+v", s)
	}
	// Only an admin sets the org default.
	expectCode(t, e.do("PUT", O+"/pulse/default", dtok, map[string]any{"cadence": "weekdays"}), 403, "forbidden")
	e.must(400, e.do("PUT", O+"/pulse/default", e.chen, map[string]any{"cadence": "daily"})).errCode(t)
	before := e.eventCount("org.updated")
	e.must(200, e.do("PUT", O+"/pulse/default", e.chen, map[string]any{"cadence": "weekdays"})).json(t, &s)
	if s.OrgDefault != "weekdays" || e.eventCount("org.updated") != before+1 {
		t.Fatalf("default %+v events %d", s, e.eventCount("org.updated"))
	}
	e.must(200, e.do("PUT", O+"/pulse/default", e.chen, map[string]any{"cadence": "weekdays"}))
	if e.eventCount("org.updated") != before+1 {
		t.Fatal("the same value emitted an event")
	}
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.EffectiveCadence != "weekdays" || s.Cadence != nil {
		t.Fatalf("effective %+v", s)
	}
	// Own choice and null.
	events := e.countRows(`SELECT count(*) FROM events`)
	e.must(200, e.do("PUT", O+"/me/pulse", dtok, map[string]any{"cadence": "mondays", "sidebar": "badge"})).json(t, &s)
	if s.Cadence == nil || *s.Cadence != "mondays" || s.EffectiveCadence != "mondays" || s.Sidebar != "badge" {
		t.Fatalf("own %+v", s)
	}
	e.must(200, e.do("PUT", O+"/me/pulse", dtok, map[string]any{"cadence": nil})).json(t, &s)
	if s.Cadence != nil || s.EffectiveCadence != "weekdays" || s.Sidebar != "badge" {
		t.Fatalf("null cadence %+v", s)
	}
	if e.countRows(`SELECT count(*) FROM events`) != events {
		t.Fatal("a private setting emitted an event")
	}
	e.must(400, e.do("PUT", O+"/me/pulse", dtok, map[string]any{})).errCode(t)
	e.must(400, e.do("PUT", O+"/me/pulse", dtok, map[string]any{"cadence": "hourly"})).errCode(t)
	e.must(400, e.do("PUT", O+"/me/pulse", dtok, map[string]any{"sidebar": "sometimes"})).errCode(t)
	e.must(400, e.do("PUT", O+"/me/pulse", dtok, map[string]any{"sidebar": nil})).errCode(t)
	e.must(400, e.do("PUT", O+"/me/pulse", dtok, map[string]any{"nope": 1})).errCode(t)

	// The badge: updates by others in followed projects since the mark.
	p := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	e.must(200, e.do("PUT", O+"/me/projects/"+p.ID.String()+"/follow", dtok, nil))
	e.postUpdate(e.chen, p, "one")
	e.postUpdate(dtok, p, "mine") // her own update is not counted
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.Unseen != 1 {
		t.Fatalf("unseen %d", s.Unseen)
	}
	e.must(204, e.do("POST", O+"/me/pulse/seen", dtok, nil))
	e.must(204, e.do("POST", O+"/me/pulse/seen", dtok, nil))
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.Unseen != 0 {
		t.Fatalf("unseen after mark %d", s.Unseen)
	}
	e.postUpdate(e.chen, p, "two")
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.Unseen != 1 {
		t.Fatalf("unseen after a new update %d", s.Unseen)
	}
}

// Popular counts only the last 30 days: an old update, and an update whose
// reactions are all older than the window, are not listed.
func TestPulse_PopularWindow(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	fresh := e.postUpdate(e.chen, p, "fresh")
	oldUpdate := e.postUpdate(e.chen, p, "old update")
	oldReaction := e.postUpdate(e.chen, p, "old reaction")
	for _, u := range []tracker.ProjectUpdate{fresh, oldUpdate, oldReaction} {
		e.must(200, e.do("POST", O+"/projects/"+p.ID.String()+"/updates/"+u.ID.String()+"/reactions", e.chen, map[string]any{"emoji": "👍"}))
	}
	testdb.MustExec(t, e.pool, `UPDATE project_updates SET created_at = now() - interval '40 days' WHERE id = $1`, oldUpdate.ID)
	testdb.MustExec(t, e.pool, `UPDATE reactions SET created_at = now() - interval '40 days' WHERE project_update_id = $1`, oldUpdate.ID)
	testdb.MustExec(t, e.pool, `UPDATE reactions SET created_at = now() - interval '40 days' WHERE project_update_id = $1`, oldReaction.ID)
	if got := pulseBodies(e.pulse(e.chen, "?tab=popular")); !sameList(got, []string{"fresh"}) {
		t.Fatalf("popular %v", got)
	}
	if got := pulseBodies(e.pulse(e.chen, "?tab=recent")); len(got) != 3 {
		t.Fatalf("recent %v", got)
	}
}

func (e *env) postInitiativeUpdate(token string, in tracker.Initiative, body string) {
	e.t.Helper()
	e.must(201, e.do("POST", O+"/initiatives/"+in.ID.String()+"/updates", token, map[string]any{"health": "at_risk", "body": body}))
}

// LAUN-367 (decisions-T140): initiative updates in the feed, only initiatives
// the caller sees; "projects I am in"; the unseen count; another org.
func TestPulse_InitiativeUpdatesAndMembers(t *testing.T) {
	e := newEnv(t)
	dana := e.newUser("dana")
	e.addMember(e.orgID, dana.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "HID", "name": "Hidden"}))
	open := e.mkInitiative(e.chen, map[string]any{"name": "OpenInit", "owner": "dana"})
	secret := e.mkInitiative(e.chen, map[string]any{"name": "SecretInit", "owner": "dana", "team": "HID"})
	e.postInitiativeUpdate(e.chen, open, "open-init-update")
	e.postInitiativeUpdate(e.chen, secret, "secret-init-update")
	proj := e.createProject(e.chen, map[string]any{"name": "Alpha"})
	e.postUpdate(e.chen, proj, "project-update")
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)

	// Recent: the visible initiative update and the project update; never the hidden initiative.
	if got := pulseBodies(e.pulse(dtok, "?tab=recent")); !sameList(got, []string{"project-update", "open-init-update"}) {
		t.Fatalf("recent %v", got)
	}
	l := e.pulse(dtok, "?tab=recent")
	if l.Items[1].Kind != "initiative" || l.Items[1].Initiative == nil || l.Items[1].Initiative.Name != "OpenInit" || l.Items[1].Project != nil {
		t.Fatalf("initiative item %+v", l.Items[1])
	}
	// For me: dana owns both initiatives but sees one; she is not in the project yet.
	if got := pulseBodies(e.pulse(dtok, "?tab=for_me")); !sameList(got, []string{"open-init-update"}) {
		t.Fatalf("for_me %v", got)
	}
	// Project member: the project's updates join For me (no follow row made here).
	e.must(201, e.do("POST", O+"/projects/"+proj.ID.String()+"/members", dtok, map[string]any{"user": "me"}))
	testdb.MustExec(t, e.pool, `DELETE FROM project_follows WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)
	if got := pulseBodies(e.pulse(dtok, "?tab=for_me")); !sameList(got, []string{"project-update", "open-init-update"}) {
		t.Fatalf("for_me with membership %v", got)
	}
	// Paging across the mixed feed.
	p1 := e.pulse(dtok, "?tab=recent&limit=1")
	p2 := e.pulse(dtok, "?tab=recent&limit=1&cursor="+*p1.NextCursor)
	if len(p1.Items) != 1 || len(p2.Items) != 1 || p2.NextCursor != nil || p2.Items[0].Body != "open-init-update" {
		t.Fatalf("paging %+v %+v", p1, p2)
	}
	// Popular holds project updates only.
	if got := e.pulse(dtok, "?tab=popular"); len(got.Items) != 0 {
		t.Fatalf("popular %v", pulseBodies(got))
	}
	// The unseen count adds the owned, visible initiative update (the hidden one adds nothing).
	var s tracker.PulseSettings
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.Unseen != 2 {
		t.Fatalf("unseen %d", s.Unseen)
	}
	// An admin sees both initiative updates.
	if got := pulseBodies(e.pulse(e.chen, "?tab=recent")); len(got) != 3 {
		t.Fatalf("admin recent %v", got)
	}
	// An archived initiative has no updates in the feed.
	e.patchInitiative(e.chen, open.ID, map[string]any{"archived": true})
	if got := pulseBodies(e.pulse(dtok, "?tab=recent")); !sameList(got, []string{"project-update"}) {
		t.Fatalf("recent after archive %v", got)
	}
	// Another org's initiative updates never show.
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	var ain tracker.Initiative
	e.must(201, e.do("POST", "/api/v1/orgs/acme/initiatives", tok, map[string]any{"name": "Theirs"})).json(t, &ain)
	e.must(201, e.do("POST", "/api/v1/orgs/acme/initiatives/"+ain.ID.String()+"/updates", tok, map[string]any{"health": "on_track", "body": "acme-init-update"}))
	for _, b := range pulseBodies(e.pulse(e.chen, "?tab=recent")) {
		if b == "acme-init-update" {
			t.Fatal("an acme initiative update shows in orbit")
		}
	}
}

// The summary hour: an admin sets it, a member cannot, a bad value is 400, one
// event names the field, the same value emits nothing.
func TestPulse_DueHour(t *testing.T) {
	e := newEnv(t)
	dana := e.newUser("dana")
	e.addMember(e.orgID, dana.ID, "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	var s tracker.PulseSettings
	e.must(200, e.do("GET", O+"/me/pulse", dtok, nil)).json(t, &s)
	if s.DueHour != 8 {
		t.Fatalf("default hour %d", s.DueHour)
	}
	expectCode(t, e.do("PUT", O+"/pulse/default", dtok, map[string]any{"dueHour": 17}), 403, "forbidden")
	for _, bad := range []map[string]any{{}, {"dueHour": 24}, {"dueHour": -1}, {"dueHour": "8"}} {
		e.must(400, e.do("PUT", O+"/pulse/default", e.chen, bad)).errCode(t)
	}
	before := e.eventCount("org.updated")
	e.must(200, e.do("PUT", O+"/pulse/default", e.chen, map[string]any{"dueHour": 17})).json(t, &s)
	if s.DueHour != 17 || s.OrgDefault != "never" || e.eventCount("org.updated") != before+1 {
		t.Fatalf("hour %+v", s)
	}
	e.must(200, e.do("PUT", O+"/pulse/default", e.chen, map[string]any{"dueHour": 17}))
	if e.eventCount("org.updated") != before+1 {
		t.Fatal("the same hour emitted an event")
	}
	// Midnight is a valid hour.
	e.must(200, e.do("PUT", O+"/pulse/default", e.chen, map[string]any{"dueHour": 0})).json(t, &s)
	if s.DueHour != 0 {
		t.Fatalf("hour 0 %+v", s)
	}
}
