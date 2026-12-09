package api

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/netguard"
	"devops/internal/netguard/netguardtest"
	"devops/internal/notify"
	"devops/internal/platform"
)

// The outbound webhook routes (LAUN-312, docs/internal/decisions-T90-outbound-webhooks.md).

const (
	whAPISecretToken = "APIOUTBOUNDURLTOKEN909"
	whAPIURL         = "https://hooks.example.com/in/" + whAPISecretToken
	whPath           = O + "/webhooks"
)

type apiReceiver struct {
	*httptest.Server
	mu   sync.Mutex
	hits int
	sig  string
}

func (f *apiReceiver) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

// newWebhookEnv is an env with the webhooks wired to a fake receiver through
// the real netguard dialer (test policy: 127.0.0.1 only).
func newWebhookEnv(t *testing.T, withKey bool) (*env, *apiReceiver) {
	t.Helper()
	f := &apiReceiver{}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		f.mu.Lock()
		f.hits++
		f.sig = r.Header.Get("Launchpad-Signature")
		f.mu.Unlock()
		w.WriteHeader(200)
	}))
	t.Cleanup(f.Close)
	d := &netguard.Dialer{Policy: netguardtest.Loopback()}
	c := notify.NewChatClientFor(d)
	tr := c.Transport.(*http.Transport)
	addr := f.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return d.DialContext(ctx, network, addr)
	}
	pool := x509.NewCertPool()
	pool.AddCert(f.Certificate())
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: "hooks.example.com"}
	e := newEnvWith(t, envOpts{configure: func(e *env, s *Server) {
		var keys *platform.WebhookKeyring
		if withKey {
			var err error
			if keys, err = platform.NewWebhookKeyring([]byte("0123456789abcdef0123456789abcdef")); err != nil {
				t.Fatal(err)
			}
		}
		log := slog.New(slog.NewTextHandler(io.MultiWriter(tWriter{t}, e.logs), &slog.HandlerOptions{Level: slog.LevelDebug}))
		s.Webhooks = notify.NewWebhookAdmin(e.pool, log, keys, notify.NewWebhookPoster(c))
	}})
	return e, f
}

func (e *env) createWebhook(token string, body map[string]any) notify.WebhookCreated {
	e.t.Helper()
	var v notify.WebhookCreated
	e.must(201, e.do("POST", whPath, token, body)).json(e.t, &v)
	return v
}

func (e *env) whBody(name string) map[string]any {
	return map[string]any{"name": name, "teamId": e.chatTeam(), "url": whAPIURL}
}

