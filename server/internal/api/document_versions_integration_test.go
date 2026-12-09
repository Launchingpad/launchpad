package api

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"devops/internal/tracker"
)

// LAUN-303 (decisions-T117-document-history.md).

type docVersionList struct {
	Items []tracker.DocumentVersion `json:"items"`
}

func (e *env) docVersions(token, ref string) []tracker.DocumentVersion {
	e.t.Helper()
	var l docVersionList
	e.must(200, e.do("GET", O+"/documents/"+ref+"/versions", token, nil)).json(e.t, &l)
	return l.Items
}

func (e *env) docPatch(token, ref string, body map[string]any) {
	e.t.Helper()
	e.must(200, e.do("PATCH", O+"/documents/"+ref, token, body))
}

func TestDocumentVersions_RecordFoldRestore(t *testing.T) {
	var clock atomic.Pointer[time.Time]
	start := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clock.Store(&start)
	e := newEnvWith(t, envOpts{now: func() time.Time { return *clock.Load() }})
	advance := func(d time.Duration) { n := clock.Load().Add(d); clock.Store(&n) }

	var d tracker.Document
	e.must(201, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "Plan", "content": "v1 secret text"})).json(t, &d)
	if vs := e.docVersions(e.chen, d.Slug); len(vs) != 1 || vs[0].Author == nil || vs[0].Author.Username != "chen" || vs[0].Content != nil {
		t.Fatalf("a created document has one version, no text in the list: %+v", vs)
	}
	advance(time.Minute)
	e.docPatch(e.chen, d.Slug, map[string]any{"content": "v2 text"})
	if vs := e.docVersions(e.chen, d.Slug); len(vs) != 1 {
		t.Fatalf("a quick edit by the same author folds: %d", len(vs))
	}
	e.docPatch(e.claude, d.Slug, map[string]any{"content": "v3 text"}) // another author: a new row
	advance(4 * time.Minute)
	e.docPatch(e.claude, d.Slug, map[string]any{"content": "v4 text", "title": "Plan B"}) // after the window: a new row
	vs := e.docVersions(e.chen, d.Slug)
	if len(vs) != 3 || vs[0].Title != "Plan B" || vs[2].Title != "Plan" {
		t.Fatalf("want 3 versions, got %+v", vs)
	}
	var got tracker.DocumentVersion
	e.must(200, e.do("GET", O+"/documents/"+d.Slug+"/versions/"+vs[2].ID.String(), e.chen, nil)).json(t, &got)
	if got.Content == nil || *got.Content != "v2 text" {
		t.Fatalf("oldest version holds the folded text: %+v", got)
	}

	// A restore is a normal update and adds a NEW version (never folds).
	var d2 tracker.Document
	e.must(200, e.do("POST", O+"/documents/"+d.Slug+"/versions/"+vs[2].ID.String()+"/restore", e.claude, nil)).json(t, &d2)
	if d2.Content != "v2 text" || d2.Title != "Plan" || d2.Version <= 1 {
		t.Fatalf("restore: %+v", d2)
	}
	vs = e.docVersions(e.chen, d.Slug)
	if len(vs) != 4 {
		t.Fatalf("restore adds a version: %d", len(vs))
	}
	e.must(200, e.do("POST", O+"/documents/"+d.Slug+"/versions/"+vs[0].ID.String()+"/restore", e.claude, nil))
	if n := len(e.docVersions(e.chen, d.Slug)); n != 4 {
		t.Fatalf("a no-op restore added a version: %d", n)
	}

	// Events carry ids only, never the text.
	if n := e.countRows(`SELECT count(*) FROM events WHERE payload::text ~ 'v[1-4] (secret )?text'`); n != 0 {
		t.Fatalf("document text leaked into %d events", n)
	}
	expectCode(t, e.do("GET", O+"/documents/"+d.Slug+"/versions/not-a-uuid", e.chen, nil), 404, "not_found")
	other := e.createDocument(e.chen, "Other")
	ov := e.docVersions(e.chen, other.Slug)[0]
	expectCode(t, e.do("GET", O+"/documents/"+d.Slug+"/versions/"+ov.ID.String(), e.chen, nil), 404, "not_found")

	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	e.docVersions(ro, d.Slug)
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/versions/"+vs[3].ID.String()+"/restore", ro, nil), 403, "insufficient_scope")

	// Clear history: admin scope only; the newest row stays.
	expectCode(t, e.do("DELETE", O+"/documents/"+d.Slug+"/versions", e.claude, nil), 403, "insufficient_scope")
	e.must(204, e.do("DELETE", O+"/documents/"+d.Slug+"/versions", e.chen, nil))
	if vs = e.docVersions(e.chen, d.Slug); len(vs) != 1 {
		t.Fatalf("clear keeps the newest: %d", len(vs))
	}
}

