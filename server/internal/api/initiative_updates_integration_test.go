package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/tracker"
)

// LAUN-272 (docs/internal/decisions-T136-initiative-updates.md): initiative updates and health.

func TestInitiativeUpdates_CRUDAndHealth(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	if in.Health != nil || in.HealthUpdatedAt != nil {
		t.Fatalf("a new initiative has no health: %+v", in)
	}
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	for name, body := range map[string]map[string]any{
		"no health":  {"body": "x"},
		"bad health": {"health": "green"},
		"long body":  {"health": "on_track", "body": strings.Repeat("x", 50001)},
		"unknown":    {"health": "on_track", "status": "x"},
	} {
		if r := e.do("POST", path, e.chen, body); r.status != 400 {
			t.Errorf("%s: status %d, want 400", name, r.status)
		}
	}
	var u1, u2 tracker.InitiativeUpdate
	e.must(201, e.do("POST", path, e.chen, map[string]any{"health": "on_track", "body": "first"})).json(t, &u1)
	// An agent with write scope may post too (as a project update).
	e.must(201, e.do("POST", path, e.claude, map[string]any{"health": "off_track", "body": "second"})).json(t, &u2)
	if u1.Author == nil || u1.Author.Username != "chen" || u1.EditedAt != nil || u1.InitiativeID != in.ID {
		t.Fatalf("created %+v", u1)
	}
	got := e.getInitiative(e.chen, in.ID)
	if got.Health == nil || *got.Health != "off_track" || got.HealthUpdatedAt == nil {
		t.Fatalf("health must follow the latest update: %+v", got.Health)
	}
	var pg page[tracker.InitiativeUpdate]
	e.must(200, e.do("GET", path, e.claude, nil)).json(t, &pg)
	if len(pg.Items) != 2 || pg.Items[0].ID != u2.ID {
		t.Fatalf("list newest first: %+v", pg.Items)
	}
	e.must(200, e.do("GET", path+"?limit=1", e.claude, nil)).json(t, &pg)
	if len(pg.Items) != 1 || pg.NextCursor == nil {
		t.Fatalf("paging: %+v", pg)
	}
	e.must(200, e.do("GET", path+"/"+u1.ID.String(), e.claude, nil))

	// Edit: the author only; a no-op writes and emits nothing.
	one := path + "/" + u1.ID.String()
	expectCode(t, e.do("PATCH", one, e.claude, map[string]any{"body": "x"}), 403, "forbidden")
	before := e.eventCount(events.InitiativeUpdateEdited)
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"body": "first"}))
	if e.eventCount(events.InitiativeUpdateEdited) != before {
		t.Fatal("a no-op edit emitted an event")
	}
	expectCode(t, e.do("PATCH", one, e.chen, map[string]any{}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", one, e.chen, map[string]any{"health": "nope"}), 400, "validation_failed")
	var edited tracker.InitiativeUpdate
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"health": "at_risk", "body": "first, edited"})).json(t, &edited)
	if edited.EditedAt == nil || !edited.EditedHealthChanged || edited.Health != "at_risk" || edited.Body != "first, edited" {
		t.Fatalf("edited %+v", edited)
	}
	if e.eventCount(events.InitiativeUpdateEdited) != before+1 {
		t.Fatal("an edit emits one event")
	}

	// The event holds ids and words, never the body.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'initiative_update.%' AND payload::text LIKE '%edited%'`); n != 0 {
		t.Fatalf("a body leaked into %d events", n)
	}

	// Delete: the author, or an org admin with an admin token; another agent is refused.
	e.must(204, e.do("DELETE", path+"/"+u2.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", one, e.claude, nil), 403, "forbidden")
	e.must(204, e.do("DELETE", one, e.chen, nil))
	expectCode(t, e.do("GET", one, e.chen, nil), 404, "not_found")
	if h := e.getInitiative(e.chen, in.ID); h.Health != nil {
		t.Fatalf("health after every update is gone: %v", *h.Health)
	}
	// An initiative delete removes its updates.
	e.must(201, e.do("POST", path, e.chen, map[string]any{"health": "on_track"}))
	e.must(204, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM initiative_updates`); n != 0 {
		t.Fatalf("updates left: %d", n)
	}
}

func TestInitiativeUpdates_ProjectHealthRollup(t *testing.T) {
	e := newEnv(t)
	mk := func(name, state, health string) uuid.UUID {
		p := e.createProject(e.chen, map[string]any{"name": name})
		e.must(200, e.do("PATCH", O+"/projects/"+p.ID.String(), e.chen, map[string]any{"state": state}))
		if health != "" {
			e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", e.chen, map[string]any{"health": "off_track"}))
			e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", e.chen, map[string]any{"health": health}))
		}
		return p.ID
	}
	a := mk("A", "started", "on_track")
	b := mk("B", "started", "at_risk")
	c := mk("C", "started", "off_track")
	d := mk("D", "started", "")
	f := mk("F", "planned", "off_track") // not active: not counted
	in := e.mkInitiative(e.chen, map[string]any{"name": "I", "projectIds": []string{a.String(), b.String(), c.String(), d.String(), f.String()}})
	h := e.getInitiative(e.chen, in.ID).Rollup.ProjectHealth
	if h != (tracker.InitiativeProjectHealth{OnTrack: 1, AtRisk: 1, OffTrack: 1, None: 1}) {
		t.Fatalf("project health %+v", h)
	}
}

// A hidden project is not counted in the health rollup, and a hidden lead team
// hides the updates and their events (T136 #5, #8).
func TestInitiativeUpdates_HiddenLeadTeam(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	base := "/initiatives/" + f.hidden["initiative"] + "/updates"
	for _, tok := range []string{f.restricted} {
		expectCode(t, e.do("GET", f.orgPath(base), tok, nil), 404, "not_found")
		expectCode(t, e.do("POST", f.orgPath(base), tok, map[string]any{"health": "on_track"}), 404, "not_found")
		expectCode(t, e.do("PATCH", f.orgPath(base+"/"+f.hidden["initiativeUpdate"]), tok, map[string]any{"body": "x"}), 404, "not_found")
		expectCode(t, e.do("DELETE", f.orgPath(base+"/"+f.hidden["initiativeUpdate"]), tok, nil), 404, "not_found")
	}
	// Its health is on the initiative, which the restricted member never reads.
	for _, in := range f.listInitiatives(f.restricted) {
		if in.Name == "Secret initiative" {
			t.Fatal("the hidden initiative is listed")
		}
	}
	// The org-level initiative links the shared project (visible) and the hidden one. Both are started
	// with a health: the restricted member's rollup counts the shared one (positive control) and not the hidden one.
	for _, c := range []struct{ project, health string }{{f.hidden["project"], "off_track"}, {f.plan.shared.String(), "at_risk"}} {
		e.must(201, e.do("POST", f.orgPath("/projects/"+c.project+"/updates"), e.chen, map[string]any{"health": c.health}))
		e.must(200, e.do("PATCH", f.orgPath("/projects/"+c.project), e.chen, map[string]any{"state": "started"}))
	}
	rollupOf := func(token string) tracker.InitiativeProjectHealth {
		t.Helper()
		var in tracker.Initiative
		e.must(200, e.do("GET", f.orgPath("/initiatives/"+f.inits.open.String()), token, nil)).json(t, &in)
		return in.Rollup.ProjectHealth
	}
	if got := rollupOf(f.restricted); got != (tracker.InitiativeProjectHealth{AtRisk: 1}) {
		t.Fatalf("restricted rollup %+v, want one at risk and no off track", got)
	}
	if got := rollupOf(e.chen); got != (tracker.InitiativeProjectHealth{AtRisk: 1, OffTrack: 1}) {
		t.Fatalf("admin rollup %+v, want one at risk and one off track", got)
	}
	e.must(200, e.do("PATCH", f.orgPath(base+"/"+f.hidden["initiativeUpdate"]), e.chen, map[string]any{"body": "edited"}))
	e.must(204, e.do("DELETE", f.orgPath(base+"/"+f.hidden["initiativeUpdate"]), e.chen, nil))
	seen := map[string]int{}
	for _, r := range f.eventRows() {
		if !strings.HasPrefix(r.typ, "initiative_update.") {
			continue
		}
		seen[r.typ]++
		if r.scope != events.ScopeKindAny || r.visibleTo(f.orbID) {
			t.Errorf("event %d %s scope %s %v is visible to the restricted member", r.seq, r.typ, r.scope, r.teams)
		}
	}
	if seen[events.InitiativeUpdateCreated] != 1 || seen[events.InitiativeUpdateEdited] != 1 || seen[events.InitiativeUpdateDeleted] != 1 {
		t.Fatalf("events %v", seen)
	}
}

func TestInitiativeUpdates_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme"
	var theirs tracker.Initiative
	e.must(201, e.do("POST", A+"/initiatives", tok, map[string]any{"name": "Theirs"})).json(t, &theirs)
	var tu tracker.InitiativeUpdate
	e.must(201, e.do("POST", A+"/initiatives/"+theirs.ID.String()+"/updates", tok, map[string]any{"health": "on_track", "body": "theirs"})).json(t, &tu)
	mine := e.mkInitiative(tok, map[string]any{"name": "Mine"})
	// Another org's initiative in a path: 404; a mine/theirs mix of ids too.
	tp := O + "/initiatives/" + theirs.ID.String() + "/updates"
	expectCode(t, e.do("GET", tp, tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", tp, tok, map[string]any{"health": "on_track"}), 404, "not_found")
	for _, init := range []string{theirs.ID.String(), mine.ID.String()} {
		p := O + "/initiatives/" + init + "/updates/" + tu.ID.String()
		expectCode(t, e.do("GET", p, tok, nil), 404, "not_found")
		expectCode(t, e.do("PATCH", p, tok, map[string]any{"body": "x"}), 404, "not_found")
		expectCode(t, e.do("DELETE", p, tok, nil), 404, "not_found")
	}
	if e.countRows(`SELECT count(*) FROM initiative_updates WHERE org_id = $1`, acmeID) != 1 || e.countRows(`SELECT count(*) FROM initiative_updates WHERE org_id = $1`, e.orgID) != 0 {
		t.Fatal("rows crossed orgs")
	}
	// The composite foreign key refuses a cross-org row even if the service did not.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO initiative_updates (org_id, initiative_id, health) VALUES ($1, $2, 'on_track')`, e.orgID, theirs.ID); err == nil {
		t.Fatal("the database accepted an initiative of another org")
	}
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO initiative_updates (org_id, initiative_id, health) VALUES ($1, $2, 'green')`, e.orgID, mine.ID); err == nil {
		t.Fatal("the database accepted a bad health word")
	}
}

func TestInitiativeUpdates_NULBodyIsRefused(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	expectCode(t, e.do("POST", path, e.chen, map[string]any{"health": "on_track", "body": "a\x00b"}), 400, "validation_failed")
	var u tracker.InitiativeUpdate
	e.must(201, e.do("POST", path, e.chen, map[string]any{"health": "on_track", "body": "fine"})).json(t, &u)
	expectCode(t, e.do("PATCH", path+"/"+u.ID.String(), e.chen, map[string]any{"body": "a\x00b"}), 400, "validation_failed")
	// Project updates had the same flaw (a 500); the shared helper refuses it too.
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	pp := O + "/projects/" + p.ID.String() + "/updates"
	expectCode(t, e.do("POST", pp, e.chen, map[string]any{"health": "on_track", "body": "a\x00b"}), 400, "validation_failed")
	var pu tracker.ProjectUpdate
	e.must(201, e.do("POST", pp, e.chen, map[string]any{"health": "on_track", "body": "fine"})).json(t, &pu)
	expectCode(t, e.do("PATCH", pp+"/"+pu.ID.String(), e.chen, map[string]any{"body": "a\x00b"}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM initiative_updates WHERE body <> 'fine'`) + e.countRows(`SELECT count(*) FROM project_updates WHERE body <> 'fine'`); n != 0 {
		t.Fatalf("%d rows hold a refused body", n)
	}
}

