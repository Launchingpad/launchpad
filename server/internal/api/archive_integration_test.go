package api

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"devops/internal/tracker"
)

// LAUN-257 (decisions-T80): manual archive and restore, the archive list and
// the two team settings through the API.

func TestArchive_ManualFlowAndList(t *testing.T) {
	e := newEnv(t)
	done := e.createIssue(e.chen, map[string]any{"title": "finished thing", "state": "Done"})
	open := e.createIssue(e.chen, map[string]any{"title": "open thing"})
	base := O + "/issues/" + done.Identifier

	// An open issue cannot be archived.
	expectCode(t, e.do("POST", O+"/issues/"+open.Identifier+"/archive", e.chen, nil), 400, "validation_failed")

	var got tracker.Issue
	e.must(200, e.do("POST", base+"/archive", e.chen, nil)).json(t, &got)
	if got.ArchivedAt == nil {
		t.Fatal("archivedAt is empty")
	}
	// A repeat: no new version, no new event.
	n := e.eventCount("issue.updated")
	var again tracker.Issue
	e.must(200, e.do("POST", base+"/archive", e.chen, nil)).json(t, &again)
	if again.Version != got.Version || e.eventCount("issue.updated") != n {
		t.Fatal("a repeated archive changed the issue")
	}

	// The default list hides it; archived=true lists it (and only archived ones), with title search.
	var page struct{ Items []tracker.Issue }
	e.must(200, e.do("GET", O+"/issues?team=ORB&archived=true", e.chen, nil)).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != done.ID {
		t.Fatalf("archive list: %+v", page.Items)
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&archived=true&query=nomatch", e.chen, nil)).json(t, &page)
	if len(page.Items) != 0 {
		t.Fatalf("search found %d", len(page.Items))
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&archived=true&query=finished", e.chen, nil)).json(t, &page)
	if len(page.Items) != 1 {
		t.Fatalf("search found %d", len(page.Items))
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB", e.chen, nil)).json(t, &page)
	for _, it := range page.Items {
		if it.ID == done.ID {
			t.Fatal("the default list holds an archived issue")
		}
	}
	expectCode(t, e.do("GET", O+"/issues?archived=maybe", e.chen, nil), 400, "validation_failed")

	// Restore; the timeline shows both rows.
	e.must(200, e.do("POST", base+"/unarchive", e.chen, nil)).json(t, &got)
	if got.ArchivedAt != nil {
		t.Fatal("still archived")
	}
	var act struct{ Items []tracker.Activity }
	e.must(200, e.do("GET", base+"/activity", e.chen, nil)).json(t, &act)
	kinds := map[string]bool{}
	for _, a := range act.Items {
		kinds[a.Kind] = true
	}
	if !kinds["archived"] || !kinds["unarchived"] {
		t.Fatalf("timeline kinds %v", kinds)
	}
	// A read-only token cannot write.
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("POST", base+"/archive", ro, nil), 403, "insufficient_scope")
}

func TestArchive_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit", "state": "Done"})
	for _, op := range []string{"archive", "unarchive"} {
		expectCode(t, e.do("POST", "/api/v1/orgs/acme/issues/"+is.ID.String()+"/"+op, tok, nil), 404, "not_found")
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE archived_at IS NOT NULL`); n != 0 {
		t.Fatalf("%d archived", n)
	}
}

func TestTeamAutomationSettings_PatchAndRead(t *testing.T) {
	e := newEnv(t)
	var tm tracker.Team
	e.must(200, e.do("GET", O+"/teams/ORB", e.chen, nil)).json(t, &tm)
	if tm.AutoCloseDays != nil || tm.AutoArchiveMonths != nil {
		t.Fatal("not off by default")
	}
	expectCode(t, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoCloseDays": 45}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoArchiveMonths": 13}), 400, "validation_failed")
	e.must(200, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoCloseDays": 60, "autoArchiveMonths": 6})).json(t, &tm)
	if tm.AutoCloseDays == nil || *tm.AutoCloseDays != 60 || tm.AutoArchiveMonths == nil || *tm.AutoArchiveMonths != 6 {
		t.Fatalf("%+v", tm)
	}
	e.must(200, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoCloseDays": nil})).json(t, &tm)
	if tm.AutoCloseDays != nil || tm.AutoArchiveMonths == nil {
		t.Fatalf("null did not turn only the close setting off: %+v", tm)
	}
	// Admin scope, as for every team setting.
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("PATCH", O+"/teams/ORB", ro, map[string]any{"autoCloseDays": 30}), 403, "insufficient_scope")
	// The event names the field, never the value.
	var raw string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload::text FROM events WHERE type = 'team.updated' ORDER BY seq DESC LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	// A uuid in the payload can hold the text "60": look for the number as a whole word.
	if !strings.Contains(raw, "autoCloseDays") || regexp.MustCompile(`\b60\b`).MatchString(raw) {
		t.Fatalf("payload %s", raw)
	}
}

// decisions-T80 #12: an archived issue is read-only (409, restore it first); a comment is allowed and
// does not move it in the archive view, which is ordered by archive time.
func TestArchive_ReadOnlyAndOrder(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "first archived", "state": "Done"})
	b := e.createIssue(e.chen, map[string]any{"title": "second archived", "state": "Done"})
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/archive", e.chen, nil))
	e.must(200, e.do("POST", O+"/issues/"+b.Identifier+"/archive", e.chen, nil))
	expectCode(t, e.do("PATCH", O+"/issues/"+a.Identifier, e.chen, map[string]any{"title": "edit"}), 409, "conflict")
	expectCode(t, e.do("PATCH", O+"/issues/"+a.Identifier, e.chen, map[string]any{"state": "Backlog"}), 409, "conflict")
	e.must(201, e.do("POST", O+"/issues/"+a.Identifier+"/comments", e.chen, map[string]any{"body": "still allowed"}))
	// Even a later updated_at on the first does not reorder the archive view.
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET updated_at = now() + interval '1 hour' WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}
	var page struct {
		Items      []tracker.Issue
		NextCursor *string
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&archived=true&limit=1", e.chen, nil)).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != b.ID || page.NextCursor == nil {
		t.Fatalf("first page %+v", page.Items)
	}
	e.must(200, e.do("GET", O+"/issues?team=ORB&archived=true&limit=1&cursor="+*page.NextCursor, e.chen, nil)).json(t, &page)
	if len(page.Items) != 1 || page.Items[0].ID != a.ID {
		t.Fatalf("second page %+v", page.Items)
	}
	expectCode(t, e.do("GET", O+"/issues?orderBy=archivedAt", e.chen, nil), 400, "validation_failed")
	// updatedBefore is an upper bound on updatedAt.
	e.must(200, e.do("GET", O+"/issues?team=ORB&updatedBefore=2000-01-01", e.chen, nil)).json(t, &page)
	if len(page.Items) != 0 {
		t.Fatalf("updatedBefore matched %d", len(page.Items))
	}
	// Restore, then the edit works again.
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/unarchive", e.chen, nil))
	e.must(200, e.do("PATCH", O+"/issues/"+a.Identifier, e.chen, map[string]any{"title": "edit"}))
}

// A bulk update of an archived issue fails for that issue only, with the 409 code (decisions-T80 #20).
func TestArchive_BulkUpdateIsPerIssueConflict(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "archived", "state": "Done"})
	b := e.createIssue(e.chen, map[string]any{"title": "live"})
	e.must(200, e.do("POST", O+"/issues/"+a.Identifier+"/archive", e.chen, nil))
	res, _ := e.bulk(e.chen, []string{a.Identifier, b.Identifier}, map[string]any{"priority": 2})
	if len(res.Items) != 2 || res.Items[0].Status != tracker.BatchFailed || res.Items[0].Code != "conflict" || res.Items[1].Status != tracker.BatchUpdated {
		t.Fatalf("items %+v", res.Items)
	}
}
