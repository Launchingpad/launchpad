package api

import (
	"testing"

	"github.com/google/uuid"

	"devops/internal/notify"
)

// LAUN-395 (decisions-T134): the subscribe bell on a document.

func TestDocumentSubscription_Routes(t *testing.T) {
	e := newEnv(t)
	doc := e.createDocument(e.chen, "D").ID.String()
	base := "/api/v1/orgs/orbit/documents/" + doc + "/subscription"

	var s notify.DocumentSubscription
	e.must(200, e.do("GET", base, e.chen, nil)).json(t, &s)
	if s.Subscribed {
		t.Fatal("subscribed before any PUT")
	}
	e.must(200, e.do("PUT", base, e.chen, nil)).json(t, &s)
	e.must(200, e.do("PUT", base, e.chen, nil)).json(t, &s) // a repeat
	if !s.Subscribed {
		t.Fatal("PUT did not subscribe")
	}
	if n := e.countRows(`SELECT count(*) FROM document_subscriptions`); n != 1 {
		t.Fatalf("%d rows after two PUTs", n)
	}
	// Private: another member has their own state.
	dana := e.newHuman("dana", "dana@example.com", "member")
	dt, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	e.must(200, e.do("GET", base, dt, nil)).json(t, &s)
	if s.Subscribed {
		t.Fatal("dana is subscribed through chen's row")
	}
	e.must(204, e.do("DELETE", base, e.chen, nil))
	e.must(204, e.do("DELETE", base, e.chen, nil)) // a repeat
	if n := e.countRows(`SELECT count(*) FROM document_subscriptions`); n != 0 {
		t.Fatalf("%d rows after DELETE", n)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE '%subscri%'`); n != 0 {
		t.Fatalf("%d subscription events", n)
	}
	// Unknown document: 404 on all three.
	bad := "/api/v1/orgs/orbit/documents/" + uuid.NewString() + "/subscription"
	e.must(404, e.do("GET", bad, e.chen, nil))
	e.must(404, e.do("PUT", bad, e.chen, nil))
	e.must(404, e.do("DELETE", bad, e.chen, nil))
}

func TestDocumentSubscription_AgentsScopesAndOrgs(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	doc := e.createDocument(e.chen, "D").ID.String()
	base := "/api/v1/orgs/orbit/documents/" + doc + "/subscription"
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if r := e.do(m, base, e.claude, nil); r.status != 403 || r.errCode(t) != "forbidden" {
			t.Fatalf("agent %s: %d %s", m, r.status, r.body)
		}
		if r := e.do(m, base, "", nil); r.status != 401 {
			t.Fatalf("no token %s: %d", m, r.status)
		}
	}
	ro, _ := e.newToken(chen.ID, tokenOpts{pin: &e.orgID, scopes: []string{"read"}})
	e.must(200, e.do("GET", base, ro, nil))
	for _, m := range []string{"PUT", "DELETE"} {
		if r := e.do(m, base, ro, nil); r.status != 403 || r.errCode(t) != "insufficient_scope" {
			t.Fatalf("read token %s: %d %s", m, r.status, r.body)
		}
	}
	// Another org's document through this org's path is 404; nothing is written.
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "member")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	acmeBase := "/api/v1/orgs/acme/documents/" + doc + "/subscription"
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		e.must(404, e.do(m, acmeBase, tok, nil))
	}
	if n := e.countRows(`SELECT count(*) FROM document_subscriptions`); n != 0 {
		t.Fatalf("%d rows written by refused calls", n)
	}
}