// An archived initiative is read-only, so its updates are (T136 #9a): 409, reads still work.
func TestInitiativeUpdates_ArchivedIsReadOnly(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	var u tracker.InitiativeUpdate
	e.must(201, e.do("POST", path, e.chen, map[string]any{"health": "on_track", "body": "x"})).json(t, &u)
	e.patchInitiative(e.chen, in.ID, map[string]any{"archived": true})
	n := e.eventCount(events.InitiativeUpdateCreated) + e.eventCount(events.InitiativeUpdateEdited) + e.eventCount(events.InitiativeUpdateDeleted)
	expectCode(t, e.do("POST", path, e.chen, map[string]any{"health": "on_track"}), 409, "conflict")
	expectCode(t, e.do("PATCH", path+"/"+u.ID.String(), e.chen, map[string]any{"body": "y"}), 409, "conflict")
	expectCode(t, e.do("DELETE", path+"/"+u.ID.String(), e.chen, nil), 409, "conflict")
	e.must(200, e.do("GET", path, e.chen, nil))
	e.must(200, e.do("GET", path+"/"+u.ID.String(), e.chen, nil))
	if got := e.eventCount(events.InitiativeUpdateCreated) + e.eventCount(events.InitiativeUpdateEdited) + e.eventCount(events.InitiativeUpdateDeleted); got != n {
		t.Fatal("a refused write emitted an event")
	}
	e.patchInitiative(e.chen, in.ID, map[string]any{"archived": false})
	e.must(200, e.do("PATCH", path+"/"+u.ID.String(), e.chen, map[string]any{"body": "y"}))
	// Not a data trap: deleting the ARCHIVED initiative itself is allowed and takes its updates with it.
	e.patchInitiative(e.chen, in.ID, map[string]any{"archived": true})
	e.must(204, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM initiative_updates`); n != 0 {
		t.Fatalf("updates left after deleting the archived initiative: %d", n)
	}
}

func TestInitiativeUpdates_EventPayloadsHoldNoBody(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	var u tracker.InitiativeUpdate
	e.must(201, e.do("POST", path, e.chen, map[string]any{"health": "on_track", "body": "SECRETBODY one"})).json(t, &u)
	e.must(200, e.do("PATCH", path+"/"+u.ID.String(), e.chen, map[string]any{"health": "at_risk", "body": "SECRETBODY two"}))
	e.must(204, e.do("DELETE", path+"/"+u.ID.String(), e.chen, nil))
	allowed := map[string]map[string]bool{
		events.InitiativeUpdateCreated: {"id": true, "initiativeId": true, "health": true},
		events.InitiativeUpdateEdited:  {"id": true, "initiativeId": true, "changes": true},
		events.InitiativeUpdateDeleted: {"id": true, "initiativeId": true},
	}
	for typ, keys := range allowed {
		rows, err := e.pool.Query(t.Context(), `SELECT payload FROM events WHERE type = $1`, typ)
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for rows.Next() {
			var payload map[string]any
			if err := rows.Scan(&payload); err != nil {
				t.Fatal(err)
			}
			n++
			for k := range payload {
				if !keys[k] {
					t.Errorf("%s payload has key %q", typ, k)
				}
			}
			if b, _ := json.Marshal(payload); strings.Contains(string(b), "SECRETBODY") {
				t.Errorf("%s payload holds the body: %s", typ, b)
			}
		}
		rows.Close()
		if n != 1 {
			t.Errorf("%s: %d events, want 1", typ, n)
		}
	}
}

func TestInitiativeUpdates_IdempotencyKey(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	body := map[string]any{"health": "on_track", "body": "once"}
	r1 := e.must(201, e.do("POST", path, e.chen, body, "Idempotency-Key", "k-1"))
	r2 := e.must(201, e.do("POST", path, e.chen, body, "Idempotency-Key", "k-1"))
	if string(r1.body) != string(r2.body) || r2.header.Get("Idempotent-Replayed") != "true" {
		t.Fatalf("replay differs:\n%s\n%s", r1.body, r2.body)
	}
	if n := e.countRows(`SELECT count(*) FROM initiative_updates`); n != 1 {
		t.Fatalf("%d rows after a replayed post", n)
	}
	// Another caller with the same key gets its own post, not chen's stored body.
	r3 := e.must(201, e.do("POST", path, e.claude, body, "Idempotency-Key", "k-1"))
	if string(r3.body) == string(r1.body) || r3.header.Get("Idempotent-Replayed") == "true" {
		t.Fatal("a key was shared between callers")
	}
	if n := e.countRows(`SELECT count(*) FROM initiative_updates`); n != 2 {
		t.Fatalf("%d rows, want 2", n)
	}
	expectCode(t, e.do("POST", path, e.chen, map[string]any{"health": "off_track"}, "Idempotency-Key", "k-1"), 409, "idempotency_key_reused")
}

// A removed member or a deleted agent keeps the update with no author.
func TestInitiativeUpdates_AuthorClearedOnRemoval(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	dana := e.newHuman("dana", "dana@example.com", "member")
	danaTok, _ := e.newToken(dana.ID, tokenOpts{})
	e.must(201, e.do("POST", path, danaTok, map[string]any{"health": "on_track", "body": "dana"}))
	e.must(201, e.do("POST", path, e.claude, map[string]any{"health": "on_track", "body": "agent"}))
	e.must(204, e.do("DELETE", O+"/users/dana", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM initiative_updates WHERE body = 'dana' AND author_id IS NULL`); n != 1 {
		t.Fatalf("member removal left the author: %d", n)
	}
	e.must(204, e.do("DELETE", O+"/agents/claude", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM initiative_updates WHERE body = 'agent' AND author_id IS NULL`); n != 1 {
		t.Fatalf("agent delete left the author: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM initiative_updates`); n != 2 {
		t.Fatalf("updates lost: %d", n)
	}
}

// Deleting another person's update needs an org admin WITH an admin-scoped token.
func TestInitiativeUpdates_AdminDeleteNeedsAdminScope(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	var u tracker.InitiativeUpdate
	e.must(201, e.do("POST", path, e.claude, map[string]any{"health": "on_track"})).json(t, &u)
	writeOnly, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("DELETE", path+"/"+u.ID.String(), writeOnly, nil), 403, "forbidden")
	if n := e.countRows(`SELECT count(*) FROM initiative_updates`); n != 1 {
		t.Fatal("a write-scoped admin deleted another person's update")
	}
	e.must(204, e.do("DELETE", path+"/"+u.ID.String(), e.chen, nil))
}

