package api

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-383 (decisions-T144-document-templates.md): document templates.

const dtPath = O + "/document-templates"

func (e *env) dtCreate(token string, body map[string]any) tracker.DocumentTemplate {
	e.t.Helper()
	var t tracker.DocumentTemplate
	e.must(201, e.do("POST", dtPath, token, body)).json(e.t, &t)
	return t
}

func (e *env) dtList(token, query string) []tracker.DocumentTemplate {
	e.t.Helper()
	var l struct {
		Items []tracker.DocumentTemplate `json:"items"`
	}
	e.must(200, e.do("GET", dtPath+query, token, nil)).json(e.t, &l)
	return l.Items
}

func TestDocumentTemplates_CRUDAndLimits(t *testing.T) {
	e := newEnv(t)
	tm := e.dtCreate(e.chen, map[string]any{"team": "ORB", "name": "Runbook", "title": "Runbook: ", "content": "## Steps"})
	if tm.TeamKey == nil || *tm.TeamKey != "ORB" || tm.Content != "## Steps" {
		t.Fatalf("created %+v", tm)
	}
	org := e.dtCreate(e.chen, map[string]any{"name": "Notes", "content": "notes"})
	if org.TeamID != nil {
		t.Fatalf("org template %+v", org)
	}
	// An agent token (read, write) reads, never writes.
	expectCode(t, e.do("POST", dtPath, e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", dtPath+"/"+org.ID.String(), e.claude, map[string]any{"name": "Nope"}), 403, "insufficient_scope")
	expectCode(t, e.do("DELETE", dtPath+"/"+org.ID.String(), e.claude, nil), 403, "insufficient_scope")
	if l := e.dtList(e.claude, ""); len(l) != 2 || l[0].TeamID != nil {
		t.Fatalf("list (org first) %+v", l)
	}
	expectCode(t, e.do("GET", dtPath+"?team=ZZZ", e.chen, nil), 404, "not_found")

	// Names are unique in a scope, ignoring case; the same name in another scope is fine.
	expectCode(t, e.do("POST", dtPath, e.chen, map[string]any{"team": "ORB", "name": "rUNBOOK"}), 409, "conflict")
	e.dtCreate(e.chen, map[string]any{"name": "runbook"})
	for name, body := range map[string]map[string]any{
		"blank name":   {"name": " "},
		"unknown team": {"team": "ZZZ", "name": "x"},
		"long title":   {"name": "x", "title": strings.Repeat("t", 256)},
		"long content": {"name": "x", "content": strings.Repeat("c", 20001)},
		"nul":          {"name": "x", "content": "a\x00b"},
	} {
		if r := e.do("POST", dtPath, e.chen, body); r.status != 400 {
			t.Errorf("%s: status %d, want 400: %s", name, r.status, r.body)
		}
	}
	var got tracker.DocumentTemplate
	e.must(200, e.do("PATCH", dtPath+"/"+tm.ID.String(), e.chen, map[string]any{"title": "T2"})).json(t, &got)
	if got.Title != "T2" || got.Content != "## Steps" || got.Name != "Runbook" {
		t.Fatalf("patched %+v", got)
	}
	expectCode(t, e.do("PATCH", dtPath+"/"+org.ID.String(), e.chen, map[string]any{"name": "runbook"}), 409, "conflict")
	expectCode(t, e.do("PATCH", dtPath+"/"+org.ID.String(), e.chen, map[string]any{"name": nil}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", dtPath+"/not-a-uuid", e.chen, map[string]any{"name": "x"}), 404, "not_found")

	// Events: ids only, never the name or text.
	if n := e.eventCount("document_template.created"); n != 3 {
		t.Fatalf("created events %d", n)
	}
	if n := e.eventCount("document_template.updated"); n != 1 {
		t.Fatalf("updated events %d", n)
	}
	for _, p := range e.payloads("document_template.%") {
		if strings.Contains(p, "Runbook") || strings.Contains(p, "Steps") || strings.Contains(p, "title") || strings.Contains(p, "name") {
			t.Fatalf("event payload holds text: %s", p)
		}
	}
	e.must(204, e.do("DELETE", dtPath+"/"+tm.ID.String(), e.chen, nil))
	expectCode(t, e.do("DELETE", dtPath+"/"+tm.ID.String(), e.chen, nil), 404, "not_found")
	if n := e.eventCount("document_template.deleted"); n != 1 {
		t.Fatalf("deleted events %d", n)
	}
}

func TestDocumentTemplates_CreateDocumentFromTemplate(t *testing.T) {
	e := newEnv(t)
	tpl := e.dtCreate(e.chen, map[string]any{"name": "Spec", "title": "Spec: ", "content": "## Goal\n"})
	// The content fills an empty body; the title is never taken.
	var d tracker.Document
	e.must(201, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "Mine", "templateId": tpl.ID})).json(t, &d)
	if d.Content != "## Goal\n" || d.Title != "Mine" {
		t.Fatalf("document %+v", d)
	}
	// An explicit content wins.
	e.must(201, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "Own", "content": "my text", "templateId": tpl.ID})).json(t, &d)
	if d.Content != "my text" {
		t.Fatalf("content %q", d.Content)
	}
	expectCode(t, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "X", "templateId": uuid.NewString()}), 400, "validation_failed")
	// A template delete changes no document.
	e.must(204, e.do("DELETE", dtPath+"/"+tpl.ID.String(), e.chen, nil))
	var back tracker.Document
	e.must(200, e.do("GET", O+"/documents/"+d.ID.String(), e.chen, nil)).json(t, &back)
	if back.Content != "my text" {
		t.Fatalf("document changed: %+v", back)
	}
}

