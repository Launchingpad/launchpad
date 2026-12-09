package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/tracker"
)

// LAUN-271 (docs/internal/decisions-T99-initiatives.md): initiatives.

func (e *env) mkInitiative(token string, body map[string]any) tracker.Initiative {
	e.t.Helper()
	var in tracker.Initiative
	e.must(201, e.do("POST", O+"/initiatives", token, body)).json(e.t, &in)
	return in
}

func (e *env) patchInitiative(token string, id uuid.UUID, body map[string]any) tracker.Initiative {
	e.t.Helper()
	var in tracker.Initiative
	e.must(200, e.do("PATCH", O+"/initiatives/"+id.String(), token, body)).json(e.t, &in)
	return in
}

func (e *env) getInitiative(token string, id uuid.UUID) tracker.Initiative {
	e.t.Helper()
	var in tracker.Initiative
	e.must(200, e.do("GET", O+"/initiatives/"+id.String(), token, nil)).json(e.t, &in)
	return in
}

func (e *env) listInitiativesQ(token, q string) []tracker.Initiative {
	e.t.Helper()
	var p page[tracker.Initiative]
	e.must(200, e.do("GET", O+"/initiatives?"+q, token, nil)).json(e.t, &p)
	return p.Items
}

func initiativeNames(items []tracker.Initiative) string {
	n := make([]string, len(items))
	for i, in := range items {
		n[i] = in.Name
	}
	return strings.Join(n, ",")
}

