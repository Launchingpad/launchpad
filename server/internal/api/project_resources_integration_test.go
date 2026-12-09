package api

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-276 (decisions-T69): project resources, external links.
func TestProjectResources_CRUDOrderAndValidation(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/resources"

	var a, b, c tracker.ProjectResource
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": "  Design ", "url": "https://example.com/design"})).json(t, &a)
	e.must(201, e.do("POST", base, e.claude, map[string]any{"label": "Spec", "url": "http://example.com/spec"})).json(t, &b)
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": "Board", "url": "https://example.com/b"})).json(t, &c)
	if a.Label != "Design" || a.SortOrder != 0 || b.SortOrder != 1 || c.SortOrder != 2 || a.ProjectID != p.ID {
		t.Fatalf("created %+v %+v %+v", a, b, c)
	}

	var pg page[tracker.ProjectResource]
	e.must(200, e.do("GET", base, e.chen, nil)).json(t, &pg)
	if len(pg.Items) != 3 || pg.Items[0].ID != a.ID || pg.Items[2].ID != c.ID {
		t.Fatalf("list %+v", pg.Items)
	}

	// edit: either field; the order stays
	var got tracker.ProjectResource
	e.must(200, e.do("PATCH", base+"/"+b.ID.String(), e.chen, map[string]any{"label": "Spec v2"})).json(t, &got)
	if got.Label != "Spec v2" || got.URL != "http://example.com/spec" || got.SortOrder != 1 {
		t.Fatalf("patched %+v", got)
	}
	e.must(200, e.do("PATCH", base+"/"+b.ID.String(), e.chen, map[string]any{"url": "https://example.com/spec2"})).json(t, &got)
	if got.URL != "https://example.com/spec2" || got.Label != "Spec v2" {
		t.Fatalf("patched url %+v", got)
	}
	expectCode(t, e.do("PATCH", base+"/"+b.ID.String(), e.chen, map[string]any{}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", base+"/"+uuid.NewString(), e.chen, map[string]any{"label": "x"}), 404, "not_found")

	// reorder: the whole set, once each
	e.must(200, e.do("PUT", base+"/order", e.chen, map[string]any{"ids": []string{c.ID.String(), a.ID.String(), b.ID.String()}})).json(t, &pg)
	if pg.Items[0].ID != c.ID || pg.Items[1].ID != a.ID || pg.Items[2].ID != b.ID {
		t.Fatalf("reordered %+v", pg.Items)
	}
	expectCode(t, e.do("PUT", base+"/order", e.chen, map[string]any{"ids": []string{c.ID.String(), a.ID.String()}}), 400, "validation_failed")
	expectCode(t, e.do("PUT", base+"/order", e.chen, map[string]any{"ids": []string{c.ID.String(), c.ID.String(), a.ID.String()}}), 400, "validation_failed")
	expectCode(t, e.do("PUT", base+"/order", e.chen, map[string]any{"ids": []string{c.ID.String(), a.ID.String(), uuid.NewString()}}), 400, "validation_failed")

	// a new link goes to the end
	var d tracker.ProjectResource
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": "Last", "url": "https://example.com/l"})).json(t, &d)
	if d.SortOrder != 3 {
		t.Fatalf("append %+v", d)
	}

	// delete
	e.must(204, e.do("DELETE", base+"/"+d.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", base+"/"+d.ID.String(), e.chen, nil), 404, "not_found")

	// validation: scheme, user info, length, control characters, unknown field
	for _, bad := range []string{"javascript:alert(1)", "ftp://example.com/x", "//example.com/x", "https://u:p@example.com/", "https:///x",
		"https://example.com/\x01", "https://example.com/" + strings.Repeat("a", 2100), "", "example.com",
		"JaVaScRiPt:alert(1)", "java\nscript:alert(1)", "http\n://example.com", "http://:80/", "https://:443/x", "https://example.com/a b",
		"https://example.com/a\tb", "https://example.com/a\u202egpj", "https://example.com/\u200bx", "https://example.com/\ufeff",
		"https://example.com/\u2028x", "https://example.com/\u00a0x"} {
		expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "L", "url": bad}), 400, "validation_failed")
	}
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "", "url": "https://example.com"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": strings.Repeat("x", 101), "url": "https://example.com"}), 400, "validation_failed")
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "a\nb", "url": "https://example.com"}), 400, "validation_failed")
	// a label cannot hide or reorder text: bidi override and isolates, zero-width, BOM, line and paragraph separators
	for _, r := range []string{"\u202e", "\u202d", "\u2066", "\u2067", "\u2068", "\u2069", "\u200e", "\u200f", "\u200b", "\u200c", "\u200d",
		"\u2060", "\ufeff", "\u00ad", "\u2028", "\u2029"} {
		expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "Design " + r + "gpj.exe", "url": "https://example.com"}), 400, "validation_failed")
		expectCode(t, e.do("PATCH", base+"/"+a.ID.String(), e.chen, map[string]any{"label": "x" + r + "y"}), 400, "validation_failed")
	}
	// an ordinary non-ASCII label and a punycode or IDN host are fine
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": "Entwurf \u00fc\u00e4", "url": "https://b\u00fccher.example/x?q=1#f"}))
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "L", "url": "https://example.com", "nope": 1}), 400, "bad_request")
	expectCode(t, e.do("GET", O+"/projects/"+uuid.NewString()+"/resources", e.chen, nil), 404, "not_found")

	// a PUT with a stale id set (a resource added or removed meanwhile) is 400 and changes nothing
	e.must(200, e.do("GET", base, e.chen, nil)).json(t, &pg)
	var stale []string
	for _, it := range pg.Items {
		stale = append(stale, it.ID.String())
	}
	e.must(204, e.do("DELETE", base+"/"+pg.Items[len(pg.Items)-1].ID.String(), e.chen, nil))
	expectCode(t, e.do("PUT", base+"/order", e.chen, map[string]any{"ids": stale}), 400, "validation_failed")

	// a read-only token lists but cannot write
	n, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	e.must(200, e.do("GET", base, n, nil))
	expectCode(t, e.do("POST", base, n, map[string]any{"label": "L", "url": "https://example.com"}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", base+"/"+a.ID.String(), n, map[string]any{"label": "L"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", base+"/"+a.ID.String(), n, nil), 403, "insufficient_scope")
	expectCode(t, e.do("PUT", base+"/order", n, map[string]any{"ids": []string{}}), 403, "insufficient_scope")
}