func TestDocumentVersions_ImportedDocumentKeepsPriorText(t *testing.T) {
	e := newEnv(t)
	d := e.createDocument(e.chen, "Imported")
	if _, err := e.pool.Exec(t.Context(), `DELETE FROM document_versions WHERE document_id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(t.Context(), `UPDATE documents SET content = 'imported body' WHERE id = $1`, d.ID); err != nil {
		t.Fatal(err)
	}
	e.docPatch(e.chen, d.Slug, map[string]any{"content": "edited body"})
	vs := e.docVersions(e.chen, d.Slug)
	if len(vs) != 2 || vs[1].Author != nil {
		t.Fatalf("the replaced text is kept first, author unknown: %+v", vs)
	}
}

func TestDocumentVersions_PruneCountAndSize(t *testing.T) {
	var clock atomic.Pointer[time.Time]
	start := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clock.Store(&start)
	e := newEnvWith(t, envOpts{now: func() time.Time { return *clock.Load() }})
	d := e.createDocument(e.chen, "Prune")
	if _, err := e.pool.Exec(t.Context(), `
INSERT INTO document_versions (org_id, document_id, title, content, created_at)
SELECT $1, $2, 'Prune', 'old ' || g, $3::timestamptz - (g || ' hours')::interval FROM generate_series(1, 60) g`,
		e.orgID, d.ID, start); err != nil {
		t.Fatal(err)
	}
	n := start.Add(time.Hour)
	clock.Store(&n)
	e.docPatch(e.chen, d.Slug, map[string]any{"content": "newest"})
	if vs := e.docVersions(e.chen, d.Slug); len(vs) != 50 {
		t.Fatalf("count cap: %d", len(vs))
	}
	big := strings.Repeat("x", 150_000)
	for i := 0; i < 20; i++ {
		m := n.Add(time.Duration(i+1) * time.Hour)
		clock.Store(&m)
		e.docPatch(e.chen, d.Slug, map[string]any{"content": big + string(rune('a'+i))})
	}
	vs := e.docVersions(e.chen, d.Slug)
	total := 0
	for _, v := range vs {
		total += v.SizeBytes
	}
	if total > 2<<20+200_000 || len(vs) < 2 {
		t.Fatalf("size cap: %d rows, %d bytes", len(vs), total)
	}
	var top tracker.DocumentVersion
	e.must(200, e.do("GET", O+"/documents/"+d.Slug+"/versions/"+vs[0].ID.String(), e.chen, nil)).json(t, &top)
	if top.Content == nil || !strings.HasSuffix(*top.Content, "t") {
		t.Fatalf("the newest version survives")
	}
}

func TestDocumentVersions_CrossOrg(t *testing.T) {
	e := newEnv(t)
	d := e.createDocument(e.chen, "orbit secret")
	vs := e.docVersions(e.chen, d.Slug)
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, e.user("chen").ID, "admin")
	tok, _ := e.newToken(e.user("chen").ID, tokenOpts{})
	A := "/api/v1/orgs/acme"
	expectCode(t, e.do("GET", A+"/documents/"+d.ID.String()+"/versions", tok, nil), 404, "not_found")
	expectCode(t, e.do("GET", A+"/documents/"+d.ID.String()+"/versions/"+vs[0].ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", A+"/documents/"+d.ID.String()+"/versions/"+vs[0].ID.String()+"/restore", tok, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", A+"/documents/"+d.ID.String()+"/versions", tok, nil), 404, "not_found")
	var c tracker.Comment
	e.must(201, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x", "quote": "orbit"})).json(t, &c)
	expectCode(t, e.do("POST", A+"/comments/"+c.ID.String()+"/resolve", tok, nil), 404, "not_found")
}

func TestDocumentComments_QuoteAndResolve(t *testing.T) {
	e := newEnv(t)
	d := e.createDocument(e.chen, "Quoted")
	e.docPatch(e.chen, d.Slug, map[string]any{"content": "the burn-up plan"})
	var root, reply tracker.Comment
	e.must(201, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "why?", "quote": "burn-up"})).json(t, &root)
	if root.Quote == nil || *root.Quote != "burn-up" {
		t.Fatalf("quote: %+v", root)
	}
	e.must(201, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.claude, map[string]any{"body": "because", "parentId": root.ID})).json(t, &reply)
	// Quote rules.
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x", "quote": ""}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x", "quote": strings.Repeat("q", 2001)}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x", "quote": "q", "parentId": root.ID}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x", "quote": "   \n\t"}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x", "quote": "a\u0000b"}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "a\u0000b", "quote": "q"}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents/"+d.Slug+"/comments", e.chen, map[string]any{"body": "x\u0000"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/documents/"+d.Slug, e.chen, map[string]any{"content": "a\u0000b"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/documents/"+d.Slug, e.chen, map[string]any{"title": "a\u0000b"}), 400, "validation_failed")
	is := e.createIssue(e.chen, map[string]any{"title": "i"})
	expectCode(t, e.do("POST", O+"/issues/"+is.Identifier+"/comments", e.chen, map[string]any{"body": "x", "quote": "q"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/comments/"+root.ID.String(), e.chen, map[string]any{"body": "x", "quote": "q"}), 400, "validation_failed")

	// The passage changes; the quote stays.
	e.docPatch(e.chen, d.Slug, map[string]any{"content": "a different text"})
	list := func() map[string]tracker.Comment {
		var cl struct {
			Items []tracker.Comment `json:"items"`
		}
		e.must(200, e.do("GET", O+"/documents/"+d.Slug+"/comments", e.chen, nil)).json(t, &cl)
		m := map[string]tracker.Comment{}
		for _, c := range cl.Items {
			m[c.Body] = c
		}
		return m
	}
	if c := list()["why?"]; c.Quote == nil || *c.Quote != "burn-up" || c.ResolvedAt != nil {
		t.Fatalf("quote kept, open: %+v", c)
	}

	// Resolve: a reply is 400. (An issue comment can be resolved since LAUN-261, decisions-T60;
	// see TestCommentThreads_Resolve.)
	expectCode(t, e.do("POST", O+"/comments/"+reply.ID.String()+"/resolve", e.chen, nil), 400, "validation_failed")

	before := e.eventCount("comment.updated")
	var got tracker.Comment
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/resolve", e.claude, nil)).json(t, &got)
	if got.ResolvedAt == nil || got.ResolvedBy == nil || got.ResolvedBy.Username != "claude" || got.Author == nil || got.Quote == nil {
		t.Fatalf("resolved: %+v", got)
	}
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/resolve", e.claude, nil))
	if n := e.eventCount("comment.updated") - before; n != 1 {
		t.Fatalf("one event for two resolves: %d", n)
	}
	if c := list()["why?"]; c.ResolvedAt == nil {
		t.Fatal("list shows resolved")
	}
	got = tracker.Comment{}
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/unresolve", e.chen, nil)).json(t, &got)
	if got.ResolvedAt != nil || got.Quote == nil {
		t.Fatalf("reopened: %+v", got)
	}
	// No text in events.
	if n := e.countRows(`SELECT count(*) FROM events WHERE payload::text ~ 'burn-up|why\?'`); n != 0 {
		t.Fatalf("quote or body leaked into %d events", n)
	}
	// An agent token with write scope may resolve and reopen (decisions-T117 #15).
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/resolve", e.claude, nil))
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/unresolve", e.claude, nil))
	// Read scope cannot resolve.
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("POST", O+"/comments/"+root.ID.String()+"/resolve", ro, nil), 403, "insufficient_scope")
	// Deleting the root removes the thread row.
	e.must(204, e.do("DELETE", O+"/comments/"+root.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM document_comment_threads`); n != 0 {
		t.Fatalf("thread rows after delete: %d", n)
	}
}