func TestInitiatives_CRUD(t *testing.T) {
	e := newEnv(t)
	label := e.mkProjectLabel(e.chen, map[string]any{"name": "Goal"})
	in := e.mkInitiative(e.chen, map[string]any{"name": " Grow  ", "description": "d", "content": "body", "status": "active", "priority": 2,
		"owner": "me", "team": "ORB", "targetDate": "2027-03-31", "emoji": "\U0001F680", "labelIds": []string{label.ID.String()}})
	if in.Name != "Grow" || in.Status != "active" || in.Owner == nil || in.Owner.Username != "chen" || in.Team == nil || in.Team.Key != "ORB" ||
		in.TargetDate == nil || *in.TargetDate != "2027-03-31" || in.Emoji == nil || len(in.Labels) != 1 || in.Version != 1 ||
		in.PriorityLabel != "High" || in.Rollup.ProjectCount != 0 || in.ArchivedAt != nil {
		t.Fatalf("created %+v", in)
	}
	plain := e.mkInitiative(e.chen, map[string]any{"name": "Plain"})
	if plain.Status != "planned" || plain.Team != nil || plain.Owner != nil || plain.PriorityLabel != "No priority" {
		t.Fatalf("defaults %+v", plain)
	}

	// Validation.
	for name, body := range map[string]map[string]any{
		"empty name":     {"name": " "},
		"long name":      {"name": strings.Repeat("x", 256)},
		"bad status":     {"name": "x", "status": "done"},
		"bad priority":   {"name": "x", "priority": 9},
		"bad date":       {"name": "x", "targetDate": "soon"},
		"bad emoji":      {"name": "x", "emoji": "ab"},
		"unknown owner":  {"name": "x", "owner": "nobody"},
		"unknown team":   {"name": "x", "team": "ZZZ"},
		"unknown label":  {"name": "x", "labelIds": []string{uuid.NewString()}},
		"unknown proj":   {"name": "x", "projectIds": []string{uuid.NewString()}},
		"bad proj id":    {"name": "x", "projectIds": []string{"nope"}},
		"unknown field":  {"name": "x", "nope": 1},
		"unknown parent": {"name": "x", "parentId": uuid.NewString()},
		"bad parent id":  {"name": "x", "parentId": "nope"},
	} {
		if r := e.do("POST", O+"/initiatives", e.chen, body); r.status != 400 {
			t.Errorf("%s: status %d %s, want 400", name, r.status, r.body)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM initiatives`); n != 2 {
		t.Fatalf("a refused create left rows: %d", n)
	}

	// List and filters.
	if got := initiativeNames(e.listInitiativesQ(e.claude, "")); got != "Plain,Grow" {
		t.Fatalf("list %q", got)
	}
	for q, want := range map[string]string{
		"status=active": "Grow", "status=planned,active": "Plain,Grow", "owner=me": "", "owner=chen": "Grow", "owner=none": "Plain",
		"team=ORB": "Grow", "team=orb": "Grow", "team=ZZZ": "", "label=Goal": "Grow", "label=goal": "Grow", "label=" + label.ID.String(): "Grow",
		"query=gro": "Grow", "query=zzz": "",
	} {
		if got := initiativeNames(e.listInitiativesQ(e.claude, q)); got != want {
			t.Errorf("?%s = %q, want %q", q, got, want)
		}
	}
	if got := initiativeNames(e.listInitiativesQ(e.chen, "owner=me")); got != "Grow" {
		t.Errorf("owner=me as chen = %q", got)
	}
	expectCode(t, e.do("GET", O+"/initiatives?status=nope", e.claude, nil), 400, "validation_failed")
	expectCode(t, e.do("GET", O+"/initiatives?bogus=1", e.claude, nil), 400, "validation_failed")
	// Paging is keyset: one at a time, no repeat, no gap.
	var p1, p2 page[tracker.Initiative]
	e.must(200, e.do("GET", O+"/initiatives?limit=1", e.claude, nil)).json(t, &p1)
	if len(p1.Items) != 1 || p1.NextCursor == nil {
		t.Fatalf("page 1 %+v", p1)
	}
	e.must(200, e.do("GET", O+"/initiatives?limit=1&cursor="+*p1.NextCursor, e.claude, nil)).json(t, &p2)
	if len(p2.Items) != 1 || p2.NextCursor != nil || p2.Items[0].ID == p1.Items[0].ID {
		t.Fatalf("page 2 %+v", p2)
	}

	// An agent with write scope reads and cannot write (admin scope, T99 #14).
	e.must(200, e.do("GET", O+"/initiatives/"+in.ID.String(), e.claude, nil))
	expectCode(t, e.do("POST", O+"/initiatives", e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.claude, nil), 403, "insufficient_scope")
	expectCode(t, e.do("GET", O+"/initiatives/not-a-uuid", e.chen, nil), 404, "not_found")

	// Update: changes, version, events.
	before := e.eventCount(events.InitiativeUpdated)
	up := e.patchInitiative(e.chen, in.ID, map[string]any{"name": "Grow more", "status": "completed", "priority": nil, "owner": nil, "team": nil,
		"targetDate": nil, "emoji": nil, "description": "", "content": "zz-probe-value", "labelIds": []string{}, "version": 1})
	if up.Name != "Grow more" || up.Status != "completed" || up.Priority != nil || up.Owner != nil || up.Team != nil || up.TargetDate != nil ||
		up.Emoji != nil || len(up.Labels) != 0 || up.Version != 2 {
		t.Fatalf("updated %+v", up)
	}
	var payload, actor string
	if err := e.pool.QueryRow(t.Context(), `SELECT payload::text, actor_id::text FROM events WHERE type = 'initiative.updated' ORDER BY seq DESC LIMIT 1`).Scan(&payload, &actor); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"id"`, `"changes"`, `"version"`, "name", "status", "priority", "owner", "team", "targetDate", "emoji", "description", "content", "labels"} {
		if !strings.Contains(payload, want) {
			t.Errorf("payload %s lacks %s", payload, want)
		}
	}
	for _, bad := range []string{"Grow", "zz-probe-value", "completed", "Goal"} { // ids and field names only
		if strings.Contains(payload, bad) {
			t.Errorf("payload %s holds the value %q", payload, bad)
		}
	}
	// A stale version is 409; a no-op writes and emits nothing.
	expectCode(t, e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.chen, map[string]any{"name": "x", "version": 1}), 409, "version_conflict")
	e.must(200, e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.chen, map[string]any{"name": "Grow more", "labelIds": []string{}}))
	if got := e.eventCount(events.InitiativeUpdated); got != before+1 {
		t.Fatalf("updated events %d, want %d", got, before+1)
	}
	for name, body := range map[string]map[string]any{"null name": {"name": nil}, "null status": {"status": nil}, "null archived": {"archived": nil},
		"bad status": {"status": "x"}, "empty body unknown": {"parent": "x"}} {
		if r := e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.chen, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}

	// Archive and restore.
	arch := e.patchInitiative(e.chen, in.ID, map[string]any{"archived": true})
	if arch.ArchivedAt == nil {
		t.Fatal("not archived")
	}
	if got := initiativeNames(e.listInitiativesQ(e.chen, "")); got != "Plain" {
		t.Fatalf("archived is listed: %q", got)
	}
	if got := initiativeNames(e.listInitiativesQ(e.chen, "includeArchived=true")); got != "Grow more,Plain" && got != "Plain,Grow more" {
		t.Fatalf("includeArchived: %q", got)
	}
	e.getInitiative(e.claude, in.ID)
	if e.patchInitiative(e.chen, in.ID, map[string]any{"archived": false}).ArchivedAt != nil {
		t.Fatal("not restored")
	}

	// Delete: hard, 204; a repeat is 404; the event is the last of its transaction.
	e.must(204, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("GET", O+"/initiatives/"+in.ID.String(), e.chen, nil), 404, "not_found")
	if e.eventCount(events.InitiativeDeleted) != 1 || e.eventCount(events.InitiativeCreated) != 2 {
		t.Fatal("event counts")
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE seq > (SELECT max(seq) FROM events WHERE type = 'initiative.deleted')`); n != 0 {
		t.Fatal("initiative.deleted is not the last event")
	}
	if n := e.countRows(`SELECT count(*) FROM initiative_label_assignments`); n != 0 {
		t.Fatalf("assignments left: %d", n)
	}
	// Ids only in created and deleted.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'initiative.%' AND (payload::text LIKE '%Grow%' OR payload::text LIKE '%Plain%')`); n != 0 {
		t.Fatal("an initiative event holds a name")
	}
}

func TestInitiatives_IdempotencyKey(t *testing.T) {
	e := newEnv(t)
	body := map[string]any{"name": "Once"}
	a := e.must(201, e.do("POST", O+"/initiatives", e.chen, body, "Idempotency-Key", "init-1"))
	b := e.must(201, e.do("POST", O+"/initiatives", e.chen, body, "Idempotency-Key", "init-1"))
	var x, y tracker.Initiative
	a.json(t, &x)
	b.json(t, &y)
	if x.ID != y.ID || e.countRows(`SELECT count(*) FROM initiatives`) != 1 {
		t.Fatalf("a replay made a second initiative: %v %v", x.ID, y.ID)
	}
	// The scope check comes first: an agent with a key is still 403.
	expectCode(t, e.do("POST", O+"/initiatives", e.claude, body, "Idempotency-Key", "init-2"), 403, "insufficient_scope")
}