func TestProjectResources_Cap(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/resources"
	for i := 0; i < tracker.MaxProjectResources; i++ {
		e.must(201, e.do("POST", base, e.chen, map[string]any{"label": fmt.Sprint("L", i), "url": "https://example.com/" + fmt.Sprint(i)}))
	}
	expectCode(t, e.do("POST", base, e.chen, map[string]any{"label": "over", "url": "https://example.com/over"}), 409, "conflict")
	if n := e.countRows(`SELECT count(*) FROM project_resources`); n != tracker.MaxProjectResources {
		t.Fatalf("rows %d", n)
	}
	// another project has its own cap
	q := e.createProject(e.chen, map[string]any{"name": "Q"})
	e.must(201, e.do("POST", O+"/projects/"+q.ID.String()+"/resources", e.chen, map[string]any{"label": "ok", "url": "https://example.com/q"}))
}

func TestProjectResources_Idempotency(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/resources"
	body := map[string]any{"label": "L", "url": "https://example.com/x"}
	e.must(201, e.do("POST", base, e.chen, body, "Idempotency-Key", "k1"))
	e.must(201, e.do("POST", base, e.chen, body, "Idempotency-Key", "k1"))
	if n := e.countRows(`SELECT count(*) FROM project_resources`); n != 1 {
		t.Fatalf("rows %d", n)
	}
}

