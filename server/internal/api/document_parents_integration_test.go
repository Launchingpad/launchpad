package api

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/tracker"
)

// LAUN-302 (docs/internal/decisions-T100-document-parents.md): a document may
// belong to a team, an issue or a cycle. The hidden-team fixture of Test B
// (newTeamFixture) holds documents on the hidden team, issue and cycle.

func docIDs(t *testing.T, e *env, token, path string) []uuid.UUID {
	t.Helper()
	var page struct {
		Items []tracker.Document `json:"items"`
	}
	e.must(http.StatusOK, e.do("GET", path, token, nil)).json(t, &page)
	var out []uuid.UUID
	for _, d := range page.Items {
		out = append(out, d.ID)
	}
	return out
}

func TestDocumentParents_Visibility(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()
	hiddenSlugs := []string{f.plan.teamDocSlug, f.plan.issueDocSlug, f.plan.cycleDocSlug}
	hiddenIDs := map[string]uuid.UUID{}
	for _, slug := range hiddenSlugs {
		var d tracker.Document
		e.must(http.StatusOK, e.do("GET", f.orgPath("/documents/"+slug), e.chen, nil)).json(t, &d)
		hiddenIDs[slug] = d.ID
	}
	// The admin lists all three; the parent ids show on the row.
	adminList := docIDs(t, e, e.chen, f.orgPath("/documents?limit=200"))
	for slug, id := range hiddenIDs {
		if !slices.Contains(adminList, id) {
			t.Fatalf("the admin does not see %s", slug)
		}
	}
	var td tracker.Document
	e.must(http.StatusOK, e.do("GET", f.orgPath("/documents/"+f.plan.teamDocSlug), e.chen, nil)).json(t, &td)
	if td.TeamID == nil || *td.TeamID != f.hidID || td.ProjectID != nil || td.IssueID != nil || td.CycleID != nil {
		t.Fatalf("team doc parents: %+v", td)
	}

	// The restricted member: no list, no search, no filter, no read, no comment.
	for _, path := range []string{"/documents?limit=200", "/documents?limit=200&full=true", "/documents?limit=200&query=Hidden"} {
		got := docIDs(t, e, f.restricted, f.orgPath(path))
		for slug, id := range hiddenIDs {
			if slices.Contains(got, id) {
				t.Errorf("%s lists the hidden %s", path, slug)
			}
		}
	}
	for _, slug := range hiddenSlugs {
		e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+slug), f.restricted, nil))
		e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+hiddenIDs[slug].String()), f.restricted, nil))
		e.must(http.StatusNotFound, e.do("PATCH", f.orgPath("/documents/"+slug), f.restricted, map[string]any{"title": "x"}))
		e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+slug+"/comments"), f.restricted, nil))
		e.must(http.StatusNotFound, e.do("POST", f.orgPath("/documents/"+slug+"/comments"), f.restricted, map[string]any{"body": "hi"}))
	}
	// A comment of a hidden team's document is hidden by id too.
	var c tracker.Comment
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents/"+f.plan.teamDocSlug+"/comments"), e.chen, map[string]any{"body": "secret remark"})).json(t, &c)
	e.must(http.StatusNotFound, e.do("PATCH", f.orgPath("/comments/"+c.ID.String()), f.restricted, map[string]any{"body": "x"}))
	e.must(http.StatusNotFound, e.do("DELETE", f.orgPath("/comments/"+c.ID.String()), f.restricted, nil))

	// A hidden parent in a body or a filter is a 400, as a made-up id; another
	// org's is the same. Two parents are a 400.
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/documents"), f.restricted, map[string]any{"title": "t", "teamId": f.hidID.String()}))
	e.must(http.StatusBadRequest, e.do("POST", "/api/v1/orgs/elsewhere/documents", f.outsider, map[string]any{"title": "t", "teamId": f.hidID.String()}))
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/documents"), e.chen, map[string]any{"title": "t", "teamId": f.orbID.String(), "issueId": f.plan.hiddenIssueID.String()}))
	e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+f.plan.teamDocSlug), f.outsider, nil))

	// A document of a visible team, issue and cycle is listed for the restricted member.
	var orbCycle uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		VALUES ($1, $2, 1, now(), now() + interval '7 days') RETURNING id`, e.orgID, f.orbID).Scan(&orbCycle); err != nil {
		t.Fatal(err)
	}
	var visIssue tracker.Issue
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+f.visible), e.chen, nil)).json(t, &visIssue)
	mk := func(token string, body map[string]any) tracker.Document {
		var d tracker.Document
		e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents"), token, body)).json(t, &d)
		return d
	}
	dTeam := mk(f.restricted, map[string]any{"title": "orb team doc", "teamId": f.orbID.String()})
	dIssue := mk(f.restricted, map[string]any{"title": "orb issue doc", "issueId": visIssue.ID.String()})
	dCycle := mk(f.restricted, map[string]any{"title": "orb cycle doc", "cycleId": orbCycle.String()})
	for _, c := range []struct {
		filter string
		want   uuid.UUID
	}{{"team=" + f.orbID.String(), dTeam.ID}, {"issue=" + visIssue.ID.String(), dIssue.ID}, {"cycle=" + orbCycle.String(), dCycle.ID}} {
		got := docIDs(t, e, f.restricted, f.orgPath("/documents?"+c.filter))
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("filter %s: %v, want [%s]", c.filter, got, c.want)
		}
	}

	// Moving a document: set one parent, clear the other in the same request.
	e.must(http.StatusBadRequest, e.do("PATCH", f.orgPath("/documents/"+dTeam.ID.String()), e.chen, map[string]any{"cycleId": orbCycle.String()}))
	var moved tracker.Document
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/documents/"+dTeam.ID.String()), e.chen,
		map[string]any{"cycleId": orbCycle.String(), "teamId": nil})).json(t, &moved)
	if moved.TeamID != nil || moved.CycleID == nil || *moved.CycleID != orbCycle {
		t.Fatalf("moved: %+v", moved)
	}
	// Clearing the last parent makes it org-level.
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/documents/"+dTeam.ID.String()), e.chen, map[string]any{"cycleId": nil})).json(t, &moved)
	if moved.CycleID != nil || moved.TeamID != nil {
		t.Fatalf("cleared: %+v", moved)
	}
	// Moving a document to the hidden team: the readers before and after hear of it.
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/documents/"+dTeam.ID.String()), e.chen, map[string]any{"teamId": f.hidID.String()}))
	e.must(http.StatusNotFound, e.do("GET", f.orgPath("/documents/"+dTeam.ID.String()), f.restricted, nil))

	// Events: ids only, scoped to the team; the restricted member reads none of them.
	hiddenDocEvents := 0
	for _, r := range f.eventRows() {
		if r.typ != events.DocumentCreated && r.typ != events.DocumentUpdated {
			continue
		}
		var payload string
		if err := e.pool.QueryRow(ctx, `SELECT payload::text FROM events WHERE org_id = $1 AND seq = $2`, e.orgID, r.seq).Scan(&payload); err != nil {
			t.Fatal(err)
		}
		if slices.Contains(r.teams, f.hidID) {
			hiddenDocEvents++
			if r.visibleTo(f.orbID) {
				t.Errorf("event %d %s (%s) is visible to the restricted member", r.seq, r.typ, payload)
			}
		}
	}
	if hiddenDocEvents < 4 {
		t.Fatalf("want document events scoped to the hidden team, got %d", hiddenDocEvents)
	}
	for _, read := range []func(string) []int64{f.feedSeqs, f.streamSeqs} {
		for _, s := range read(f.restricted) {
			var typ, payload string
			if err := e.pool.QueryRow(ctx, `SELECT type, payload::text FROM events WHERE org_id = $1 AND seq = $2`, e.orgID, s).Scan(&typ, &payload); err != nil {
				t.Fatal(err)
			}
			for _, m := range []string{f.plan.teamDocSlug, f.plan.issueDocSlug, f.plan.cycleDocSlug, f.hidID.String()} {
				if containsStr(payload, m) {
					t.Fatalf("the restricted member read %s naming %s", typ, m)
				}
			}
		}
	}
}

func containsStr(s, sub string) bool { return strings.Contains(s, sub) }

// Parent deletes (decisions-T100 #2): an issue delete cascades its documents;
// a team or cycle that has a document is 409.
func TestDocumentParents_Deletes(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "doomed"})
	var d tracker.Document
	e.must(http.StatusCreated, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "issue doc", "issueId": is.ID.String()})).json(t, &d)
	if d.IssueID == nil || *d.IssueID != is.ID {
		t.Fatalf("issue doc: %+v", d)
	}
	e.must(http.StatusNoContent, e.do("DELETE", O+"/issues/"+is.Identifier, e.chen, nil))
	expectCode(t, e.do("GET", O+"/documents/"+d.ID.String(), e.chen, nil), 404, "not_found")
	if n := e.countRows(`SELECT count(*) FROM documents WHERE id = $1`, d.ID); n != 0 {
		t.Fatal("the issue's document stayed")
	}

	// A team with a document of its own.
	var team tracker.Team
	e.must(http.StatusCreated, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "DOC", "name": "Docs"})).json(t, &team)
	var td tracker.Document
	e.must(http.StatusCreated, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "team doc", "teamId": team.ID.String()})).json(t, &td)
	expectCode(t, e.do("DELETE", O+"/teams/DOC", e.chen, nil), 409, "team_in_use")
	if n := e.countRows(`SELECT count(*) FROM documents WHERE id = $1`, td.ID); n != 1 {
		t.Fatal("the team's document was lost")
	}

	// A team whose cycle has a document.
	var team2 tracker.Team
	e.must(http.StatusCreated, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "CYC", "name": "Cyc"})).json(t, &team2)
	var cyc uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		VALUES ($1, $2, 1, now(), now() + interval '7 days') RETURNING id`, e.orgID, team2.ID).Scan(&cyc); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusCreated, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "cycle doc", "cycleId": cyc.String()}))
	expectCode(t, e.do("DELETE", O+"/cycles/"+cyc.String(), e.chen, nil), 409, "cycle_in_use")
	expectCode(t, e.do("DELETE", O+"/teams/CYC", e.chen, nil), 409, "team_in_use")
}