func TestInitiatives_ProjectsAndRollup(t *testing.T) {
	e := newEnv(t)
	p1 := e.createProject(e.chen, map[string]any{"name": "P one", "teams": []string{"ORB"}, "state": "started"})
	p2 := e.createProject(e.chen, map[string]any{"name": "P two", "teams": []string{"ORB"}, "state": "completed"})
	pc := e.createProject(e.chen, map[string]any{"name": "P cancelled", "teams": []string{"ORB"}, "state": "canceled"})
	pa := e.createProject(e.chen, map[string]any{"name": "P archived", "teams": []string{"ORB"}})
	loose := e.createProject(e.chen, map[string]any{"name": "Loose"})
	a, b, c := e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "a", "projectId": p1.ID}),
		e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "b", "projectId": p1.ID}),
		e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "c", "projectId": p1.ID})
	e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "d", "projectId": p2.ID})
	e.createIssue(e.chen, map[string]any{"team": "ORB", "title": "x", "projectId": pc.ID})
	e.must(200, e.do("PATCH", O+"/issues/"+a.Identifier, e.chen, map[string]any{"state": "Done"}))
	e.must(200, e.do("PATCH", O+"/issues/"+b.Identifier, e.chen, map[string]any{"state": "Canceled"}))
	_ = c
	testExec := func(sql string, args ...any) {
		if _, err := e.pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	testExec(`UPDATE projects SET archived_at = now() WHERE id = $1`, pa.ID)

	in := e.mkInitiative(e.chen, map[string]any{"name": "Roadmap", "projectIds": []string{p1.ID.String(), p2.ID.String(), pc.ID.String(), pa.ID.String()}})
	r := in.Rollup
	// The archived project is out; the canceled one counts in states, not in issues.
	if r.ProjectCount != 3 || r.States.Started != 1 || r.States.Completed != 1 || r.States.Canceled != 1 {
		t.Fatalf("rollup %+v", r)
	}
	if r.IssueCounts.Total != 4 || r.IssueCounts.Scope != 3 || r.IssueCounts.Done != 1 || r.IssueCounts.Canceled != 1 {
		t.Fatalf("issue counts %+v", r.IssueCounts)
	}
	// The same numbers in a list.
	if got := e.listInitiativesQ(e.claude, "")[0].Rollup; got != r {
		t.Fatalf("list rollup %+v != %+v", got, r)
	}

	// The project list: filters of GET /projects; archived only on request.
	listP := func(q string) string {
		var pg page[tracker.Project]
		e.must(200, e.do("GET", O+"/initiatives/"+in.ID.String()+"/projects?"+q, e.claude, nil)).json(t, &pg)
		names := make([]string, len(pg.Items))
		for i, p := range pg.Items {
			names[i] = p.Name
		}
		return strings.Join(names, ",")
	}
	if got := listP(""); len(strings.Split(got, ",")) != 3 || strings.Contains(got, "archived") || strings.Contains(got, "Loose") {
		t.Fatalf("projects %q", got)
	}
	if got := listP("includeArchived=true"); !strings.Contains(got, "P archived") {
		t.Fatalf("includeArchived %q", got)
	}
	if got := listP("state=started"); got != "P one" {
		t.Fatalf("state filter %q", got)
	}
	expectCode(t, e.do("GET", O+"/initiatives/"+uuid.NewString()+"/projects", e.claude, nil), 404, "not_found")

	// Add and remove: append semantics, repeats are no-ops, one event per real change.
	n := e.eventCount(events.InitiativeUpdated)
	got := e.patchInitiative(e.chen, in.ID, map[string]any{"addProjectIds": []string{loose.ID.String(), p1.ID.String()}})
	if got.Rollup.ProjectCount != 4 {
		t.Fatalf("after add: %+v", got.Rollup)
	}
	e.must(200, e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.chen, map[string]any{"addProjectIds": []string{loose.ID.String()}})) // no-op
	e.must(200, e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.chen, map[string]any{"removeProjectIds": []string{uuid.NewString()}}))
	if e.eventCount(events.InitiativeUpdated) != n+1 {
		t.Fatalf("events %d, want %d", e.eventCount(events.InitiativeUpdated), n+1)
	}
	var changes string
	if err := e.pool.QueryRow(t.Context(), `SELECT payload->>'changes' FROM events WHERE type = 'initiative.updated' ORDER BY seq DESC LIMIT 1`).Scan(&changes); err != nil || changes != `["projects"]` {
		t.Fatalf("changes %q %v", changes, err)
	}
	if strings.Contains(fmt.Sprint(e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'initiative.%' AND payload::text LIKE '%'||$1||'%'`, loose.ID.String())), "1") {
		t.Fatal("an event holds a project id")
	}
	if got := e.patchInitiative(e.chen, in.ID, map[string]any{"removeProjectIds": []string{loose.ID.String()}}); got.Rollup.ProjectCount != 3 {
		t.Fatalf("after remove: %+v", got.Rollup)
	}
	for name, body := range map[string]map[string]any{
		"both lists":      {"addProjectIds": []string{loose.ID.String()}, "removeProjectIds": []string{loose.ID.String()}},
		"unknown add":     {"addProjectIds": []string{uuid.NewString()}},
		"bad id":          {"addProjectIds": []string{"x"}},
		"bad remove id":   {"removeProjectIds": []string{"x"}},
		"too many to add": {"addProjectIds": make([]string, 101)},
	} {
		if r := e.do("PATCH", O+"/initiatives/"+in.ID.String(), e.chen, body); r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// A project in many initiatives; a project delete detaches it and touches nothing else.
	other := e.mkInitiative(e.chen, map[string]any{"name": "Other", "projectIds": []string{p1.ID.String()}})
	e.must(204, e.do("DELETE", O+"/projects/"+p1.ID.String(), e.chen, nil))
	if e.getInitiative(e.chen, other.ID).Rollup.ProjectCount != 0 || e.getInitiative(e.chen, in.ID).Rollup.ProjectCount != 2 {
		t.Fatal("a project delete did not detach")
	}
	// An initiative delete leaves the projects.
	e.must(204, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM projects WHERE id = ANY($1)`, []uuid.UUID{p2.ID, pc.ID, loose.ID}); n != 3 {
		t.Fatalf("projects after the initiative delete: %d", n)
	}
}

