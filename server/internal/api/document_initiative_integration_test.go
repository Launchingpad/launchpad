package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-382 (docs/internal/decisions-T135-document-initiative-parent.md): a
// document may belong to an initiative. It is visible when the initiative has
// no lead team or the caller sees the lead team (T99 #12).
func TestDocumentInitiativeParent(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()
	mkInit := func(name string, team *uuid.UUID) uuid.UUID {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO initiatives (org_id, name, team_id) VALUES ($1, $2, $3) RETURNING id`,
			e.orgID, name, team).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	hidInit := mkInit("hidden goal", &f.hidID)
	orbInit := mkInit("orb goal", &f.orbID)
	orgInit := mkInit("org goal", nil)

	mk := func(token string, init uuid.UUID, title string) tracker.Document {
		var d tracker.Document
		e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents"), token, map[string]any{"title": title, "initiativeId": init.String()})).json(t, &d)
		if d.InitiativeID == nil || *d.InitiativeID != init || d.ProjectID != nil || d.TeamID != nil {
			t.Fatalf("parents: %+v", d)
		}
		return d
	}
	dHid := mk(e.chen, hidInit, "hidden initiative doc")
	dOrb := mk(f.restricted, orbInit, "orb initiative doc")
	dOrg := mk(f.restricted, orgInit, "org initiative doc")

	// The restricted member: the hidden initiative's document is absent and 404; the others are listed.
	got := docIDs(t, e, f.restricted, f.orgPath("/documents?limit=200"))
	if slices.Contains(got, dHid.ID) || !slices.Contains(got, dOrb.ID) || !slices.Contains(got, dOrg.ID) {
		t.Fatalf("restricted list: %v", got)
	}
	e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+dHid.ID.String()), f.restricted, nil))
	e.must(http.StatusNotFound, e.do("PATCH", f.orgPath("/documents/"+dHid.ID.String()), f.restricted, map[string]any{"title": "x"}))
	e.must(http.StatusNotFound, e.do("POST", f.orgPath("/documents/"+dHid.ID.String()+"/comments"), f.restricted, map[string]any{"body": "hi"}))
	// The admin reads it and the filter finds it.
	if g := docIDs(t, e, e.chen, f.orgPath("/documents?initiative="+hidInit.String())); len(g) != 1 || g[0] != dHid.ID {
		t.Fatalf("admin filter: %v", g)
	}
	if g := docIDs(t, e, f.restricted, f.orgPath("/documents?initiative="+orgInit.String())); len(g) != 1 || g[0] != dOrg.ID {
		t.Fatalf("org-level initiative filter: %v", g)
	}

	// A hidden initiative in a body or a query is a 400, as a made-up id.
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/documents"), f.restricted, map[string]any{"title": "t", "initiativeId": hidInit.String()}))
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/documents"), f.restricted, map[string]any{"title": "t", "initiativeId": uuid.NewString()}))
	e.must(http.StatusBadRequest, e.do("GET", f.orgPath("/documents?initiative="+hidInit.String()), f.restricted, nil))
	e.must(http.StatusBadRequest, e.do("PATCH", f.orgPath("/documents/"+dOrb.ID.String()), f.restricted, map[string]any{"initiativeId": hidInit.String()}))
	// Two parents are a 400; moving needs the other parent cleared.
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/documents"), e.chen, map[string]any{"title": "t", "initiativeId": orbInit.String(), "teamId": f.orbID.String()}))
	var moved tracker.Document
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/documents/"+dOrb.ID.String()), e.chen,
		map[string]any{"teamId": f.orbID.String(), "initiativeId": nil})).json(t, &moved)
	if moved.InitiativeID != nil || moved.TeamID == nil {
		t.Fatalf("moved: %+v", moved)
	}

	// Cross-org: another org's admin cannot read it, and its initiative id is a 400 in a body.
	e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+dHid.ID.String()), f.outsider, nil))
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/elsewhere/documents", f.outsider, map[string]any{"title": "t", "initiativeId": orgInit.String()}))
	e.must(http.StatusBadRequest, e.do("GET", "/api/v1/orgs/elsewhere/documents?initiative="+orgInit.String(), f.outsider, nil))

	// Events: ids only, the hidden initiative's document reaches nobody who cannot see its lead team.
	var payload string
	if err := e.pool.QueryRow(ctx, `SELECT payload::text FROM events WHERE org_id = $1 AND type = 'document.created' AND entity_id = $2`, e.orgID, dHid.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, hidInit.String()) || strings.Contains(payload, "hidden initiative doc") {
		t.Fatalf("payload %s", payload)
	}
	var scope string
	if err := e.pool.QueryRow(ctx, `SELECT scope FROM events WHERE org_id = $1 AND type = 'document.created' AND entity_id = $2`, e.orgID, dHid.ID).Scan(&scope); err != nil {
		t.Fatal(err)
	}
	if scope == "org" {
		t.Fatalf("scope %s", scope)
	}

	// The initiative delete is refused while a document hangs on it; nothing is lost.
	e.must(http.StatusConflict, e.do("DELETE", f.orgPath("/initiatives/"+hidInit.String()), e.chen, nil))
	e.must(http.StatusOK, e.do("GET", f.orgPath("/documents/"+dHid.ID.String()), e.chen, nil))
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/documents/"+dHid.ID.String()), e.chen, map[string]any{"initiativeId": nil}))
	e.must(http.StatusNoContent, e.do("DELETE", f.orgPath("/initiatives/"+hidInit.String()), e.chen, nil))
}

// LAUN-382: every reader of a hidden initiative's document answers like a missing one, the lead team
// decides live, the event goes to exactly that team, and the lead team cannot be deleted.
func TestDocumentInitiativeParent_Hidden(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()
	var init uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO initiatives (org_id, name, team_id) VALUES ($1, 'sealed goal', $2) RETURNING id`, e.orgID, f.hidID).Scan(&init); err != nil {
		t.Fatal(err)
	}
	var d tracker.Document
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents"), e.chen,
		map[string]any{"title": "zebrafoxtrot plan", "content": "zebrafoxtrot body text", "initiativeId": init.String()})).json(t, &d)
	var c tracker.Comment
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents/"+d.ID.String()+"/comments"), e.chen, map[string]any{"body": "zebrafoxtrot remark"})).json(t, &c)
	base := f.orgPath("/documents/" + d.ID.String())

	// Search: the admin finds it; the restricted member gets no hit, snippet or id.
	if r := e.must(http.StatusOK, e.do("GET", f.orgPath("/search?q=zebrafoxtrot"), e.chen, nil)); !strings.Contains(string(r.body), d.ID.String()) {
		t.Fatalf("the admin does not find the document: %s", r.body)
	}
	r := e.must(http.StatusOK, e.do("GET", f.orgPath("/search?q=zebrafoxtrot"), f.restricted, nil))
	for _, leak := range []string{d.ID.String(), c.ID.String(), "zebrafoxtrot", d.Slug} {
		if strings.Contains(string(r.body), leak) {
			t.Fatalf("search leaks %q: %s", leak, r.body)
		}
	}
	// Comment list, versions, one version and the subscription: 404 like a made-up document.
	for _, rt := range []struct{ method, path string }{
		{"GET", "/comments"}, {"GET", "/versions"}, {"GET", "/versions/1"},
		{"GET", "/subscription"}, {"PUT", "/subscription"}, {"DELETE", "/subscription"},
	} {
		e.must(http.StatusNotFound, e.do(rt.method, base+rt.path, f.restricted, map[string]any{}))
	}

	// The event goes to exactly the lead team, never org or another team.
	var scope string
	var teams []uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT scope, team_ids FROM events WHERE org_id = $1 AND type = 'document.created' AND entity_id = $2`, e.orgID, d.ID).Scan(&scope, &teams); err != nil {
		t.Fatal(err)
	}
	if scope != "any" || len(teams) != 1 || teams[0] != f.hidID {
		t.Fatalf("event scope %s %v, want any [%s]", scope, teams, f.hidID)
	}

	// The lead team decides live: moving the initiative to a team the member sees shows the document at once.
	if _, err := e.pool.Exec(ctx, `UPDATE initiatives SET team_id = $2 WHERE org_id = $1 AND id = $3`, e.orgID, f.orbID, init); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusOK, e.do("GET", base, f.restricted, nil))
	if _, err := e.pool.Exec(ctx, `UPDATE initiatives SET team_id = $2 WHERE org_id = $1 AND id = $3`, e.orgID, f.hidID, init); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusNotFound, e.do("GET", base, f.restricted, nil))

	// A lead-team initiative keeps its team: the team delete is refused.
	var lead tracker.Team
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/teams"), e.chen, map[string]any{"key": "LED", "name": "Lead"})).json(t, &lead)
	var li uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO initiatives (org_id, name, team_id) VALUES ($1, 'led goal', $2) RETURNING id`, e.orgID, lead.ID).Scan(&li); err != nil {
		t.Fatal(err)
	}
	expectCode(t, e.do("DELETE", f.orgPath("/teams/LED"), e.chen, nil), 409, "team_in_use")
	e.must(http.StatusNoContent, e.do("DELETE", f.orgPath("/initiatives/"+li.String()), e.chen, nil))
	e.must(http.StatusNoContent, e.do("DELETE", f.orgPath("/teams/LED"), e.chen, nil))
}