func TestWebhooks_Auth(t *testing.T) {
	e, f := newWebhookEnv(t, true)
	own := e.createWebhook(e.chen, e.whBody("Own"))
	ann := e.newHuman("ann", "ann@example.com", "member")
	annAdminScope, _ := e.newToken(ann.ID, tokenOpts{})
	readOnly, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	exp := time.Now().Add(time.Hour)
	if _, err := e.pool.Exec(context.Background(), `UPDATE org_members SET role = 'admin' WHERE user_id = $1`, e.user("claude").ID); err != nil {
		t.Fatal(err)
	}
	agentAdmin, _ := e.newToken(e.user("claude").ID, tokenOpts{expires: &exp})
	one := whPath + "/" + own.ID.String()
	routes := []struct{ method, path string }{
		{"GET", whPath}, {"POST", whPath}, {"GET", one}, {"PATCH", one}, {"DELETE", one},
		{"POST", one + "/rotate-secret"}, {"GET", one + "/deliveries"}, {"POST", one + "/test"},
		{"POST", one + "/deliveries/" + uuid.NewString() + "/redeliver"},
	}
	before := e.countEvents("webhook.updated")
	for _, c := range routes {
		expectCode(t, e.do(c.method, c.path, "", e.whBody("x")), 401, "unauthenticated")
		expectCode(t, e.do(c.method, c.path, e.claude, e.whBody("x")), 403, "insufficient_scope")
		expectCode(t, e.do(c.method, c.path, readOnly, e.whBody("x")), 403, "insufficient_scope")
		expectCode(t, e.do(c.method, c.path, annAdminScope, e.whBody("x")), 403, "forbidden")
		expectCode(t, e.do(c.method, c.path, agentAdmin, e.whBody("x")), 403, "forbidden")
	}
	if n := e.countEvents("webhook.updated"); n != before {
		t.Fatalf("a refused request emitted %d events", n-before)
	}
	var rows int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM outbound_webhooks`).Scan(&rows)
	if rows != 1 {
		t.Fatalf("a refused request changed the webhooks: %d rows", rows)
	}
	if f.count() != 0 {
		t.Fatal("a refused test posted")
	}
}

func TestWebhooks_CreateShowsSecretOnce(t *testing.T) {
	e, _ := newWebhookEnv(t, true)
	r := e.do("POST", whPath, e.chen, e.whBody("Eng"))
	if r.status != 201 || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("create = %d %v", r.status, r.header)
	}
	var v notify.WebhookCreated
	r.json(t, &v)
	if !strings.HasPrefix(v.Secret, "whsec_") || v.Host != "hooks.example.com" || !v.Enabled || len(v.Resources) != len(notify.WebhookResources) {
		t.Fatalf("created %+v", v)
	}
	if strings.Contains(string(r.body), whAPISecretToken) {
		t.Fatalf("the response holds the URL: %s", r.body)
	}
	one := whPath + "/" + v.ID.String()
	for _, path := range []string{whPath, one} {
		g := e.do("GET", path, e.chen, nil)
		if g.status != 200 || strings.Contains(string(g.body), v.Secret) || strings.Contains(string(g.body), whAPISecretToken) ||
			strings.Contains(string(g.body), `"secret"`) {
			t.Fatalf("GET %s = %d %s", path, g.status, g.body)
		}
	}
	// PATCH: rename, resources, off; the URL never comes back; the secret is not in the answer.
	p := e.do("PATCH", one, e.chen, map[string]any{"name": "Eng 2", "resources": []string{"issue"}, "enabled": false, "url": whAPIURL + "2"})
	if p.status != 200 || strings.Contains(string(p.body), whAPISecretToken) || strings.Contains(string(p.body), `"secret"`) {
		t.Fatalf("PATCH = %d %s", p.status, p.body)
	}
	var pv notify.WebhookView
	p.json(t, &pv)
	if pv.Name != "Eng 2" || pv.Enabled || len(pv.Resources) != 1 {
		t.Fatalf("patched %+v", pv)
	}
	// Rotation: a new secret once, the old one valid for the overlap.
	rr := e.do("POST", one+"/rotate-secret", e.chen, nil)
	if rr.status != 200 || rr.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("rotate = %d %v", rr.status, rr.header)
	}
	var rv notify.WebhookCreated
	rr.json(t, &rv)
	if rv.Secret == "" || rv.Secret == v.Secret || rv.PreviousSecretUntil == nil {
		t.Fatalf("rotated %+v", rv)
	}
	// An empty body is fine for the rotation; an Idempotency-Key is not.
	expectCode(t, e.do("POST", one+"/rotate-secret", e.chen, nil, "Idempotency-Key", "k"), 400, "bad_request")
	// Delete is idempotent and emits once.
	e.must(204, e.do("DELETE", one, e.chen, nil))
	e.must(204, e.do("DELETE", one, e.chen, nil))
	expectCode(t, e.do("GET", one, e.chen, nil), 404, "not_found")
	if n := e.countEvents("webhook.updated"); n != 4 { // created, updated, rotated, deleted
		t.Fatalf("webhook.updated events = %d, want 4", n)
	}
}

func TestWebhooks_Validation(t *testing.T) {
	e, _ := newWebhookEnv(t, true)
	post := func(body map[string]any, hdr ...string) resp { return e.do("POST", whPath, e.chen, body, hdr...) }
	bad := func(name string, mod func(m map[string]any)) {
		t.Helper()
		m := e.whBody("ok")
		mod(m)
		r := post(m)
		if r.status != 400 {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
		if strings.Contains(string(r.body), "10.0.0.1") && strings.Contains(string(r.body), "hooks") {
			t.Errorf("%s: the error names the value: %s", name, r.body)
		}
	}
	bad("no name", func(m map[string]any) { m["name"] = "" })
	bad("long name", func(m map[string]any) { m["name"] = strings.Repeat("n", 41) })
	bad("no team", func(m map[string]any) { delete(m, "teamId") })
	bad("unknown team", func(m map[string]any) { m["teamId"] = someID })
	bad("no url", func(m map[string]any) { delete(m, "url") })
	bad("http", func(m map[string]any) { m["url"] = "http://hooks.example.com/x" })
	bad("userinfo", func(m map[string]any) { m["url"] = "https://user:pw@hooks.example.com/x" })
	bad("loopback", func(m map[string]any) { m["url"] = "https://127.0.0.1/x" })
	bad("private", func(m map[string]any) { m["url"] = "https://10.0.0.1/x" })
	bad("link local", func(m map[string]any) { m["url"] = "https://169.254.169.254/latest/meta-data" })
	bad("ipv6 loopback", func(m map[string]any) { m["url"] = "https://[::1]/x" })
	bad("decimal ip", func(m map[string]any) { m["url"] = "https://2130706433/x" })
	bad("localhost", func(m map[string]any) { m["url"] = "https://localhost/x" })
	bad("internal name", func(m map[string]any) { m["url"] = "https://db.internal/x" })
	bad("fragment", func(m map[string]any) { m["url"] = "https://hooks.example.com/x#f" })
	bad("space", func(m map[string]any) { m["url"] = "https://hooks.example.com/a b" })
	bad("long url", func(m map[string]any) { m["url"] = "https://hooks.example.com/" + strings.Repeat("a", 1100) })
	bad("unknown resource", func(m map[string]any) { m["resources"] = []string{"issue", "member"} })
	bad("unknown field", func(m map[string]any) { m["secret"] = "whsec_mine" }) // no receiver-chosen secret
	// A secret never goes through the Idempotency-Key store.
	if r := post(e.whBody("x"), "Idempotency-Key", "k1"); r.status != 400 || !strings.Contains(string(r.body), "Idempotency-Key") {
		t.Fatalf("Idempotency-Key on POST: %d %s", r.status, r.body)
	}
	if r := e.do("POST", whPath, e.chen, "not json"); r.status != 400 {
		t.Fatalf("non-object body: %d", r.status)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM outbound_webhooks`).Scan(&n)
	if n != 0 {
		t.Fatalf("a refused create wrote %d rows", n)
	}
	// An empty resource list is allowed; a name taken ignoring case is 409.
	ok := e.whBody("Same")
	ok["resources"] = []string{}
	v := e.createWebhook(e.chen, ok)
	if len(v.Resources) != 0 {
		t.Fatalf("resources %v", v.Resources)
	}
	expectCode(t, post(e.whBody("SAME")), 409, "conflict")
	e.must(200, e.do("PATCH", whPath+"/"+v.ID.String(), e.chen, map[string]any{"url": "https://hooks.example.com/ok"}))
	for _, bad := range []string{"http://x.example.com/", "https://127.0.0.1/", "https://localhost/"} {
		expectCode(t, e.do("PATCH", whPath+"/"+v.ID.String(), e.chen, map[string]any{"url": bad}), 400, "validation_failed")
	}
}