func TestDocumentTemplates_CapPerScope(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 50; i++ {
		e.dtCreate(e.chen, map[string]any{"name": fmt.Sprintf("t%d", i)})
	}
	expectCode(t, e.do("POST", dtPath, e.chen, map[string]any{"name": "one more"}), 400, "validation_failed")
	e.dtCreate(e.chen, map[string]any{"team": "ORB", "name": "other scope"})
	e.must(204, e.do("DELETE", dtPath+"/"+e.dtList(e.chen, "")[0].ID.String(), e.chen, nil))
	e.dtCreate(e.chen, map[string]any{"name": "fits again"})
}

func TestDocumentTemplates_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	both, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme/document-templates"
	var at tracker.DocumentTemplate
	e.must(201, e.do("POST", A, both, map[string]any{"name": "Acme tpl", "content": "acme secret"})).json(t, &at)
	mine := e.dtCreate(e.chen, map[string]any{"name": "Mine"})

	// A path to another org's template is 404 in both directions.
	expectCode(t, e.do("GET", dtPath+"/"+at.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", dtPath+"/"+at.ID.String(), e.chen, map[string]any{"name": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", dtPath+"/"+at.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("GET", A+"/"+mine.ID.String(), both, nil), 404, "not_found")
	for _, x := range e.dtList(e.chen, "") {
		if x.ID == at.ID {
			t.Fatal("the list holds another org's template")
		}
	}
	// A body reference to another org's row is 400.
	expectCode(t, e.do("POST", dtPath, e.chen, map[string]any{"team": "ACM", "name": "x"}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "t", "templateId": at.ID}), 400, "validation_failed")
	if n := e.countRows(`SELECT count(*) FROM documents WHERE title = 't'`); n != 0 {
		t.Fatalf("%d documents made", n)
	}
	if got := e.do("GET", A+"/"+at.ID.String(), both, nil); got.status != http.StatusOK {
		t.Fatalf("acme template: %d", got.status)
	}
}

func TestDocumentTemplates_ConcurrentCreateRespectsCap(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 49; i++ {
		e.dtCreate(e.chen, map[string]any{"name": fmt.Sprintf("t%d", i)})
	}
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := e.request("POST", dtPath, e.chen, map[string]any{"name": fmt.Sprintf("race%d", i)})
			if err == nil {
				codes[i] = r.status
			}
		}()
	}
	wg.Wait()
	made := 0
	for _, c := range codes {
		if c == 201 {
			made++
		}
	}
	if made != 1 {
		t.Fatalf("%d creates passed the cap of 50 (codes %v)", made, codes)
	}
}