func TestInitiativeUpdates_NoOpPatchEmitsNothing(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	var u tracker.InitiativeUpdate
	e.must(201, e.do("POST", path, e.chen, map[string]any{"health": "at_risk", "body": "same"})).json(t, &u)
	before := e.eventCount(events.InitiativeUpdateEdited)
	var got tracker.InitiativeUpdate
	e.must(200, e.do("PATCH", path+"/"+u.ID.String(), e.chen, map[string]any{"health": "at_risk", "body": "same"})).json(t, &got)
	if got.EditedAt != nil || e.eventCount(events.InitiativeUpdateEdited) != before {
		t.Fatalf("a no-op PATCH wrote or emitted: %+v", got)
	}
}

// Keyset paging with equal created_at: the (created_at, id) tie-break loses and repeats nothing.
func TestInitiativeUpdates_KeysetTieBreak(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Grow"})
	for i := 0; i < 5; i++ {
		if _, err := e.pool.Exec(t.Context(), `INSERT INTO initiative_updates (org_id, initiative_id, health, body, created_at) VALUES ($1, $2, 'on_track', $3, '2026-11-01T00:00:00Z')`,
			e.orgID, in.ID, fmt.Sprintf("t%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	path := O + "/initiatives/" + in.ID.String() + "/updates"
	seen := map[uuid.UUID]bool{}
	cursor := ""
	for pages := 0; pages < 10; pages++ {
		var pg page[tracker.InitiativeUpdate]
		q := "?limit=2"
		if cursor != "" {
			q += "&cursor=" + cursor
		}
		e.must(200, e.do("GET", path+q, e.chen, nil)).json(t, &pg)
		for _, u := range pg.Items {
			if seen[u.ID] {
				t.Fatalf("update %s repeated across pages", u.ID)
			}
			seen[u.ID] = true
		}
		if pg.NextCursor == nil {
			break
		}
		cursor = *pg.NextCursor
	}
	if len(seen) != 5 {
		t.Fatalf("paged %d of 5 updates", len(seen))
	}
}

// A team-limited token (T67) is no wider than its list: it posts on an initiative led by a listed team and on an
// org-level one, and a hidden lead team is the 404 of a missing initiative.
func TestInitiativeUpdates_LimitedToken(t *testing.T) {
	f := newTeamFixture(t)
	f.limitRestricted(t)
	e := f.e
	post := func(init string) resp {
		return e.do("POST", f.orgPath("/initiatives/"+init+"/updates"), f.restricted, map[string]any{"health": "on_track", "body": "limited"})
	}
	var mine tracker.InitiativeUpdate
	e.must(201, post(f.inits.orb.String())).json(t, &mine)
	e.must(201, post(f.inits.open.String()))
	expectCode(t, post(f.hidden["initiative"]), 404, "not_found")
	base := "/initiatives/" + f.hidden["initiative"] + "/updates/" + f.hidden["initiativeUpdate"]
	expectCode(t, e.do("GET", f.orgPath(base), f.restricted, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", f.orgPath(base), f.restricted, map[string]any{"body": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", f.orgPath(base), f.restricted, nil), 404, "not_found")
	// It edits and deletes its own update, and the hidden team's rows stayed.
	e.must(200, e.do("PATCH", f.orgPath("/initiatives/"+f.inits.orb.String()+"/updates/"+mine.ID.String()), f.restricted, map[string]any{"body": "edited"}))
	e.must(204, e.do("DELETE", f.orgPath("/initiatives/"+f.inits.orb.String()+"/updates/"+mine.ID.String()), f.restricted, nil))
	if n := e.countRows(`SELECT count(*) FROM initiative_updates WHERE id = $1`, uuid.MustParse(f.hidden["initiativeUpdate"])); n != 1 {
		t.Fatal("the hidden update changed")
	}
}
