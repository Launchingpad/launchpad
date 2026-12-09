package api

import (
	"context"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-287 (decisions-T110-customers.md): customers and customer requests.

func (e *env) newCustomer(tok string, body map[string]any) tracker.Customer {
	e.t.Helper()
	var c tracker.Customer
	e.must(201, e.do("POST", O+"/customers", tok, body)).json(e.t, &c)
	return c
}

func (e *env) newRequest(tok string, customer uuid.UUID, body map[string]any) tracker.CustomerRequest {
	e.t.Helper()
	var r tracker.CustomerRequest
	e.must(201, e.do("POST", O+"/customers/"+customer.String()+"/requests", tok, body)).json(e.t, &r)
	return r
}

func (e *env) requestsOf(tok, path string) []tracker.CustomerRequest {
	e.t.Helper()
	var p page[tracker.CustomerRequest]
	e.must(200, e.do("GET", path, tok, nil)).json(e.t, &p)
	return p.Items
}

func TestCustomers_CRUD(t *testing.T) {
	e := newEnv(t)
	c := e.newCustomer(e.chen, map[string]any{"name": "  Acme Corp ", "domains": []string{"ACME.com", "acme.com", "acme.io"},
		"owner": "chen", "status": "prospect", "tier": "Enterprise", "size": 250, "revenue": 120000, "notes": "big"})
	if c.Name != "Acme Corp" || !slices.Equal(c.Domains, []string{"acme.com", "acme.io"}) || c.Owner == nil || c.Owner.Username != "chen" ||
		c.Status != "prospect" || c.Size == nil || *c.Size != 250 || c.Revenue == nil || *c.Revenue != 120000 || c.RequestCount != 0 {
		t.Fatalf("created %+v", c)
	}
	// A name is unique ignoring case.
	expectCode(t, e.do("POST", O+"/customers", e.chen, map[string]any{"name": "ACME corp"}), 409, "conflict")
	for _, bad := range []map[string]any{
		{"name": ""}, {"name": "x", "domains": []string{"not a host"}}, {"name": "x", "domains": []string{"https://x.com/a"}},
		{"name": "x", "status": "gone"}, {"name": "x", "revenue": -1}, {"name": "x", "owner": "nobody"},
		{"name": "x", "domains": []string{"a.com", "b.com", "c.com", "d.com", "e.com", "f.com", "g.com", "h.com", "i.com", "j.com", "k.com"}},
	} {
		expectCode(t, e.do("POST", O+"/customers", e.chen, bad), 400, "validation_failed")
	}
	other := e.newCustomer(e.chen, map[string]any{"name": "Beta"})
	if other.Status != "active" || other.Owner != nil || other.Size != nil {
		t.Fatalf("defaults %+v", other)
	}

	var list page[tracker.Customer]
	e.must(200, e.do("GET", O+"/customers", e.chen, nil)).json(t, &list)
	if len(list.Items) != 2 || list.Items[0].Name != "Acme Corp" {
		t.Fatalf("list %+v", list.Items)
	}
	for q, want := range map[string]int{"?q=acme.io": 1, "?q=BET": 1, "?status=prospect": 1, "?tier=enterprise": 1, "?owner=chen": 1, "?owner=me": 1, "?tier=nope": 0} {
		var l page[tracker.Customer]
		e.must(200, e.do("GET", O+"/customers"+q, e.chen, nil)).json(t, &l)
		if len(l.Items) != want {
			t.Errorf("%s: %d customers, want %d", q, len(l.Items), want)
		}
	}
	expectCode(t, e.do("GET", O+"/customers?status=bad", e.chen, nil), 400, "validation_failed")

	// PATCH: absent stays, null clears.
	e.must(200, e.do("PATCH", O+"/customers/"+c.ID.String(), e.chen, map[string]any{"owner": nil, "size": nil, "tier": "Pro", "status": "churned"})).json(t, &c)
	if c.Owner != nil || c.Size != nil || c.Tier != "Pro" || c.Status != "churned" || c.Revenue == nil || c.Notes != "big" {
		t.Fatalf("patched %+v", c)
	}
	expectCode(t, e.do("PATCH", O+"/customers/"+c.ID.String(), e.chen, map[string]any{"name": "beta"}), 409, "conflict")
	expectCode(t, e.do("PATCH", O+"/customers/"+c.ID.String(), e.chen, map[string]any{"name": nil}), 400, "validation_failed")
	if n := e.eventCount(events.CustomerUpdated); n != 1 {
		t.Fatalf("customer.updated events %d", n)
	}

	// Members write; only an admin deletes.
	member, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("DELETE", O+"/customers/"+other.ID.String(), member, nil), 403, "insufficient_scope")
	e.must(204, e.do("DELETE", O+"/customers/"+other.ID.String(), e.chen, nil))
	expectCode(t, e.do("GET", O+"/customers/"+other.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("GET", O+"/customers/not-a-uuid", e.chen, nil), 404, "not_found")
	if e.eventCount(events.CustomerCreated) != 2 || e.eventCount(events.CustomerDeleted) != 1 {
		t.Fatalf("events created=%d deleted=%d", e.eventCount(events.CustomerCreated), e.eventCount(events.CustomerDeleted))
	}
}

func TestCustomerRequests_AttachMoveAndBlocks(t *testing.T) {
	e := newEnv(t)
	c := e.newCustomer(e.chen, map[string]any{"name": "Acme", "tier": "Gold", "revenue": 5000})
	i1 := e.createIssue(e.chen, map[string]any{"title": "one"})
	i2 := e.createIssue(e.chen, map[string]any{"title": "two"})
	p := e.createProject(e.chen, map[string]any{"name": "Plan"})

	loose := e.newRequest(e.chen, c.ID, map[string]any{"body": "  please add export  ", "requesterName": "Ann", "requesterEmail": "ann@example.com",
		"sourceUrl": "https://support.example.com/t/1", "important": true, "requestedAt": "2026-01-02T03:04:05Z"})
	if loose.Body != "please add export" || loose.Issue != nil || loose.Project != nil || !loose.Important || loose.CustomerName != "Acme" ||
		loose.RequestedAt.Year() != 2026 || loose.CreatedBy == nil || loose.CreatedBy.Username != "chen" {
		t.Fatalf("loose %+v", loose)
	}
	onIssue := e.newRequest(e.chen, c.ID, map[string]any{"body": "on an issue", "issue": i1.Identifier})
	if onIssue.Issue == nil || onIssue.Issue.Identifier != i1.Identifier || onIssue.Issue.StateName == "" || onIssue.Issue.StateType == "" {
		t.Fatalf("on issue %+v", onIssue)
	}
	onProject := e.newRequest(e.chen, c.ID, map[string]any{"body": "on a project", "project": p.ID.String()})
	if onProject.Project == nil || onProject.Project.Name != "Plan" {
		t.Fatalf("on project %+v", onProject)
	}

	for name, body := range map[string]map[string]any{
		"both":       {"body": "x", "issue": i1.Identifier, "project": p.ID.String()},
		"empty":      {"body": " "},
		"bad url":    {"body": "x", "sourceUrl": "javascript:alert(1)"},
		"bad mail":   {"body": "x", "requesterEmail": "nope"},
		"no issue":   {"body": "x", "issue": "ORB-999"},
		"no project": {"body": "x", "project": uuid.NewString()},
		"future":     {"body": "x", "requestedAt": "2099-01-01T00:00:00Z"},
	} {
		t.Run(name, func(t *testing.T) {
			expectCode(t, e.do("POST", O+"/customers/"+c.ID.String()+"/requests", e.chen, body), 400, "validation_failed")
		})
	}
	expectCode(t, e.do("POST", O+"/customers/"+uuid.NewString()+"/requests", e.chen, map[string]any{"body": "x"}), 404, "not_found")

	// The blocks and the customer page.
	if got := e.requestsOf(e.chen, O+"/issues/"+i1.Identifier+"/customer-requests"); len(got) != 1 || got[0].ID != onIssue.ID {
		t.Fatalf("issue block %+v", got)
	}
	if got := e.requestsOf(e.chen, O+"/projects/"+p.ID.String()+"/customer-requests"); len(got) != 1 || got[0].ID != onProject.ID {
		t.Fatalf("project block %+v", got)
	}
	page := e.requestsOf(e.chen, O+"/customers/"+c.ID.String()+"/requests")
	if len(page) != 3 || page[0].ID != onProject.ID {
		t.Fatalf("customer page (newest first) %+v", page)
	}
	var got tracker.Customer
	e.must(200, e.do("GET", O+"/customers/"+c.ID.String(), e.chen, nil)).json(t, &got)
	if got.RequestCount != 3 {
		t.Fatalf("requestCount %d", got.RequestCount)
	}

	// Move between issues; a move to a project drops the issue; null detaches.
	var mv tracker.CustomerRequest
	e.must(200, e.do("PATCH", O+"/customer-requests/"+onIssue.ID.String(), e.chen, map[string]any{"issue": i2.Identifier})).json(t, &mv)
	if mv.Issue == nil || mv.Issue.Identifier != i2.Identifier || mv.Body != "on an issue" {
		t.Fatalf("moved %+v", mv)
	}
	if n := len(e.requestsOf(e.chen, O+"/issues/"+i1.Identifier+"/customer-requests")); n != 0 {
		t.Fatalf("the old issue still lists %d", n)
	}
	e.must(200, e.do("PATCH", O+"/customer-requests/"+onIssue.ID.String(), e.chen, map[string]any{"project": p.ID.String()})).json(t, &mv)
	if mv.Issue != nil || mv.Project == nil {
		t.Fatalf("to project %+v", mv)
	}
	e.must(200, e.do("PATCH", O+"/customer-requests/"+onIssue.ID.String(), e.chen, map[string]any{"project": nil, "important": true, "sourceUrl": nil})).json(t, &mv)
	if mv.Issue != nil || mv.Project != nil || !mv.Important {
		t.Fatalf("detached %+v", mv)
	}
	expectCode(t, e.do("PATCH", O+"/customer-requests/"+onIssue.ID.String(), e.chen,
		map[string]any{"issue": i1.Identifier, "project": p.ID.String()}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/customer-requests/"+onIssue.ID.String(), e.chen, map[string]any{"issue": "ORB-999"}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", O+"/customer-requests/"+onIssue.ID.String(), e.chen, map[string]any{"body": nil}), 400, "validation_failed")

	// Events carry ids and field names, never the text, the requester or the link.
	var payloads []string
	rows, err := e.pool.Query(context.Background(), `SELECT payload::text FROM events WHERE type LIKE 'customer_request.%' ORDER BY seq`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		payloads = append(payloads, s)
	}
	rows.Close()
	if len(payloads) != 3+6 {
		t.Fatalf("%d customer_request events: %v", len(payloads), payloads)
	}
	for _, s := range payloads {
		for _, secret := range []string{"please add export", "ann@example.com", "Ann", "support.example.com", "on an issue"} {
			if strings.Contains(s, secret) {
				t.Errorf("an event holds %q: %s", secret, s)
			}
		}
	}

	e.must(204, e.do("DELETE", O+"/customer-requests/"+loose.ID.String(), e.chen, nil))
	expectCode(t, e.do("GET", O+"/customer-requests/"+loose.ID.String(), e.chen, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", O+"/customer-requests/"+loose.ID.String(), e.chen, nil), 404, "not_found")
	if e.eventCount(events.CustomerRequestDeleted) != 1 {
		t.Fatal("no customer_request.deleted event")
	}

	// An issue delete and a project delete take their requests; the customer stays.
	r3 := e.newRequest(e.chen, c.ID, map[string]any{"body": "gone with the issue", "issue": i1.Identifier})
	e.must(204, e.do("DELETE", O+"/issues/"+i1.Identifier, e.chen, nil))
	expectCode(t, e.do("GET", O+"/customer-requests/"+r3.ID.String(), e.chen, nil), 404, "not_found")
	e.must(204, e.do("DELETE", O+"/projects/"+p.ID.String(), e.chen, nil))
	if n := len(e.requestsOf(e.chen, O+"/customers/"+c.ID.String()+"/requests")); n != 1 {
		t.Fatalf("requests left after the issue and project deletes: %d", n)
	}
	e.must(200, e.do("GET", O+"/customers/"+c.ID.String(), e.chen, nil))
}

func TestCustomers_DeleteTakesRequestsAndPersonalData(t *testing.T) {
	e := newEnv(t)
	c := e.newCustomer(e.chen, map[string]any{"name": "Acme"})
	e.newRequest(e.chen, c.ID, map[string]any{"body": "x", "requesterName": "Ann", "requesterEmail": "ann@example.com"})
	e.must(204, e.do("DELETE", O+"/customers/"+c.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM customer_requests`); n != 0 {
		t.Fatalf("%d requests outlived their customer", n)
	}
}

func TestCustomers_Merge(t *testing.T) {
	e := newEnv(t)
	tgt := e.newCustomer(e.chen, map[string]any{"name": "Acme", "domains": []string{"acme.com"}, "notes": "target"})
	src := e.newCustomer(e.chen, map[string]any{"name": "ACME Inc", "domains": []string{"acme.com", "acme.io"}, "owner": "chen", "tier": "Gold",
		"size": 10, "revenue": 99, "notes": "source"})
	e.newRequest(e.chen, tgt.ID, map[string]any{"body": "t1"})
	e.newRequest(e.chen, src.ID, map[string]any{"body": "s1"})
	e.newRequest(e.chen, src.ID, map[string]any{"body": "s2", "important": true})

	expectCode(t, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", e.chen, map[string]any{"sourceId": tgt.ID}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", e.chen, map[string]any{"sourceId": uuid.NewString()}), 400, "validation_failed")
	expectCode(t, e.do("POST", O+"/customers/"+uuid.NewString()+"/merge", e.chen, map[string]any{"sourceId": src.ID}), 404, "not_found")
	expectCode(t, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", e.chen, map[string]any{}), 400, "validation_failed")
	member, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", member, map[string]any{"sourceId": src.ID}), 403, "insufficient_scope")

	var got tracker.Customer
	e.must(200, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", e.chen, map[string]any{"sourceId": src.ID})).json(t, &got)
	if got.Name != "Acme" || !slices.Equal(got.Domains, []string{"acme.com", "acme.io"}) || got.Owner == nil || got.Tier != "Gold" ||
		got.Size == nil || *got.Size != 10 || got.Revenue == nil || *got.Revenue != 99 || got.Notes != "target\n\nsource" || got.RequestCount != 3 {
		t.Fatalf("merged %+v", got)
	}
	expectCode(t, e.do("GET", O+"/customers/"+src.ID.String(), e.chen, nil), 404, "not_found")
	if e.eventCount(events.CustomerDeleted) != 1 || e.eventCount(events.CustomerUpdated) != 1 {
		t.Fatalf("events deleted=%d updated=%d", e.eventCount(events.CustomerDeleted), e.eventCount(events.CustomerUpdated))
	}
}

func TestCustomerRequests_ExportCSV(t *testing.T) {
	e := newEnv(t)
	c := e.newCustomer(e.chen, map[string]any{"name": "=cmd Corp", "revenue": 7})
	i := e.createIssue(e.chen, map[string]any{"title": "t"})
	e.newRequest(e.chen, c.ID, map[string]any{"body": "+SUM(1)", "requesterName": "Ann, \"A\"", "issue": i.Identifier, "sourceUrl": "https://x.example.com/1"})
	r := e.must(200, e.do("GET", O+"/customer-requests/export", e.chen, nil))
	rows, err := csv.NewReader(strings.NewReader(string(r.body))).ReadAll()
	if err != nil {
		t.Fatalf("csv: %v\n%s", err, r.body)
	}
	if len(rows) != 2 || rows[1][0] != "'=cmd Corp" || rows[1][5] != "Ann, \"A\"" || rows[1][8] != i.Identifier || rows[1][11] != "'+SUM(1)" || rows[1][2] != "7" {
		t.Fatalf("rows %q", rows)
	}
	member, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("GET", O+"/customer-requests/export", member, nil), 403, "insufficient_scope")
}

func TestCustomers_IssueFilter(t *testing.T) {
	e := newEnv(t)
	gold := e.newCustomer(e.chen, map[string]any{"name": "Gold Co", "tier": "Gold", "revenue": 1000})
	small := e.newCustomer(e.chen, map[string]any{"name": "Small Co", "tier": "Basic", "revenue": 10})
	a := e.createIssue(e.chen, map[string]any{"title": "cf a"})
	b := e.createIssue(e.chen, map[string]any{"title": "cf b"})
	c := e.createIssue(e.chen, map[string]any{"title": "cf c"})
	e.newRequest(e.chen, gold.ID, map[string]any{"body": "x", "issue": a.Identifier})
	e.newRequest(e.chen, small.ID, map[string]any{"body": "x", "issue": b.Identifier})
	e.newRequest(e.chen, small.ID, map[string]any{"body": "y", "issue": a.Identifier})

	titles := func(filter any) []string {
		t.Helper()
		raw, _ := json.Marshal(map[string]any{"and": []any{map[string]any{"field": "query", "op": "contains", "value": "cf "}, filter}})
		var p page[tracker.Issue]
		e.must(200, e.do("GET", O+"/issues?limit=100&filter="+url.QueryEscape(string(raw)), e.chen, nil)).json(t, &p)
		out := []string{}
		for _, is := range p.Items {
			out = append(out, strings.TrimPrefix(is.Title, "cf "))
		}
		slices.Sort(out)
		return out
	}
	rule := func(field, op string, v any) map[string]any {
		return map[string]any{"field": field, "op": op, "value": v}
	}
	for name, tc := range map[string]struct {
		f    map[string]any
		want []string
	}{
		"customer by name": {rule("customer", "in", []string{"gold co"}), []string{"a"}},
		"customer by id":   {rule("customer", "in", []string{small.ID.String()}), []string{"a", "b"}},
		"customer nin":     {rule("customer", "nin", []string{"Gold Co"}), []string{"b", "c"}},
		"tier":             {rule("customerTier", "in", []string{"gold"}), []string{"a"}},
		"revenue gt":       {rule("customerRevenue", "gt", 500), []string{"a"}},
		"revenue lte":      {rule("customerRevenue", "lte", 10), []string{"a", "b"}},
		"has request":      {rule("hasCustomerRequest", "is", true), []string{"a", "b"}},
		"has no request":   {rule("hasCustomerRequest", "is", false), []string{"c"}},
	} {
		if got := titles(tc.f); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
	_ = c
	raw, _ := json.Marshal(rule("customerRevenue", "gt", "lots"))
	expectCode(t, e.do("GET", O+"/issues?filter="+url.QueryEscape(string(raw)), e.chen, nil), 400, "validation_failed")
}

func TestCustomers_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	A := "/api/v1/orgs/acme"

	orbCust := e.newCustomer(tok, map[string]any{"name": "Orbit customer"})
	orbIssue := e.createIssue(tok, map[string]any{"title": "orbit issue"})
	orbProject := e.createProject(tok, map[string]any{"name": "orbit project"})
	orbReq := e.newRequest(tok, orbCust.ID, map[string]any{"body": "orbit request", "issue": orbIssue.Identifier})
	var ac tracker.Customer
	e.must(201, e.do("POST", A+"/customers", tok, map[string]any{"name": "Acme customer"})).json(t, &ac)

	// Another org's rows are 404 in a path and 400 in a body.
	for _, p := range []string{"/customers/" + orbCust.ID.String(), "/customers/" + orbCust.ID.String() + "/requests",
		"/customer-requests/" + orbReq.ID.String(), "/projects/" + orbProject.ID.String() + "/customer-requests",
		"/issues/" + orbIssue.ID.String() + "/customer-requests"} {
		expectCode(t, e.do("GET", A+p, tok, nil), 404, "not_found")
	}
	expectCode(t, e.do("PATCH", A+"/customers/"+orbCust.ID.String(), tok, map[string]any{"tier": "x"}), 404, "not_found")
	expectCode(t, e.do("DELETE", A+"/customers/"+orbCust.ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", A+"/customer-requests/"+orbReq.ID.String(), tok, map[string]any{"important": true}), 404, "not_found")
	expectCode(t, e.do("DELETE", A+"/customer-requests/"+orbReq.ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", A+"/customers/"+orbCust.ID.String()+"/requests", tok, map[string]any{"body": "x"}), 404, "not_found")
	expectCode(t, e.do("POST", A+"/customers/"+ac.ID.String()+"/requests", tok, map[string]any{"body": "x", "issue": orbIssue.ID.String()}), 400, "validation_failed")
	expectCode(t, e.do("POST", A+"/customers/"+ac.ID.String()+"/requests", tok, map[string]any{"body": "x", "project": orbProject.ID.String()}), 400, "validation_failed")
	expectCode(t, e.do("POST", A+"/customers/"+ac.ID.String()+"/merge", tok, map[string]any{"sourceId": orbCust.ID}), 400, "validation_failed")
	expectCode(t, e.do("POST", A+"/customers/"+orbCust.ID.String()+"/merge", tok, map[string]any{"sourceId": ac.ID}), 404, "not_found")
	var l page[tracker.Customer]
	e.must(200, e.do("GET", A+"/customers", tok, nil)).json(t, &l)
	if len(l.Items) != 1 || l.Items[0].ID != ac.ID {
		t.Fatalf("acme lists %+v", l.Items)
	}
	// The same name in two orgs is fine; the database refuses a cross-org reference.
	e.must(201, e.do("POST", A+"/customers", tok, map[string]any{"name": "Orbit customer"}))
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO customer_requests (org_id, customer_id, body) VALUES ($1, $2, 'x')`, acmeID, orbCust.ID); err == nil {
		t.Fatal("the database accepted a request of another org's customer")
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO customer_requests (org_id, customer_id, body, issue_id) VALUES ($1, $2, 'x', $3)`, acmeID, ac.ID, orbIssue.ID); err == nil {
		t.Fatal("the database accepted a request on another org's issue")
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO customer_requests (org_id, customer_id, body, issue_id, project_id) VALUES ($1, $2, 'x', $3, $4)`,
		e.orgID, orbCust.ID, orbIssue.ID, orbProject.ID); err == nil {
		t.Fatal("the database accepted a request on an issue and a project")
	}
}

// A request on a hidden team's issue is invisible to a restricted member (decisions-T110 #5).
func TestCustomerRequests_HiddenTeam(t *testing.T) {
	f := newTeamFixture(t)
	e, rita := f.e, f.restricted
	cust := f.hidden["customer"]
	hiddenReq := f.hidden["request"]

	// The customer is org-wide; the count leaves the hidden request out.
	var c tracker.Customer
	e.must(200, e.do("GET", f.orgPath("/customers/"+cust), rita, nil)).json(t, &c)
	// The fixture has one request on the hidden issue and one on a visible issue.
	if c.RequestCount != 1 {
		t.Fatalf("the restricted member counts %d requests", c.RequestCount)
	}
	e.must(200, e.do("GET", f.orgPath("/customers/"+cust), f.member, nil)).json(t, &c)
	if c.RequestCount != 2 {
		t.Fatalf("a member of every team counts %d requests", c.RequestCount)
	}
	if got := e.requestsOf(rita, f.orgPath("/customers/"+cust+"/requests")); len(got) != 1 || got[0].ID.String() != f.hidden["visibleRequest"] {
		t.Fatalf("the restricted member lists %+v", got)
	}
	expectCode(t, e.do("GET", f.orgPath("/customer-requests/"+hiddenReq), rita, nil), 404, "not_found")
	expectCode(t, e.do("PATCH", f.orgPath("/customer-requests/"+hiddenReq), rita, map[string]any{"important": true}), 404, "not_found")
	expectCode(t, e.do("DELETE", f.orgPath("/customer-requests/"+hiddenReq), rita, nil), 404, "not_found")
	expectCode(t, e.do("GET", f.orgPath("/issues/"+f.hidden["issue"]+"/customer-requests"), rita, nil), 404, "not_found")
	expectCode(t, e.do("GET", f.orgPath("/projects/"+f.hidden["project"]+"/customer-requests"), rita, nil), 404, "not_found")
	expectCode(t, e.do("POST", f.orgPath("/customers/"+cust+"/requests"), rita, map[string]any{"body": "x", "issue": f.hidden["issue"]}), 400, "validation_failed")
	expectCode(t, e.do("POST", f.orgPath("/customers/"+cust+"/requests"), rita, map[string]any{"body": "x", "project": f.hidden["project"]}), 400, "validation_failed")

	// A visible request moved onto a hidden issue is refused too; the member who sees it stays in charge.
	mine := e.newRequestAt(rita, f.orgPath("/customers/"+cust+"/requests"), map[string]any{"body": "rita asks", "issue": f.visible})
	expectCode(t, e.do("PATCH", f.orgPath("/customer-requests/"+mine.ID.String()), rita, map[string]any{"issue": f.hidden["issue"]}), 400, "validation_failed")
	if got := e.requestsOf(rita, f.orgPath("/customers/"+cust+"/requests")); len(got) != 2 || got[0].ID != mine.ID {
		t.Fatalf("the restricted member lists %+v", got)
	}
	// An all-teams member sees all three; the hidden request is intact.
	if got := e.requestsOf(f.member, f.orgPath("/customers/"+cust+"/requests")); len(got) != 3 {
		t.Fatalf("a member of every team lists %d requests", len(got))
	}
	// The filter and the export of an admin see all; the filter of the restricted member leaves it out.
	raw, _ := json.Marshal(map[string]any{"field": "hasCustomerRequest", "op": "is", "value": true})
	var p page[tracker.Issue]
	e.must(200, e.do("GET", f.orgPath("/issues?limit=100&filter="+url.QueryEscape(string(raw))), rita, nil)).json(t, &p)
	for _, is := range p.Items {
		if strings.HasPrefix(is.Identifier, "HID-") {
			t.Fatalf("the restricted member's filter names the hidden issue %s", is.Identifier)
		}
	}
	// Event scopes: the hidden request's events are for the hidden team, not for everyone.
	var scope string
	if err := e.pool.QueryRow(context.Background(), `SELECT scope FROM events WHERE type = $1 AND (payload->>'id') = $2 ORDER BY seq LIMIT 1`,
		events.CustomerRequestCreated, hiddenReq).Scan(&scope); err != nil || scope != "any" {
		t.Fatalf("hidden request event scope %q: %v", scope, err)
	}
}

func (e *env) newRequestAt(tok, path string, body map[string]any) tracker.CustomerRequest {
	e.t.Helper()
	var r tracker.CustomerRequest
	e.must(201, e.do("POST", path, tok, body)).json(e.t, &r)
	return r
}

// Review round (LAUN-287): an empty issue or project is a 400, never a detach.
func TestCustomerRequests_EmptyRefIsNotDetach(t *testing.T) {
	e := newEnv(t)
	c := e.newCustomer(e.chen, map[string]any{"name": "Acme"})
	i := e.createIssue(e.chen, map[string]any{"title": "one"})
	r := e.newRequest(e.chen, c.ID, map[string]any{"body": "x", "issue": i.Identifier})
	for _, body := range []map[string]any{{"issue": ""}, {"project": ""}, {"issue": "  "}} {
		expectCode(t, e.do("PATCH", O+"/customer-requests/"+r.ID.String(), e.chen, body), 400, "validation_failed")
	}
	var got tracker.CustomerRequest
	e.must(200, e.do("GET", O+"/customer-requests/"+r.ID.String(), e.chen, nil)).json(t, &got)
	if got.Issue == nil || got.Issue.Identifier != i.Identifier {
		t.Fatalf("the request lost its issue: %+v", got)
	}
}

// Detaching a request widens who sees it: org admins with the admin scope only.
func TestCustomerRequests_DetachNeedsAdmin(t *testing.T) {
	f := newTeamFixture(t)
	e, rita := f.e, f.restricted
	cust := f.hidden["customer"]
	mine := e.newRequestAt(rita, f.orgPath("/customers/"+cust+"/requests"), map[string]any{"body": "rita asks", "issue": f.visible})
	path := f.orgPath("/customer-requests/" + mine.ID.String())
	expectCode(t, e.do("PATCH", path, rita, map[string]any{"issue": nil}), 403, "forbidden")
	// An org admin whose token has no admin scope is refused too.
	noAdmin, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("PATCH", path, noAdmin, map[string]any{"issue": nil}), 403, "forbidden")
	var got tracker.CustomerRequest
	e.must(200, e.do("GET", path, rita, nil)).json(t, &got)
	if got.Issue == nil {
		t.Fatalf("a refused detach changed the request: %+v", got)
	}
	// A move between visible issues stays open to a member.
	e.must(200, e.do("PATCH", path, rita, map[string]any{"important": true}))
	e.must(200, e.do("PATCH", path, e.chen, map[string]any{"issue": nil})).json(t, &got)
	if got.Issue != nil || got.Project != nil {
		t.Fatalf("admin detach %+v", got)
	}
}

func TestCustomers_Paging(t *testing.T) {
	e := newEnv(t)
	for _, n := range []string{"Aa", "Bb", "Cc"} {
		e.newCustomer(e.chen, map[string]any{"name": n})
	}
	var p1, p2 page[tracker.Customer]
	e.must(200, e.do("GET", O+"/customers?limit=2", e.chen, nil)).json(t, &p1)
	if len(p1.Items) != 2 || p1.NextCursor == nil || p1.Items[0].Name != "Aa" {
		t.Fatalf("page 1 %+v next %v", p1.Items, p1.NextCursor)
	}
	e.must(200, e.do("GET", O+"/customers?limit=2&cursor="+url.QueryEscape(*p1.NextCursor), e.chen, nil)).json(t, &p2)
	if len(p2.Items) != 1 || p2.Items[0].Name != "Cc" || p2.NextCursor != nil {
		t.Fatalf("page 2 %+v next %v", p2.Items, p2.NextCursor)
	}
	for _, q := range []string{"?limit=0x", "?limit=-1", "?limit=1001", "?cursor=abc", "?cursor=-5"} {
		expectCode(t, e.do("GET", O+"/customers"+q, e.chen, nil), 400, "validation_failed")
	}
	c := e.newCustomer(e.chen, map[string]any{"name": "Dd"})
	for i := 0; i < 3; i++ {
		e.newRequest(e.chen, c.ID, map[string]any{"body": "r"})
	}
	var r1 page[tracker.CustomerRequest]
	e.must(200, e.do("GET", O+"/customers/"+c.ID.String()+"/requests?limit=2", e.chen, nil)).json(t, &r1)
	if len(r1.Items) != 2 || r1.NextCursor == nil {
		t.Fatalf("request page %+v", r1)
	}
	var r2 page[tracker.CustomerRequest]
	e.must(200, e.do("GET", O+"/customers/"+c.ID.String()+"/requests?limit=2&cursor="+*r1.NextCursor, e.chen, nil)).json(t, &r2)
	if len(r2.Items) != 1 || r2.NextCursor != nil {
		t.Fatalf("request page 2 %+v", r2)
	}
	expectCode(t, e.do("GET", O+"/customers/"+c.ID.String()+"/requests?limit=501", e.chen, nil), 400, "validation_failed")
	// A normal export is not marked as capped.
	r := e.do("GET", O+"/customer-requests/export", e.chen, nil)
	e.must(200, r)
	if strings.Contains(string(r.body), "TRUNCATED") {
		t.Fatalf("export marked as capped: %s", r.body)
	}
}

func TestCustomers_SearchEscapesWildcards(t *testing.T) {
	e := newEnv(t)
	e.newCustomer(e.chen, map[string]any{"name": "Acme"})
	e.newCustomer(e.chen, map[string]any{"name": "100% Fun_Co"})
	for q, want := range map[string]int{"%25": 1, "_": 1, "n_C": 1, "%25%25": 0, "Ac_e": 0, "%25un": 0, "100%25": 1} {
		var l page[tracker.Customer]
		e.must(200, e.do("GET", O+"/customers?q="+q, e.chen, nil)).json(t, &l)
		if len(l.Items) != want {
			t.Errorf("q=%s: %d customers, want %d", q, len(l.Items), want)
		}
	}
}

func TestCustomerRequests_SourceURLRefusesCredentials(t *testing.T) {
	e := newEnv(t)
	c := e.newCustomer(e.chen, map[string]any{"name": "Acme"})
	for _, u := range []string{"https://user:pass@example.com/t/1", "http://user@example.com/"} {
		expectCode(t, e.do("POST", O+"/customers/"+c.ID.String()+"/requests", e.chen, map[string]any{"body": "x", "sourceUrl": u}), 400, "validation_failed")
	}
	r := e.newRequest(e.chen, c.ID, map[string]any{"body": "x", "sourceUrl": "https://example.com/t/1?a=b@c"})
	expectCode(t, e.do("PATCH", O+"/customer-requests/"+r.ID.String(), e.chen, map[string]any{"sourceUrl": "https://u:p@example.com"}), 400, "validation_failed")
}

// A merge whose joined notes would not fit is a 400 and changes nothing.
func TestCustomers_MergeNotesTooLong(t *testing.T) {
	e := newEnv(t)
	tgt := e.newCustomer(e.chen, map[string]any{"name": "Acme", "notes": strings.Repeat("a", 6000)})
	src := e.newCustomer(e.chen, map[string]any{"name": "Acme Inc", "notes": strings.Repeat("b", 6000)})
	e.newRequest(e.chen, src.ID, map[string]any{"body": "s1"})
	expectCode(t, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", e.chen, map[string]any{"sourceId": src.ID}), 400, "validation_failed")
	var got tracker.Customer
	e.must(200, e.do("GET", O+"/customers/"+src.ID.String(), e.chen, nil)).json(t, &got)
	if got.Notes != strings.Repeat("b", 6000) || got.RequestCount != 1 {
		t.Fatalf("the source changed: notes %d chars, %d requests", len(got.Notes), got.RequestCount)
	}
}

// Events of a merge, a customer delete and a move (ids only, scoped like the request).
func TestCustomerRequests_EventsOfMergeDeleteAndMove(t *testing.T) {
	e := newEnv(t)
	tgt := e.newCustomer(e.chen, map[string]any{"name": "Acme"})
	src := e.newCustomer(e.chen, map[string]any{"name": "Acme Inc"})
	i1 := e.createIssue(e.chen, map[string]any{"title": "one"})
	i2 := e.createIssue(e.chen, map[string]any{"title": "two"})
	r1 := e.newRequest(e.chen, src.ID, map[string]any{"body": "s1", "issue": i1.Identifier})
	e.newRequest(e.chen, src.ID, map[string]any{"body": "s2"})
	e.must(200, e.do("POST", O+"/customers/"+tgt.ID.String()+"/merge", e.chen, map[string]any{"sourceId": src.ID}))
	if n := e.eventCount(events.CustomerRequestUpdated); n != 2 {
		t.Fatalf("merge: %d customer_request.updated events, want 2", n)
	}
	var cust, body string
	if err := e.pool.QueryRow(context.Background(), `SELECT payload->>'customerId', payload::text FROM events WHERE type = $1 AND payload->>'id' = $2`,
		events.CustomerRequestUpdated, r1.ID.String()).Scan(&cust, &body); err != nil || cust != tgt.ID.String() || strings.Contains(body, "s1") {
		t.Fatalf("merge event %q %s: %v", cust, body, err)
	}
	// A move emits for the new and for the old scope.
	before := e.eventCount(events.CustomerRequestUpdated)
	e.must(200, e.do("PATCH", O+"/customer-requests/"+r1.ID.String(), e.chen, map[string]any{"issue": i2.Identifier}))
	if n := e.eventCount(events.CustomerRequestUpdated) - before; n != 2 {
		t.Fatalf("move: %d events, want 2", n)
	}
	// A plain edit emits one.
	before = e.eventCount(events.CustomerRequestUpdated)
	e.must(200, e.do("PATCH", O+"/customer-requests/"+r1.ID.String(), e.chen, map[string]any{"important": true}))
	if n := e.eventCount(events.CustomerRequestUpdated) - before; n != 1 {
		t.Fatalf("edit: %d events, want 1", n)
	}
	// Deleting the customer announces each cascaded request.
	e.must(204, e.do("DELETE", O+"/customers/"+tgt.ID.String(), e.chen, nil))
	if n := e.eventCount(events.CustomerRequestDeleted); n != 2 {
		t.Fatalf("customer delete: %d customer_request.deleted events, want 2", n)
	}
}

// A request on a project of a hidden team is hidden like one on a hidden issue,
// and a restricted agent token sees the same cut as a restricted member.
func TestCustomerRequests_HiddenProjectAndRestrictedAgent(t *testing.T) {
	f := newTeamFixture(t)
	e, rita := f.e, f.restricted
	cust := f.hidden["customer"]
	onProject := e.newRequestAt(e.chen, f.orgPath("/customers/"+cust+"/requests"), map[string]any{"body": "project ask", "project": f.hidden["project"]})
	var c tracker.Customer
	e.must(200, e.do("GET", f.orgPath("/customers/"+cust), rita, nil)).json(t, &c)
	if c.RequestCount != 1 {
		t.Fatalf("the restricted member counts %d requests, want 1", c.RequestCount)
	}
	e.must(200, e.do("GET", f.orgPath("/customers/"+cust), f.member, nil)).json(t, &c)
	if c.RequestCount != 3 {
		t.Fatalf("a member of every team counts %d requests, want 3", c.RequestCount)
	}
	for _, r := range e.requestsOf(rita, f.orgPath("/customers/"+cust+"/requests")) {
		if r.ID == onProject.ID {
			t.Fatal("the restricted member lists a request of a hidden project")
		}
	}
	expectCode(t, e.do("GET", f.orgPath("/customer-requests/"+onProject.ID.String()), rita, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", f.orgPath("/customer-requests/"+onProject.ID.String()), rita, nil), 404, "not_found")
	// The export is admin only.
	expectCode(t, e.do("GET", f.orgPath("/customer-requests/export"), rita, nil), 403, "forbidden")

	// A restricted agent: the same cut, and no export.
	testdb.MakeRestricted(t, e.pool, e.orgID, e.user("claude").ID, f.orbID)
	agent := e.claude
	if got := e.requestsOf(agent, f.orgPath("/customers/"+cust+"/requests")); len(got) != 1 || got[0].ID.String() != f.hidden["visibleRequest"] {
		t.Fatalf("the restricted agent lists %+v", got)
	}
	e.must(200, e.do("GET", f.orgPath("/customers/"+cust), agent, nil)).json(t, &c)
	if c.RequestCount != 1 {
		t.Fatalf("the restricted agent counts %d requests", c.RequestCount)
	}
	expectCode(t, e.do("GET", f.orgPath("/customer-requests/export"), agent, nil), 403, "insufficient_scope")
	expectCode(t, e.do("GET", f.orgPath("/customer-requests/"+onProject.ID.String()), agent, nil), 404, "not_found")
	raw, _ := json.Marshal(map[string]any{"field": "hasCustomerRequest", "op": "is", "value": true})
	var p page[tracker.Issue]
	e.must(200, e.do("GET", f.orgPath("/issues?limit=100&filter="+url.QueryEscape(string(raw))), agent, nil)).json(t, &p)
	for _, is := range p.Items {
		if strings.HasPrefix(is.Identifier, "HID-") {
			t.Fatalf("the restricted agent's filter names the hidden issue %s", is.Identifier)
		}
	}
	raw, _ = json.Marshal(map[string]any{"field": "customer", "op": "in", "value": []string{"Zeta Corp"}})
	e.must(200, e.do("GET", f.orgPath("/issues?limit=100&filter="+url.QueryEscape(string(raw))), agent, nil)).json(t, &p)
	for _, is := range p.Items {
		if strings.HasPrefix(is.Identifier, "HID-") {
			t.Fatalf("the restricted agent's customer filter names the hidden issue %s", is.Identifier)
		}
	}
}

// LAUN-394 (decisions-T143): sort issues by request count or customer revenue.
func TestCustomers_IssueSorts(t *testing.T) {
	e := newEnv(t)
	big := e.newCustomer(e.chen, map[string]any{"name": "Big Co", "revenue": 1000})
	mid := e.newCustomer(e.chen, map[string]any{"name": "Mid Co", "revenue": 50})
	var ids []string
	for _, n := range []string{"a", "b", "c", "d", "e"} {
		ids = append(ids, e.createIssue(e.chen, map[string]any{"title": "sort " + n}).Identifier)
	}
	// a: 3 requests, one customer (revenue 50); b: 1 request (1000); c: 2 requests, two customers (1050);
	// d: 1 request (50); e: none.
	for i := 0; i < 3; i++ {
		e.newRequest(e.chen, mid.ID, map[string]any{"body": "x", "issue": ids[0]})
	}
	e.newRequest(e.chen, big.ID, map[string]any{"body": "x", "issue": ids[1]})
	e.newRequest(e.chen, big.ID, map[string]any{"body": "x", "issue": ids[2]})
	e.newRequest(e.chen, mid.ID, map[string]any{"body": "x", "issue": ids[2]})
	e.newRequest(e.chen, mid.ID, map[string]any{"body": "x", "issue": ids[3]})
	order := func(by string, limit int) []string {
		var out []string
		cursor := ""
		for {
			var p page[tracker.Issue]
			u := O + "/issues?query=sort&orderBy=" + by + "&limit=" + strconv.Itoa(limit)
			if cursor != "" {
				u += "&cursor=" + url.QueryEscape(cursor)
			}
			e.must(200, e.do("GET", u, e.chen, nil)).json(t, &p)
			for _, is := range p.Items {
				out = append(out, strings.TrimPrefix(is.Title, "sort "))
			}
			if p.NextCursor == nil {
				return out
			}
			cursor = *p.NextCursor
		}
	}
	// Equal keys (b and d tie on requests) page the same at
	// every size: the id tie-break gives one total order, so page size 1 equals page size 50.
	for _, by := range []string{"customerRequests", "customerRevenue"} {
		if full, one := order(by, 50), order(by, 1); !slices.Equal(full, one) {
			t.Fatalf("%s: page size 1 gave %v, page size 50 gave %v", by, one, full)
		}
	}
	for _, limit := range []int{50, 2, 1} {
		// Ties (b and d for requests; a and d for revenue) break by id descending: newest first (uuidv7 is
		// monotonic enough here only through the id order the server uses, so compare as sets per key).
		got := order("customerRequests", limit)
		if len(got) != 5 || got[0] != "a" || got[1] != "c" || got[4] != "e" {
			t.Fatalf("customerRequests limit %d: %v", limit, got)
		}
		got = order("customerRevenue", limit)
		if len(got) != 5 || got[0] != "c" || got[1] != "b" || got[4] != "e" {
			t.Fatalf("customerRevenue limit %d: %v", limit, got)
		}
	}
	// A cursor of another sort is refused.
	var p page[tracker.Issue]
	e.must(200, e.do("GET", O+"/issues?orderBy=customerRequests&limit=1", e.chen, nil)).json(t, &p)
	expectCode(t, e.do("GET", O+"/issues?orderBy=customerRevenue&limit=1&cursor="+url.QueryEscape(*p.NextCursor), e.chen, nil), 400, "validation_failed")
}

// A hidden issue's requests add nothing to the order or the paging of a restricted caller: many
// requests on the hidden issue change neither the visible order nor the cursor key.
func TestCustomers_IssueSortHidden(t *testing.T) {
	f := newTeamFixture(t)
	e, rita := f.e, f.restricted
	cust := f.hidden["customer"]
	e.newRequest(e.chen, uuid.MustParse(cust), map[string]any{"body": "v1", "issue": f.visible})

	snapshot := func(by string) ([]string, []int64) {
		t.Helper()
		var ids []string
		var keys []int64
		cursor := ""
		for {
			var p page[tracker.Issue]
			u := "/issues?orderBy=" + by + "&limit=1"
			if cursor != "" {
				u += "&cursor=" + url.QueryEscape(cursor)
			}
			e.must(200, e.do("GET", f.orgPath(u), rita, nil)).json(t, &p)
			for _, is := range p.Items {
				if strings.HasPrefix(is.Identifier, "HID-") {
					t.Fatalf("the restricted member's sorted list names the hidden issue %s", is.Identifier)
				}
				ids = append(ids, is.Identifier)
			}
			if p.NextCursor == nil {
				return ids, keys
			}
			raw, err := base64.RawURLEncoding.DecodeString(*p.NextCursor)
			if err != nil {
				t.Fatal(err)
			}
			var c struct {
				K *int64 `json:"k"`
			}
			if err := json.Unmarshal(raw, &c); err != nil || c.K == nil {
				t.Fatalf("cursor %s: %v", raw, err)
			}
			keys = append(keys, *c.K)
			cursor = *p.NextCursor
		}
	}
	for _, by := range []string{"customerRequests", "customerRevenue"} {
		ids0, keys0 := snapshot(by)
		for i := 0; i < 8; i++ {
			e.newRequest(e.chen, uuid.MustParse(cust), map[string]any{"body": "h", "issue": f.hidden["issue"]})
		}
		ids1, keys1 := snapshot(by)
		if !slices.Equal(ids0, ids1) || !slices.Equal(keys0, keys1) {
			t.Fatalf("%s: hidden requests changed the restricted list: %v %v -> %v %v", by, ids0, keys0, ids1, keys1)
		}
	}
}