func TestWebhooks_CapAndNoKey(t *testing.T) {
	e, _ := newWebhookEnv(t, true)
	for i := 0; i < notify.WebhookMaxPerOrg; i++ {
		e.createWebhook(e.chen, e.whBody("h"+string(rune('a'+i))))
	}
	expectCode(t, e.do("POST", whPath, e.chen, e.whBody("over")), 409, "integration_limit")
	var l notify.WebhookList
	e.must(200, e.do("GET", whPath, e.chen, nil)).json(t, &l)
	if !l.Available || l.Limit != notify.WebhookMaxPerOrg || len(l.Items) != notify.WebhookMaxPerOrg {
		t.Fatalf("list %+v", l)
	}

	e2, _ := newWebhookEnv(t, false)
	expectCode(t, e2.do("POST", whPath, e2.chen, e2.whBody("x")), 409, "encryption_unavailable")
	var l2 notify.WebhookList
	e2.must(200, e2.do("GET", whPath, e2.chen, nil)).json(t, &l2)
	if l2.Available {
		t.Fatal("available without a key")
	}
}

func TestWebhooks_TestPingAndDeliveries(t *testing.T) {
	e, f := newWebhookEnv(t, true)
	v := e.createWebhook(e.chen, e.whBody("P"))
	one := whPath + "/" + v.ID.String()
	e.must(200, e.do("POST", one+"/test", e.chen, nil))
	if f.count() != 1 || !strings.HasPrefix(f.sig, "t=") || !strings.Contains(f.sig, ",v1=") {
		t.Fatalf("hits %d sig %q", f.count(), f.sig)
	}
	if r := e.do("POST", one+"/test", e.chen, nil, "Idempotency-Key", "k"); r.status != 400 {
		t.Fatalf("Idempotency-Key on test: %d", r.status)
	}
	var g notify.WebhookView
	e.must(200, e.do("GET", one, e.chen, nil)).json(t, &g)
	if g.LastOkAt == nil || g.LastStatus == nil || *g.LastStatus != 200 || g.LastError != nil {
		t.Fatalf("status %+v", g)
	}
	// The log: a row with no body, header or URL.
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO outbound_webhook_deliveries (org_id, webhook_id, event_seq, event_type, state, attempts, last_status, last_error)
		VALUES ($1, $2, 5, 'issue.updated', 'dead', 6, 500, 'chat_unavailable')`, e.orgID, v.ID); err != nil {
		t.Fatal(err)
	}
	var dl notify.WebhookDeliveryList
	r := e.must(200, e.do("GET", one+"/deliveries", e.chen, nil))
	r.json(t, &dl)
	if len(dl.Items) != 1 || dl.Items[0].State != "dead" || dl.Items[0].Attempts != 6 || *dl.Items[0].LastStatus != 500 {
		t.Fatalf("deliveries %+v", dl)
	}
	var raw map[string][]map[string]any
	_ = json.Unmarshal(r.body, &raw)
	for k := range raw["items"][0] {
		switch k {
		case "id", "eventSeq", "eventType", "state", "skipReason", "attempts", "nextAttemptAt", "lastStatus", "lastError", "createdAt", "sentAt", "redeliveredAt":
		default:
			t.Errorf("unexpected key %q in a delivery", k)
		}
	}
	expectCode(t, e.do("GET", one+"/deliveries?limit=0", e.chen, nil), 400, "validation_failed")
	expectCode(t, e.do("GET", one+"/deliveries?limit=101", e.chen, nil), 400, "validation_failed")
	e.must(200, e.do("GET", one+"/deliveries?limit=100", e.chen, nil))
	// The test is limited: 6 a minute (burst) per org.
	var limited bool
	for i := 0; i < 10 && !limited; i++ {
		limited = e.do("POST", one+"/test", e.chen, nil).status == 429
	}
	if !limited {
		t.Error("the test route is not rate limited")
	}
}

func TestWebhooks_CrossOrg(t *testing.T) {
	e, f := newWebhookEnv(t, true)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	both, _ := e.newToken(chen.ID, tokenOpts{})
	const A = "/api/v1/orgs/acme/webhooks"
	var av notify.WebhookCreated
	e.must(201, e.do("POST", A, both, map[string]any{"name": "Acme", "teamId": e.teamOfOrg(acmeID), "url": "https://hooks.example.com/acme"})).json(t, &av)
	var l notify.WebhookList
	e.must(200, e.do("GET", whPath, both, nil)).json(t, &l)
	if len(l.Items) != 0 {
		t.Fatalf("leak %+v", l)
	}
	orbit := e.createWebhook(both, e.whBody("Orbit"))
	for _, c := range []struct{ m, p string }{
		{"GET", whPath + "/" + av.ID.String()}, {"PATCH", whPath + "/" + av.ID.String()},
		{"POST", whPath + "/" + av.ID.String() + "/rotate-secret"}, {"GET", whPath + "/" + av.ID.String() + "/deliveries"},
		{"POST", whPath + "/" + av.ID.String() + "/test"}, {"DELETE", whPath + "/" + av.ID.String()},
		{"POST", whPath + "/" + av.ID.String() + "/deliveries/" + uuid.NewString() + "/redeliver"},
	} {
		r := e.do(c.m, c.p, both, map[string]any{"name": "hijack"})
		if c.m == "DELETE" {
			if r.status != 204 {
				t.Fatalf("cross-org DELETE = %d %s", r.status, r.body)
			}
			continue
		}
		expectCode(t, r, 404, "not_found")
	}
	for _, c := range []struct{ m, p string }{
		{"GET", A + "/" + orbit.ID.String()}, {"PATCH", A + "/" + orbit.ID.String()}, {"POST", A + "/" + orbit.ID.String() + "/test"},
	} {
		expectCode(t, e.do(c.m, c.p, both, map[string]any{"name": "hijack"}), 404, "not_found")
	}
	if f.count() != 0 {
		t.Fatalf("a cross-org test was posted (%d)", f.count())
	}
	// A token pinned to orbit cannot reach acme's routes.
	for _, c := range []struct{ m, p string }{{"GET", A}, {"POST", A}, {"GET", A + "/" + av.ID.String()}} {
		expectCode(t, e.do(c.m, c.p, e.chen, e.whBody("x")), 404, "not_found")
	}
	// A team of another org in a body is 400 on POST and PATCH; nothing is written.
	acmeTeam := e.teamOfOrg(acmeID)
	expectCode(t, e.do("POST", whPath, both, map[string]any{"name": "X", "teamId": acmeTeam, "url": whAPIURL}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", whPath+"/"+orbit.ID.String(), both, map[string]any{"teamId": acmeTeam}), 400, "validation_failed")
	expectCode(t, e.do("PATCH", A+"/"+av.ID.String(), both, map[string]any{"teamId": e.chatTeam()}), 400, "validation_failed")
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM outbound_webhooks WHERE org_id = $1 AND name = 'Acme'`, acmeID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("acme row = %d (%v)", n, err)
	}
	// The same name may exist in two orgs; the events are per org.
	e.must(201, e.do("POST", A, both, map[string]any{"name": "Orbit", "teamId": acmeTeam, "url": "https://hooks.example.com/acme2"}))
	var orbitEvents int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM events WHERE org_id = $1 AND type = 'webhook.updated'`, e.orgID).Scan(&orbitEvents)
	if orbitEvents != 1 {
		t.Fatalf("orbit has %d webhook events, want 1", orbitEvents)
	}
}

// A team that has webhooks cannot be deleted (T90 #5); an archived team is refused.
func TestWebhooks_TeamDeleteAndArchive(t *testing.T) {
	e, _ := newWebhookEnv(t, true)
	var second string
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO teams (org_id, key, name) VALUES ($1, 'SEC', 'Second') RETURNING id::text`, e.orgID).Scan(&second); err != nil {
		t.Fatal(err)
	}
	v := e.createWebhook(e.chen, map[string]any{"name": "S", "teamId": second, "url": whAPIURL})
	expectCode(t, e.do("DELETE", O+"/teams/SEC", e.chen, nil), 409, "team_in_use")
	e.must(204, e.do("DELETE", whPath+"/"+v.ID.String(), e.chen, nil))
	if r := e.do("DELETE", O+"/teams/SEC", e.chen, nil); r.status != 204 {
		t.Fatalf("team delete = %d %s", r.status, r.body)
	}
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO teams (org_id, key, name, archived_at) VALUES ($1, 'ARC', 'Archived', now())`, e.orgID); err != nil {
		t.Fatal(err)
	}
	var arc string
	_ = e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE key = 'ARC'`).Scan(&arc)
	expectCode(t, e.do("POST", whPath, e.chen, map[string]any{"name": "A", "teamId": arc, "url": whAPIURL}), 400, "validation_failed")
}