func TestProjectResources_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	op := e.createProject(tok, map[string]any{"name": "orbit"})
	var or tracker.ProjectResource
	e.must(201, e.do("POST", O+"/projects/"+op.ID.String()+"/resources", tok, map[string]any{"label": "L", "url": "https://example.com/s"})).json(t, &or)

	A := "/api/v1/orgs/acme"
	rb := A + "/projects/" + op.ID.String() + "/resources"
	expectCode(t, e.do("GET", rb, tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", rb, tok, map[string]any{"label": "L", "url": "https://example.com/s"}), 404, "not_found")
	expectCode(t, e.do("PUT", rb+"/order", tok, map[string]any{"ids": []string{}}), 404, "not_found")
	expectCode(t, e.do("PATCH", rb+"/"+or.ID.String(), tok, map[string]any{"label": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", rb+"/"+or.ID.String(), tok, nil), 404, "not_found")
	// an acme project cannot reach an orbit resource by id
	var ap tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "acme"})).json(t, &ap)
	ab := A + "/projects/" + ap.ID.String() + "/resources/" + or.ID.String()
	expectCode(t, e.do("PATCH", ab, tok, map[string]any{"label": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", ab, tok, nil), 404, "not_found")
	if e.countRows(`SELECT count(*) FROM project_resources WHERE org_id = $1`, acmeID) != 0 {
		t.Fatal("acme got a row")
	}
	// the composite FK refuses a row in the wrong org
	if _, err := e.pool.Exec(t.Context(), `INSERT INTO project_resources (org_id, project_id, label, url, sort_order) VALUES ($1, $2, 'x', 'https://example.com', 0)`,
		acmeID, op.ID); err == nil {
		t.Fatal("cross-org row accepted")
	}
}

func TestProjectResources_EventsIdsOnlyAndCascade(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/resources"
	var r tracker.ProjectResource
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": "SecretLabel", "url": "https://example.com/secret-path"})).json(t, &r)
	e.must(200, e.do("PATCH", base+"/"+r.ID.String(), e.chen, map[string]any{"label": "SecretTwo"}))
	e.must(200, e.do("PUT", base+"/order", e.chen, map[string]any{"ids": []string{r.ID.String()}}))
	e.must(204, e.do("DELETE", base+"/"+r.ID.String(), e.chen, nil))
	for _, typ := range []string{"project_resource.created", "project_resource.updated", "project_resource.reordered", "project_resource.deleted"} {
		if e.eventCount(typ) != 1 {
			t.Fatalf("%s count %d", typ, e.eventCount(typ))
		}
	}
	if e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'project_resource.%' AND (payload::text ILIKE '%secret%' OR payload::text LIKE '%example.com%')`) != 0 {
		t.Fatal("label or url leaked into the feed")
	}
	// the project delete cascades
	e.must(201, e.do("POST", base, e.chen, map[string]any{"label": "L", "url": "https://example.com/x"}))
	e.must(204, e.do("DELETE", O+"/projects/"+p.ID.String(), e.chen, nil))
	if e.countRows(`SELECT count(*) FROM project_resources`) != 0 {
		t.Fatal("resource outlived its project")
	}
}

// Two creates at 19 resources race for the last place: one wins, one is 409.
func TestProjectResources_ConcurrentCreateAtCap(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	base := O + "/projects/" + p.ID.String() + "/resources"
	for i := 0; i < tracker.MaxProjectResources-1; i++ {
		e.must(201, e.do("POST", base, e.chen, map[string]any{"label": fmt.Sprint("L", i), "url": "https://example.com/" + fmt.Sprint(i)}))
	}
	var wg sync.WaitGroup
	codes := make([]int, 2)
	start := make(chan struct{})
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			codes[i] = e.do("POST", base, e.chen, map[string]any{"label": fmt.Sprint("R", i), "url": "https://example.com/r" + fmt.Sprint(i)}).status
		}()
	}
	close(start)
	wg.Wait()
	if !(codes[0] == 201 && codes[1] == 409) && !(codes[0] == 409 && codes[1] == 201) {
		t.Fatalf("codes %v, want one 201 and one 409", codes)
	}
	if n := e.countRows(`SELECT count(*) FROM project_resources`); n != tracker.MaxProjectResources {
		t.Fatalf("rows %d", n)
	}
	if n := e.countRows(`SELECT count(DISTINCT sort_order) FROM project_resources`); n != tracker.MaxProjectResources {
		t.Fatalf("sort orders collide: %d", n)
	}
}