func TestInitiatives_Resources(t *testing.T) {
	e := newEnv(t)
	in := e.mkInitiative(e.chen, map[string]any{"name": "Res"})
	base := O + "/initiatives/" + in.ID.String() + "/resources"
	var r tracker.InitiativeResource
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": " Spec ", "url": " https://example.com/spec?a=1 "})).json(t, &r)
	if r.Label != "Spec" || r.URL == nil || *r.URL != "https://example.com/spec?a=1" || r.Document != nil {
		t.Fatalf("link %+v", r)
	}
	var doc struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(201, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "Plan doc"})).json(t, &doc)
	var dr tracker.InitiativeResource
	e.must(201, e.do("POST", base, e.chen, map[string]any{"documentId": doc.ID.String()})).json(t, &dr)
	if dr.Label != "Plan doc" || dr.Document == nil || dr.Document.ID != doc.ID || dr.URL != nil {
		t.Fatalf("document %+v", dr)
	}
	var list page[tracker.InitiativeResource]
	e.must(200, e.do("GET", base, e.claude, nil)).json(t, &list)
	if len(list.Items) != 2 || list.Items[0].ID != r.ID || list.NextCursor != nil {
		t.Fatalf("list %+v", list)
	}

	bad := map[string]map[string]any{
		"javascript":    {"label": "x", "url": "javascript:alert(1)"},
		"JAVASCRIPT":    {"label": "x", "url": "JavaScript:alert(1)"},
		"data":          {"label": "x", "url": "data:text/html,hi"},
		"ftp":           {"label": "x", "url": "ftp://example.com/a"},
		"no scheme":     {"label": "x", "url": "example.com/a"},
		"user info":     {"label": "x", "url": "https://user:pw@example.com/"},
		"no host":       {"label": "x", "url": "http://:80/"},
		"space inside":  {"label": "x", "url": "https://example.com/a b"},
		"newline":       {"label": "x", "url": "https://example.com/a\nb"},
		"zero width":    {"label": "x", "url": "https://exam​ple.com/"},
		"too long":      {"label": "x", "url": "https://example.com/" + strings.Repeat("a", 2100)},
		"no label":      {"url": "https://example.com/"},
		"empty label":   {"label": "  ", "url": "https://example.com/"},
		"long label":    {"label": strings.Repeat("x", 101), "url": "https://example.com/"},
		"rlo label":     {"label": "Design ‮gpj.exe", "url": "https://example.com/"},
		"newline label": {"label": "a\nb", "url": "https://example.com/"},
		"both":          {"label": "x", "url": "https://example.com/", "documentId": doc.ID.String()},
		"neither":       {"label": "x"},
		"unknown doc":   {"documentId": uuid.NewString()},
		"bad doc id":    {"documentId": "nope"},
	}
	for name, body := range bad {
		if res := e.do("POST", base, e.chen, body); res.status != 400 {
			t.Errorf("%s: %d %s, want 400", name, res.status, res.body)
		}
	}

	// Edit: a link takes label and url, a document label only.
	var up tracker.InitiativeResource
	e.must(200, e.do("PATCH", base+"/"+r.ID.String(), e.chen, map[string]any{"label": "Spec 2", "url": "http://example.org/x"})).json(t, &up)
	if up.Label != "Spec 2" || *up.URL != "http://example.org/x" {
		t.Fatalf("updated %+v", up)
	}
	expectCode(t, e.do("PATCH", base+"/"+dr.ID.String(), e.chen, map[string]any{"url": "https://example.com/"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+r.ID.String(), e.chen, map[string]any{"url": "javascript:x"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+r.ID.String(), e.chen, map[string]any{"label": nil}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+uuid.NewString(), e.chen, map[string]any{"label": "x"}), 404, "not_found")
	e.must(200, e.do("PATCH", base+"/"+dr.ID.String(), e.chen, map[string]any{"label": "Renamed doc"}))
	// Agents read, never write.
	expectCode(t, e.do("POST", base, e.claude, map[string]any{"label": "x", "url": "https://example.com/"}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", base+"/"+r.ID.String(), e.claude, map[string]any{"label": "x"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", base+"/"+r.ID.String(), e.claude, nil), 403, "insufficient_scope")

	// Each change is initiative.updated with "resources" (ids only), and bumps the version.
	if got := e.getInitiative(e.chen, in.ID).Version; got != 5 { // create 2, edit link, edit doc, + 0
		t.Fatalf("version %d", got)
	}
	var payload string
	if err := e.pool.QueryRow(t.Context(), `SELECT payload::text FROM events WHERE type = 'initiative.updated' ORDER BY seq DESC LIMIT 1`).Scan(&payload); err != nil ||
		!strings.Contains(payload, `"resources"`) || strings.Contains(payload, "example") || strings.Contains(payload, "Renamed") {
		t.Fatalf("payload %s %v", payload, err)
	}

	// A document delete removes its resource; a resource delete removes the row; the initiative delete removes all.
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM documents WHERE id = $1`, doc.ID); err != nil {
		t.Fatal(err)
	}
	if n := e.countRows(`SELECT count(*) FROM initiative_resources WHERE document_id IS NOT NULL`); n != 0 {
		t.Fatalf("a document delete left %d resource(s)", n)
	}
	e.must(204, e.do("DELETE", base+"/"+r.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", base+"/"+r.ID.String(), e.chen, nil), 404, "not_found")

	// The cap: 20 per initiative, then 409; concurrent creates cannot pass it.
	var wg sync.WaitGroup
	codes := make(chan int, 30)
	for i := 0; i < 30; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			res, err := e.request("POST", base, e.chen, map[string]any{"label": fmt.Sprint("L", i), "url": fmt.Sprintf("https://example.com/%d", i)})
			if err != nil {
				codes <- -1
				return
			}
			codes <- res.status
		}(i)
	}
	wg.Wait()
	close(codes)
	created, conflicts := 0, 0
	for c := range codes {
		switch c {
		case 201:
			created++
		case 409:
			conflicts++
		default:
			t.Errorf("unexpected status %d", c)
		}
	}
	total := e.countRows(`SELECT count(*) FROM initiative_resources WHERE initiative_id = $1`, in.ID)
	if total != 20 || created+conflicts != 30 {
		t.Fatalf("created %d conflicts %d total %d, want a cap of 20", created, conflicts, total)
	}
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "x", "url": "https://example.com/"}), 409, "conflict")
	e.must(204, e.do("DELETE", O+"/initiatives/"+in.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM initiative_resources`); n != 0 {
		t.Fatalf("resources left: %d", n)
	}
}