// Org-level detach needs all teams (decisions-T100 #16); the delete texts are pinned.
func TestDocumentParents_Detach(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var d tracker.Document
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents"), f.restricted, map[string]any{"title": "orb doc", "teamId": f.orbID.String()})).json(t, &d)
	path := f.orgPath("/documents/" + d.ID.String())
	// The restricted member cannot make it org-level, and nothing changes.
	r := e.must(http.StatusForbidden, e.do("PATCH", path, f.restricted, map[string]any{"teamId": nil}))
	if !strings.Contains(string(r.body), "forbidden") || strings.Contains(string(r.body), "HID") {
		t.Fatalf("body %s", r.body)
	}
	e.must(http.StatusOK, e.do("GET", path, f.restricted, nil))
	// A move between visible parents is fine, for the restricted member too.
	var cyc uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		VALUES ($1, $2, 7, now(), now() + interval '7 days') RETURNING id`, e.orgID, f.orbID).Scan(&cyc); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusOK, e.do("PATCH", path, f.restricted, map[string]any{"teamId": nil, "cycleId": cyc.String()}))
	// An admin may detach; so may a member who sees all teams.
	e.must(http.StatusOK, e.do("PATCH", path, e.chen, map[string]any{"cycleId": nil}))
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/documents"), f.member, map[string]any{"title": "m doc", "teamId": f.orbID.String()})).json(t, &d)
	e.must(http.StatusOK, e.do("PATCH", f.orgPath("/documents/"+d.ID.String()), f.member, map[string]any{"teamId": nil}))
}

// The chat-service 409 keeps its text; the document guard has its own.
func TestDocumentParents_TeamDeleteTexts(t *testing.T) {
	e := newEnv(t)
	var team tracker.Team
	e.must(http.StatusCreated, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "TXT", "name": "Txt"})).json(t, &team)
	e.must(http.StatusCreated, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "d", "teamId": team.ID.String()}))
	r := e.must(http.StatusConflict, e.do("DELETE", O+"/teams/TXT", e.chen, nil))
	if !strings.Contains(string(r.body), "document(s)") || !strings.Contains(string(r.body), "move them to another parent first") {
		t.Fatalf("document text: %s", r.body)
	}
	src, err := os.ReadFile("../tracker/cycles.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "chat service(s); move or remove them first") {
		t.Fatal("the chat-service 409 text changed")
	}
}