// The URL and the secrets are in no log line, event, idempotency row or response.
func TestWebhooks_SecretNeverLeaks(t *testing.T) {
	e, f := newWebhookEnv(t, true)
	var bodies []string
	add := func(r resp) { bodies = append(bodies, string(r.body)) }
	r := e.do("POST", whPath, e.chen, e.whBody("Eng"))
	var v notify.WebhookCreated
	r.json(t, &v)
	// The create and the rotation answers show the secret once, never the URL.
	if strings.Contains(string(r.body), whAPISecretToken) {
		t.Errorf("the create answer holds the URL")
	}
	one := whPath + "/" + v.ID.String()
	bad := e.whBody("Bad")
	bad["url"] = whAPIURL + "#frag"
	add(e.do("POST", whPath, e.chen, bad))
	add(e.do("PATCH", one, e.chen, map[string]any{"url": whAPIURL + "#frag"}))
	add(e.do("PATCH", one, e.chen, map[string]any{"url": whAPIURL, "resources": []string{"comment"}}))
	add(e.do("GET", whPath, e.chen, nil))
	add(e.do("GET", one, e.chen, nil))
	add(e.do("POST", one+"/test", e.chen, nil))
	rot := e.do("POST", one+"/rotate-secret", e.chen, nil)
	var rv notify.WebhookCreated
	rot.json(t, &rv)
	if strings.Contains(string(rot.body), whAPISecretToken) || strings.Contains(string(rot.body), v.Secret) {
		t.Errorf("the rotation answer holds the URL or the old secret")
	}
	f.Close()
	add(e.do("POST", one+"/test", e.chen, nil))
	add(e.do("GET", one+"/deliveries", e.chen, nil))
	for _, b := range bodies {
		if strings.Contains(b, whAPISecretToken) || strings.Contains(b, v.Secret) || strings.Contains(b, rv.Secret) {
			t.Errorf("a response holds a secret: %s", b)
		}
	}
	if l := e.logs.String(); strings.Contains(l, whAPISecretToken) || strings.Contains(l, v.Secret) || strings.Contains(l, rv.Secret) || strings.Contains(l, "hooks.example.com") {
		t.Errorf("log holds a secret or the host: %s", l)
	}
	for _, q := range []string{
		`SELECT coalesce(string_agg(payload::text, ' '), '') FROM events`,
		`SELECT coalesce(string_agg(t::text, ' '), '') FROM idempotency_keys t`,
		`SELECT coalesce(string_agg(s::text, ' '), '') FROM outbound_webhook_deliveries s`,
	} {
		var text string
		if err := e.pool.QueryRow(context.Background(), q).Scan(&text); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, whAPISecretToken) || strings.Contains(text, v.Secret) || strings.Contains(text, rv.Secret) {
			t.Errorf("stored in clear (%s)", q)
		}
	}
}