func TestInitiatives_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{}) // unpinned: a member of both orgs
	const A = "/api/v1/orgs/acme"
	var theirs tracker.Initiative
	e.must(201, e.do("POST", A+"/initiatives", tok, map[string]any{"name": "Theirs", "team": "ACM"})).json(t, &theirs)
	var theirProject tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "Acme P"})).json(t, &theirProject)
	var theirLabel tracker.ProjectLabel
	e.must(201, e.do("POST", A+"/project-labels", tok, map[string]any{"name": "TheirLabel"})).json(t, &theirLabel)
	var theirDoc struct {
		ID uuid.UUID `json:"id"`
	}
	e.must(201, e.do("POST", A+"/documents", tok, map[string]any{"title": "Acme doc"})).json(t, &theirDoc)
	mine := e.mkInitiative(tok, map[string]any{"name": "Mine"})

	// Another org's initiative in a path: 404 on every route.
	tp := O + "/initiatives/" + theirs.ID.String()
	expectCode(t, e.do("GET", tp, tok, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", tp, tok, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", tp, tok, nil), 404, "not_found")
	expectCode(t, e.do("GET", tp+"/projects", tok, nil), 404, "not_found")
	expectCode(t, e.do("GET", tp+"/resources", tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", tp+"/resources", tok, map[string]any{"label": "x", "url": "https://example.com/"}), 404, "not_found")
	// Another org's row in a body: 400, and nothing is written.
	expectCode(t, e.do("POST", O+"/initiatives", tok, map[string]any{"name": "X", "projectIds": []string{theirProject.ID.String()}}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/initiatives", tok, map[string]any{"name": "X", "team": "ACM"}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/initiatives", tok, map[string]any{"name": "X", "labelIds": []string{theirLabel.ID.String()}}), 400, "validation_failed")
	mp := O + "/initiatives/" + mine.ID.String()
	expectCode(t, e.do("PATCH", mp, tok, map[string]any{"addProjectIds": []string{theirProject.ID.String()}}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", mp, tok, map[string]any{"team": "ACM"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", mp, tok, map[string]any{"labelIds": []string{theirLabel.ID.String()}}), 400, "validation_failed")
	expectCode(t, e.do("POST", mp+"/resources", tok, map[string]any{"documentId": theirDoc.ID.String()}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM initiatives WHERE org_id = $1`, acmeID); n != 1 {
		t.Fatalf("acme initiatives %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM initiative_projects`) + e.countRows(`SELECT count(*) FROM initiative_resources`) +
		e.countRows(`SELECT count(*) FROM initiative_label_assignments`); n != 0 {
		t.Fatalf("a refused request left %d rows", n)
	}
	// Lists never mix.
	if got := initiativeNames(e.listInitiativesQ(tok, "")); got != "Mine" {
		t.Fatalf("orbit list %q", got)
	}
	if got := e.listInitiativesQ(tok, "team=ACM"); len(got) != 0 {
		t.Fatalf("team filter crossed orgs: %s", initiativeNames(got))
	}
	// The composite foreign keys refuse a cross-org row even if the service did not.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO initiative_projects (org_id, initiative_id, project_id) VALUES ($1, $2, $3)`, e.orgID, mine.ID, theirProject.ID); err == nil {
		t.Fatal("the database accepted a project of another org")
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE initiatives SET team_id = (SELECT id FROM teams WHERE org_id = $1 LIMIT 1) WHERE id = $2`, acmeID, mine.ID); err == nil {
		t.Fatal("the database accepted a team of another org")
	}
}

func TestInitiatives_TeamDeleteAndLead(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "LED", "name": "Lead"}))
	in := e.mkInitiative(e.chen, map[string]any{"name": "Led", "team": "LED"})
	expectCode(t, e.do("DELETE", O+"/teams/LED", e.chen, nil), 409, "team_in_use")
	// The initiative is untouched (never SET NULL: it would become org-wide).
	if got := e.getInitiative(e.chen, in.ID); got.Team == nil || got.Team.Key != "LED" {
		t.Fatalf("after the refused delete %+v", got)
	}
	e.patchInitiative(e.chen, in.ID, map[string]any{"team": nil})
	e.must(204, e.do("DELETE", O+"/teams/LED", e.chen, nil))
}

func TestInitiatives_OrgSwitch(t *testing.T) {
	e := newEnv(t)
	var org tracker.Org
	e.must(200, e.do("GET", O, e.claude, nil)).json(t, &org)
	if org.InitiativesEnabled {
		t.Fatal("initiatives are on by default")
	}
	expectCode(t, e.do("PATCH", O, e.claude, map[string]any{"initiativesEnabled": true}), 403, "insufficient_scope")
	e.must(200, e.do("PATCH", O, e.chen, map[string]any{"initiativesEnabled": true})).json(t, &org)
	if !org.InitiativesEnabled {
		t.Fatal("not on")
	}
	var changes string
	if err := e.pool.QueryRow(t.Context(), `SELECT payload->>'changes' FROM events WHERE type = 'org.updated' ORDER BY seq DESC LIMIT 1`).Scan(&changes); err != nil || changes != `["initiativesEnabled"]` {
		t.Fatalf("changes %q %v", changes, err)
	}
	n := e.eventCount("org.updated")
	e.must(200, e.do("PATCH", O, e.chen, map[string]any{"initiativesEnabled": true}))
	if e.eventCount("org.updated") != n {
		t.Fatal("a no-op emitted an event")
	}
	expectCode(t, e.do("PATCH", O, e.chen, map[string]any{"initiativesEnabled": nil}), 400, "validation_failed")
	// A display setting: the API is on either way.
	e.must(200, e.do("PATCH", O, e.chen, map[string]any{"initiativesEnabled": false}))
	e.must(200, e.do("GET", O+"/initiatives", e.claude, nil))
}

// A restricted member reads what T99 #12 and #13 say, and the all-teams member
// and the admin read more (so the checks of the samples can fail).
func TestInitiatives_RestrictedMember(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	// The all-teams member sees the secret initiative and a rollup of two projects.
	if got := initiativeNames(f.listInitiatives(f.member)); !strings.Contains(got, "Secret initiative") {
		t.Fatalf("the all-teams member does not see the secret initiative: %q", got)
	}
	if got := initiativeNames(f.listInitiatives(f.restricted)); strings.Contains(got, "Secret") || !strings.Contains(got, "Org roadmap") || !strings.Contains(got, "Orb initiative") {
		t.Fatalf("the restricted member sees %q", got)
	}
	open := f.inits.open.String()
	var asMember, asRestricted tracker.Initiative
	e.must(200, e.do("GET", f.orgPath("/initiatives/"+open), f.member, nil)).json(t, &asMember)
	e.must(200, e.do("GET", f.orgPath("/initiatives/"+open), f.restricted, nil)).json(t, &asRestricted)
	if asMember.Rollup.ProjectCount != 2 || asMember.Rollup.IssueCounts.Total != 2 {
		t.Fatalf("the all-teams member's rollup %+v, want two projects and two issues (the shared project's hidden-team issue and the ORB child in the hidden project)", asMember.Rollup)
	}
	if asRestricted.Rollup.ProjectCount != 1 || asRestricted.Rollup.IssueCounts.Total != 0 {
		t.Fatalf("the restricted member's rollup %+v", asRestricted.Rollup)
	}
	// No other number reveals the hidden project: the answer holds no hidden project id or name.
	body := e.do("GET", f.orgPath("/initiatives/"+open+"/projects"), f.restricted, nil).body
	if strings.Contains(string(body), f.hidden["project"]) || strings.Contains(string(body), "Hidden plan") {
		t.Fatalf("the project list names the hidden project: %s", body)
	}
	// A hidden initiative is 404 with the answer of a made-up one, for every read.
	for _, suffix := range []string{"", "/projects", "/resources"} {
		hid := e.do("GET", f.orgPath("/initiatives/"+f.hidden["initiative"]+suffix), f.restricted, nil)
		mad := e.do("GET", f.orgPath("/initiatives/"+uuid.NewString()+suffix), f.restricted, nil)
		if hid.status != 404 || mad.status != 404 || string(hid.body) != string(mad.body) {
			t.Errorf("%q: hidden %d %s, made-up %d %s", suffix, hid.status, hid.body, mad.status, mad.body)
		}
	}
	// The restricted member cannot write at all: 403 first, so no id is judged.
	for _, req := range []struct {
		method, path string
		body         any
	}{{"POST", "/initiatives", map[string]any{"name": "x"}}, {"PATCH", "/initiatives/" + f.hidden["initiative"], map[string]any{"name": "x"}},
		{"DELETE", "/initiatives/" + f.hidden["initiative"], nil}, {"POST", "/initiatives/" + f.hidden["initiative"] + "/resources", map[string]any{"label": "x", "url": "https://example.com/"}}} {
		if r := e.do(req.method, f.orgPath(req.path), f.restricted, req.body); r.status != 403 {
			t.Errorf("%s %s: %d %s, want 403", req.method, req.path, r.status, r.body)
		}
	}
	// Access change: when the member gains the lead team the initiative appears at once.
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO team_members (org_id, user_id, team_id) VALUES ($1, $2, $3)`, e.orgID, f.restrictedID, f.hidID); err != nil {
		t.Fatal(err)
	}
	if got := initiativeNames(f.listInitiatives(f.restricted)); !strings.Contains(got, "Secret initiative") {
		t.Fatalf("after the team was added: %q", got)
	}
	e.must(200, e.do("GET", f.orgPath("/initiatives/"+f.hidden["initiative"]), f.restricted, nil))
	// Moving an initiative to the hidden team makes it vanish from a member who cannot see that team.
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM team_members WHERE org_id = $1 AND user_id = $2 AND team_id = $3`, e.orgID, f.restrictedID, f.hidID); err != nil {
		t.Fatal(err)
	}
	e.patchInitiative(e.chen, f.inits.orb, map[string]any{"team": "HID"})
	if got := initiativeNames(f.listInitiatives(f.restricted)); strings.Contains(got, "Orb initiative") {
		t.Fatalf("a moved initiative is still listed: %q", got)
	}
}

func (f *teamFixture) listInitiatives(token string) []tracker.Initiative {
	var p page[tracker.Initiative]
	f.e.must(200, f.e.do("GET", f.orgPath("/initiatives?limit=200"), token, nil)).json(f.e.t, &p)
	return p.Items
}

// Events of an initiative carry the scope of its lead team (T99 #15) and a
// restricted member never reads the hidden team's.
func TestInitiatives_EventScope(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	base := f.eventSeq()
	in := e.mkInitiative(e.chen, map[string]any{"name": "Hidden goal", "team": "HID"})
	e.patchInitiative(e.chen, in.ID, map[string]any{"name": "Hidden goal 2"})
	e.must(201, e.do("POST", f.orgPath("/initiatives/"+in.ID.String()+"/resources"), e.chen, map[string]any{"label": "x", "url": "https://example.com/"}))
	orgLevel := e.mkInitiative(e.chen, map[string]any{"name": "Org goal"})
	// A move from ORB to HID: both teams hear of it (eitherScope).
	moved := e.mkInitiative(e.chen, map[string]any{"name": "Moving", "team": "ORB"})
	e.patchInitiative(e.chen, moved.ID, map[string]any{"team": "HID"})
	e.must(204, e.do("DELETE", f.orgPath("/initiatives/"+in.ID.String()), e.chen, nil))
	_ = orgLevel

	byID := map[string][]eventRow{}
	for _, r := range f.eventRows() {
		if r.seq > base && strings.HasPrefix(r.typ, "initiative.") {
			byID[r.typ] = append(byID[r.typ], r)
		}
	}
	for _, typ := range []string{events.InitiativeCreated, events.InitiativeUpdated, events.InitiativeDeleted} {
		if len(byID[typ]) == 0 {
			t.Fatalf("no %s event", typ)
		}
	}
	var hiddenSeqs, orgSeq []int64
	for _, rows := range byID {
		for _, r := range rows {
			switch {
			case r.scope == events.ScopeKindOrg:
				orgSeq = append(orgSeq, r.seq)
			case r.scope == events.ScopeKindAny && !r.visibleTo(f.orbID):
				hiddenSeqs = append(hiddenSeqs, r.seq)
			case r.scope == events.ScopeKindAny && r.visibleTo(f.orbID):
				// the move to HID: both teams hear of it; the create in ORB: one
				if want := map[string]int{events.InitiativeCreated: 1, events.InitiativeUpdated: 2}[r.typ]; len(r.teams) != want {
					t.Errorf("event %d %s: teams %v", r.seq, r.typ, r.teams)
				}
			default:
				t.Errorf("event %d %s: scope %s", r.seq, r.typ, r.scope)
			}
		}
	}
	if len(hiddenSeqs) < 4 || len(orgSeq) != 1 {
		t.Fatalf("hidden %v org %v", hiddenSeqs, orgSeq)
	}
	got := f.feedSeqs(f.restricted)
	for _, s := range hiddenSeqs {
		for _, g := range got {
			if g == s {
				t.Errorf("the restricted member read hidden event %d", s)
			}
		}
	}
	all := f.feedSeqs(f.member)
	for _, s := range hiddenSeqs {
		found := false
		for _, g := range all {
			found = found || g == s
		}
		if !found {
			t.Errorf("the all-teams member does not read event %d", s)
		}
	}
	// No payload holds a name, a URL or a project id.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'initiative.%' AND (payload::text ILIKE '%goal%' OR payload::text LIKE '%example.com%')`); n != 0 {
		t.Fatalf("%d event(s) hold text", n)
	}
	_ = http.StatusOK
}