// LAUN-374 (T124): the redelivery route, the log filter and paging, over HTTP.
func TestWebhooks_RedeliverFilterAndPaging(t *testing.T) {
	e, _ := newWebhookEnv(t, true)
	ctx := context.Background()
	v := e.createWebhook(e.chen, e.whBody("R"))
	one := whPath + "/" + v.ID.String()
	ins := func(seq int, state string) uuid.UUID {
		var id uuid.UUID
		if err := e.pool.QueryRow(ctx, `INSERT INTO outbound_webhook_deliveries (org_id, webhook_id, event_seq, event_type, state, sent_at, created_at)
			VALUES ($1, $2, $3::int, 'issue.updated', $4::text, CASE WHEN $4::text = 'sent' THEN now() END, now() + ($3::int * interval '1 second')) RETURNING id`,
			e.orgID, v.ID, seq, state).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	dead := ins(1, "dead")
	sent := ins(2, "sent")
	ins(3, "dead")
	ins(4, "skipped")
	ins(5, "dead")

	var l notify.WebhookDeliveryList
	e.must(200, e.do("GET", one+"/deliveries?state=dead", e.chen, nil)).json(t, &l)
	if len(l.Items) != 3 || l.NextCursor != nil {
		t.Fatalf("dead filter: %+v", l)
	}
	expectCode(t, e.do("GET", one+"/deliveries?state=bogus", e.chen, nil), 400, "validation_failed")
	expectCode(t, e.do("GET", one+"/deliveries?cursor=zzz", e.chen, nil), 400, "validation_failed")
	// Paging: 2 + 2 + 1, newest first, no row twice.
	seen := map[uuid.UUID]bool{}
	cursor, pages := "", 0
	for {
		path := one + "/deliveries?limit=2"
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		var pg notify.WebhookDeliveryList
		e.must(200, e.do("GET", path, e.chen, nil)).json(t, &pg)
		pages++
		for _, it := range pg.Items {
			if seen[it.ID] {
				t.Fatalf("row %s on two pages", it.ID)
			}
			seen[it.ID] = true
		}
		if pg.NextCursor == nil {
			break
		}
		cursor = *pg.NextCursor
	}
	if pages != 3 || len(seen) != 5 {
		t.Fatalf("pages %d rows %d", pages, len(seen))
	}

	// Redeliver: a dead row goes pending with the same id; the event is ids only.
	r := e.must(200, e.do("POST", one+"/deliveries/"+dead.String()+"/redeliver", e.chen, nil))
	var dv notify.WebhookDeliveryView
	r.json(t, &dv)
	if dv.ID != dead || dv.State != "pending" || dv.Attempts != 0 || dv.RedeliveredAt == nil {
		t.Fatalf("redelivered %+v", dv)
	}
	var ev string
	if err := e.pool.QueryRow(ctx, `SELECT payload::text FROM events WHERE org_id = $1 AND type = 'webhook.updated' ORDER BY seq DESC LIMIT 1`, e.orgID).Scan(&ev); err != nil ||
		!strings.Contains(ev, `"redelivered"`) || strings.Contains(ev, "example.com") {
		t.Fatalf("event %s (%v)", ev, err)
	}
	// Again (now pending) and a sent row: 409. Unknown delivery: 404. Bad id: 404.
	expectCode(t, e.do("POST", one+"/deliveries/"+dead.String()+"/redeliver", e.chen, nil), 409, "conflict")
	expectCode(t, e.do("POST", one+"/deliveries/"+sent.String()+"/redeliver", e.chen, nil), 409, "conflict")
	expectCode(t, e.do("POST", one+"/deliveries/"+uuid.NewString()+"/redeliver", e.chen, nil), 404, "not_found")
	expectCode(t, e.do("POST", one+"/deliveries/nope/redeliver", e.chen, nil), 404, "not_found")
	// A switched-off webhook refuses.
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"enabled": false}))
	var skipped uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM outbound_webhook_deliveries WHERE state = 'dead' LIMIT 1`).Scan(&skipped); err != nil {
		t.Fatal(err)
	}
	expectCode(t, e.do("POST", one+"/deliveries/"+skipped.String()+"/redeliver", e.chen, nil), 409, "conflict")
}

// The per-event-type choice over HTTP (T124 #3).
func TestWebhooks_EventTypes(t *testing.T) {
	e, _ := newWebhookEnv(t, true)
	body := e.whBody("E")
	body["resources"] = []string{"issue", "comment"}
	body["eventTypes"] = []string{"issue.updated", "issue.created"}
	var v notify.WebhookCreated
	e.must(201, e.do("POST", whPath, e.chen, body)).json(t, &v)
	if strings.Join(v.EventTypes, " ") != "issue.created issue.updated" { // canonical order
		t.Fatalf("eventTypes %v", v.EventTypes)
	}
	one := whPath + "/" + v.ID.String()
	bad := e.whBody("B")
	bad["eventTypes"] = []string{"issue.exploded"}
	expectCode(t, e.do("POST", whPath, e.chen, bad), 400, "validation_failed")
	bad["eventTypes"] = []string{"project.created"} // resource not ticked (default is all, so narrow it)
	bad["resources"] = []string{"issue"}
	expectCode(t, e.do("POST", whPath, e.chen, bad), 400, "validation_failed")
	// A PATCH of resources that drops the resource of a kept type is refused ...
	expectCode(t, e.do("PATCH", one, e.chen, map[string]any{"resources": []string{"comment"}}), 400, "validation_failed")
	// ... unless the types are sent too; [] removes the narrowing; absent keeps it.
	var g notify.WebhookView
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"name": "E2"})).json(t, &g)
	if len(g.EventTypes) != 2 {
		t.Fatalf("a PATCH without eventTypes changed them: %v", g.EventTypes)
	}
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"resources": []string{"comment"}, "eventTypes": []string{"comment.created"}})).json(t, &g)
	if strings.Join(g.EventTypes, " ") != "comment.created" {
		t.Fatalf("eventTypes %v", g.EventTypes)
	}
	e.must(200, e.do("PATCH", one, e.chen, map[string]any{"eventTypes": []string{}})).json(t, &g)
	if len(g.EventTypes) != 0 {
		t.Fatalf("eventTypes %v", g.EventTypes)
	}
}