// LAUN-387: ?initiative= on GET /projects and ?project= on GET /initiatives.
func TestInitiatives_ProjectFilters(t *testing.T) {
	e := newEnv(t)
	p1 := e.createProject(e.chen, map[string]any{"name": "In one", "teams": []string{"ORB"}})
	p2 := e.createProject(e.chen, map[string]any{"name": "In none", "teams": []string{"ORB"}})
	a := e.mkInitiative(e.chen, map[string]any{"name": "Alpha goal", "projectIds": []string{p1.ID.String()}})
	e.mkInitiative(e.chen, map[string]any{"name": "Beta goal"})

	var pp page[tracker.Project]
	e.must(200, e.do("GET", O+"/projects?initiative="+a.ID.String(), e.chen, nil)).json(t, &pp)
	if len(pp.Items) != 1 || pp.Items[0].ID != p1.ID {
		t.Fatalf("projects of the initiative: %+v", pp.Items)
	}
	e.must(200, e.do("GET", O+"/projects?initiative="+uuid.NewString(), e.chen, nil)).json(t, &pp)
	if len(pp.Items) != 0 {
		t.Fatalf("made-up initiative matched %+v", pp.Items)
	}
	e.must(400, e.do("GET", O+"/projects?initiative=nope", e.chen, nil)).errCode(t)

	if got := initiativeNames(e.listInitiativesQ(e.chen, "project="+p1.ID.String())); got != "Alpha goal" {
		t.Fatalf("initiatives of the project: %q", got)
	}
	if got := initiativeNames(e.listInitiativesQ(e.chen, "project="+p2.ID.String())); got != "" {
		t.Fatalf("project with no initiative: %q", got)
	}
	e.must(400, e.do("GET", O+"/initiatives?project=nope", e.chen, nil)).errCode(t)

	// Combined with a second filter, and across pages.
	p3 := e.createProject(e.chen, map[string]any{"name": "Second in one", "teams": []string{"ORB"}})
	e.patchInitiative(e.chen, a.ID, map[string]any{"addProjectIds": []string{p3.ID.String()}})
	e.must(200, e.do("GET", O+"/projects?initiative="+a.ID.String()+"&query=Second", e.chen, nil)).json(t, &pp)
	if len(pp.Items) != 1 || pp.Items[0].ID != p3.ID {
		t.Fatalf("initiative with query: %+v", pp.Items)
	}
	e.must(200, e.do("GET", O+"/projects?initiative="+a.ID.String()+"&query=nothing-like-it", e.chen, nil)).json(t, &pp)
	if len(pp.Items) != 0 {
		t.Fatalf("initiative with a query that matches none: %+v", pp.Items)
	}
	var first, second page[tracker.Project]
	e.must(200, e.do("GET", O+"/projects?limit=1&initiative="+a.ID.String(), e.chen, nil)).json(t, &first)
	if len(first.Items) != 1 || first.NextCursor == nil {
		t.Fatalf("first page %+v", first)
	}
	e.must(200, e.do("GET", O+"/projects?limit=1&initiative="+a.ID.String()+"&cursor="+*first.NextCursor, e.chen, nil)).json(t, &second)
	if len(second.Items) != 1 || second.Items[0].ID == first.Items[0].ID {
		t.Fatalf("second page %+v after %+v", second.Items, first.Items)
	}
}

// LAUN-387: another org's ids answer like a made-up id (empty 200).
func TestInitiatives_ProjectFiltersCrossOrgAndHidden(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme"
	var theirs tracker.Initiative
	e.must(201, e.do("POST", A+"/initiatives", tok, map[string]any{"name": "Theirs"})).json(t, &theirs)
	var theirProject tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "Acme P"})).json(t, &theirProject)
	e.must(200, e.do("PATCH", A+"/initiatives/"+theirs.ID.String(), tok, map[string]any{"addProjectIds": []string{theirProject.ID.String()}}))
	var pp page[tracker.Project]
	e.must(200, e.do("GET", O+"/projects?initiative="+theirs.ID.String(), tok, nil)).json(t, &pp)
	if len(pp.Items) != 0 {
		t.Fatalf("another org's initiative matched %+v", pp.Items)
	}
	if got := e.listInitiativesQ(tok, "project="+theirProject.ID.String()); len(got) != 0 {
		t.Fatalf("another org's project matched %s", initiativeNames(got))
	}

}

// A visible project of an initiative with a hidden lead team names no initiative to a member who cannot see that team.
func TestInitiatives_ProjectFilterHiddenLead(t *testing.T) {
	f := newTeamFixture(t)
	f.e.patchInitiative(f.e.chen, f.inits.secretID(), map[string]any{"addProjectIds": []string{f.plan.shared.String()}})
	shared := f.plan.shared.String()
	if got := initiativeNames(f.e.listInitiativesQ(f.restricted, "project="+shared)); strings.Contains(got, "Secret") || !strings.Contains(got, "Org roadmap") {
		t.Fatalf("restricted member, shared project: %q", got)
	}
	if got := initiativeNames(f.e.listInitiativesQ(f.member, "project="+shared)); !strings.Contains(got, "Secret initiative") {
		t.Fatalf("all-teams member, shared project: %q", got)
	}
	var pr page[tracker.Project]
	f.e.must(200, f.e.do("GET", f.orgPath("/projects?initiative="+f.hidden["initiative"]), f.restricted, nil)).json(t, &pr)
	if len(pr.Items) != 0 {
		t.Fatalf("hidden initiative matched %+v", pr.Items)
	}
	f.e.must(200, f.e.do("GET", f.orgPath("/projects?initiative="+f.inits.open.String()), f.restricted, nil)).json(t, &pr)
	if len(pr.Items) != 1 || pr.Items[0].ID != f.plan.shared {
		t.Fatalf("restricted member, org initiative: %+v", pr.Items)
	}
}
