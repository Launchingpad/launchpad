package notify_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/netguard"
	"devops/internal/netguard/netguardtest"
	"devops/internal/notify"
	"devops/internal/platform"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// Outbound webhooks (LAUN-312, decisions-T90), with the real database, the
// real dispatcher and sender, and a fake receiver reached through the REAL
// netguard dialer.

const (
	whURLToken = "WEBHOOKURLTOKEN777"
	whURL      = "https://example.com/hooks/in?token=" + whURLToken
)

type whHit struct {
	Path, Query, Body string
	Header            http.Header
}

type fakeReceiver struct {
	*httptest.Server
	mu     sync.Mutex
	hits   []whHit
	status int
}

func newFakeReceiver(t *testing.T) *fakeReceiver {
	t.Helper()
	f := &fakeReceiver{}
	f.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.hits = append(f.hits, whHit{Path: r.URL.Path, Query: r.URL.RawQuery, Body: string(b), Header: r.Header.Clone()})
		status := f.status
		f.mu.Unlock()
		if status == 0 {
			status = 200
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte("REPLYBODYMARKER"))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeReceiver) setStatus(s int) { f.mu.Lock(); f.status = s; f.mu.Unlock() }
func (f *fakeReceiver) got() []whHit {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]whHit(nil), f.hits...)
}
func (f *fakeReceiver) reset() { f.mu.Lock(); f.hits = nil; f.mu.Unlock() }

func (f *fakeReceiver) client(t *testing.T) *http.Client {
	t.Helper()
	d := &netguard.Dialer{Policy: netguardtest.Loopback()}
	c := notify.NewChatClientFor(d)
	tr := c.Transport.(*http.Transport)
	addr := f.Listener.Addr().String()
	tr.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return d.DialContext(ctx, network, addr)
	}
	pool := x509.NewCertPool()
	pool.AddCert(f.Certificate())
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: "example.com"}
	return c
}

type whworld struct {
	*sworld
	recv  *fakeReceiver
	keys  *platform.WebhookKeyring
	admin *notify.WebhookAdmin
	disp  *notify.WebhookDispatcher
	send  *notify.WebhookSender
	logs  *lockedBuf
	team  uuid.UUID // ORB
	teamB uuid.UUID
}

func newWebhookWorld(t *testing.T) *whworld {
	t.Helper()
	sw := newSWorld(t)
	keys, err := platform.NewWebhookKeyring(slackKey)
	if err != nil {
		t.Fatal(err)
	}
	w := &whworld{sworld: sw, recv: newFakeReceiver(t), keys: keys, logs: &lockedBuf{}}
	log := slog.New(slog.NewTextHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	poster := notify.NewWebhookPoster(w.recv.client(t))
	w.admin = notify.NewWebhookAdmin(sw.pool, log, keys, poster)
	w.admin.SetClock(sw.clk.now)
	w.disp = notify.NewWebhookDispatcher(sw.pool, log)
	w.send = notify.NewWebhookSender(sw.pool, log, keys, poster)
	w.send.SetClock(sw.clk.now)
	if err := sw.pool.QueryRow(context.Background(), `SELECT id FROM teams WHERE key = $1`, testdb.TeamKey).Scan(&w.team); err != nil {
		t.Fatal(err)
	}
	tb, err := tracker.CreateTeamTx(context.Background(), sw.q, sw.org.ID, "BBB", "Team B", "")
	if err != nil {
		t.Fatal(err)
	}
	w.teamB = tb.ID
	w.dispatch() // the cursor starts here: no history
	return w
}

func (w *whworld) dispatch() notify.WebhookDispatchResult {
	w.t.Helper()
	res, err := w.disp.RunOnce(context.Background())
	if err != nil {
		w.t.Fatalf("dispatch: %v", err)
	}
	// Rows are made with the database's now(); the sender reads the fake clock.
	w.exec(`UPDATE outbound_webhook_deliveries SET created_at = $1, next_attempt_at = $1 WHERE state = 'pending' AND attempts = 0`, w.clk.now())
	return res
}

func (w *whworld) pass() notify.ChatResult {
	w.t.Helper()
	res, err := w.send.RunOnce(context.Background())
	if err != nil {
		w.t.Fatalf("webhook RunOnce: %v", err)
	}
	return res
}

func (w *whworld) hook(name string, team uuid.UUID, resources []string) notify.WebhookCreated {
	w.t.Helper()
	v, err := w.admin.Create(context.Background(), w.org.ID, w.user["chen"],
		notify.WebhookCreateInput{Name: name, TeamID: team, URL: whURL, Resources: resources})
	if err != nil {
		w.t.Fatalf("Create: %v", err)
	}
	return v
}

// rows lists the delivery log as "type:state[:skip]", oldest first.
func (w *whworld) rows() []string {
	w.t.Helper()
	rs, err := w.pool.Query(context.Background(), `SELECT event_type, state, coalesce(skip_reason, '') FROM outbound_webhook_deliveries ORDER BY event_seq, created_at, id`)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var typ, state, skip string
		if err := rs.Scan(&typ, &state, &skip); err != nil {
			w.t.Fatal(err)
		}
		s := typ + ":" + state
		if skip != "" {
			s += ":" + skip
		}
		out = append(out, s)
	}
	return out
}

func (w *whworld) want(want ...string) {
	w.t.Helper()
	if got := w.rows(); strings.Join(got, " ") != strings.Join(want, " ") {
		w.t.Fatalf("deliveries = %v, want %v", got, want)
	}
}

func verifySignature(t *testing.T, header, secret string, body []byte) {
	t.Helper()
	var ts string
	var sigs []string
	for _, p := range strings.Split(header, ",") {
		k, v, _ := strings.Cut(p, "=")
		switch k {
		case "t":
			ts = v
		case "v1":
			sigs = append(sigs, v)
		}
	}
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(ts + "." + string(body)))
	want := hex.EncodeToString(m.Sum(nil))
	for _, s := range sigs {
		if hmac.Equal([]byte(s), []byte(want)) {
			return
		}
	}
	t.Fatalf("no v1 of %q matches the secret", header)
}

func TestWebhook_DeliversSignedEnvelopeWithoutText(t *testing.T) {
	w := newWebhookWorld(t)
	created := w.hook("Receiver", w.team, nil)
	if !strings.HasPrefix(created.Secret, "whsec_") {
		t.Fatalf("secret %q", created.Secret)
	}
	is := w.createIssue("chen", tracker.CreateIssueInput{Title: "TOPSECRETTITLE", Description: "TOPSECRETBODY", Assignee: "alice"})
	w.comment("alice", is.Identifier, "SECRETCOMMENTTEXT")
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{Title: str("RENAMEDSECRET")})
	if res := w.dispatch(); res.Deliveries < 3 {
		t.Fatalf("dispatch %+v", res)
	}
	res := w.pass()
	if res.Sent < 3 {
		t.Fatalf("pass %+v rows %v", res, w.rows())
	}
	hits := w.recv.got()
	if len(hits) != res.Sent {
		t.Fatalf("hits %d, sent %d", len(hits), res.Sent)
	}
	types := map[string]bool{}
	for _, h := range hits {
		if h.Path != "/hooks/in" || h.Query != "token="+whURLToken {
			t.Errorf("url %s?%s", h.Path, h.Query)
		}
		verifySignature(t, h.Header.Get("Launchpad-Signature"), created.Secret, []byte(h.Body))
		if h.Header.Get("User-Agent") != notify.WebhookUserAgent || h.Header.Get("Content-Type") != "application/json" {
			t.Errorf("headers %v", h.Header)
		}
		var env notify.WebhookEnvelope
		if err := json.Unmarshal([]byte(h.Body), &env); err != nil {
			t.Fatal(err)
		}
		if env.ID.String() != h.Header.Get("Launchpad-Delivery") || env.Type != h.Header.Get("Launchpad-Event") ||
			env.OrgID != w.org.ID || env.TeamID != w.team || env.Seq == 0 {
			t.Errorf("envelope %+v vs headers %v", env, h.Header)
		}
		types[env.Type] = true
		for _, leak := range []string{"TOPSECRETTITLE", "TOPSECRETBODY", "SECRETCOMMENTTEXT", "RENAMEDSECRET", "alice@", "REPLYBODYMARKER"} {
			if strings.Contains(h.Body, leak) {
				t.Errorf("the body holds %q: %s", leak, h.Body)
			}
		}
	}
	for _, typ := range []string{events.IssueCreated, events.CommentCreated, events.IssueUpdated} {
		if !types[typ] {
			t.Errorf("no %s delivery: %v", typ, types)
		}
	}
	// The log holds counts and words, the webhook row the status.
	var status *int32
	var lastErr *string
	if err := w.pool.QueryRow(context.Background(), `SELECT last_status, last_error FROM outbound_webhooks WHERE id = $1`, created.ID).Scan(&status, &lastErr); err != nil {
		t.Fatal(err)
	}
	if status == nil || *status != 200 || lastErr != nil {
		t.Errorf("status %v error %v", status, lastErr)
	}
	// A replay of the feed makes no second delivery.
	before := len(w.rows())
	w.exec(`UPDATE webhook_cursors SET last_seq = 0`)
	w.dispatch()
	if len(w.rows()) != before {
		t.Errorf("a replay made rows: %d -> %d", before, len(w.rows()))
	}
	// Nothing secret in a log line.
	logs := w.logs.String()
	for _, leak := range []string{created.Secret, whURLToken, "example.com", "REPLYBODYMARKER", "Launchpad-Signature"} {
		if strings.Contains(logs, leak) {
			t.Errorf("the log holds %q", leak)
		}
	}
}

func TestWebhook_TeamScopeAndResources(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	w.hook("Orb all", w.team, nil)
	w.hook("Orb comments", w.team, []string{"comment"})
	w.hook("B only", w.teamB, nil)
	a := w.createIssue("chen", tracker.CreateIssueInput{Team: "ORB", Title: "a"})
	b := w.createIssue("chen", tracker.CreateIssueInput{Team: "BBB", Title: "b"})
	w.comment("chen", a.Identifier, "hi")
	// A relation between the two teams is all-of: neither webhook gets it.
	if _, err := w.svc.CreateRelation(ctx, w.org, w.user["chen"], a.Identifier, tracker.RelationInput{Type: "related", Issue: b.Identifier}); err != nil {
		t.Fatal(err)
	}
	// An org-level project (no team) and a project in both teams.
	if _, err := w.svc.CreateProject(ctx, w.org, w.user["chen"], tracker.CreateProjectInput{Name: "orgwide"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.CreateProject(ctx, w.org, w.user["chen"], tracker.CreateProjectInput{Name: "both", Teams: []string{"ORB", "BBB"}}); err != nil {
		t.Fatal(err)
	}
	w.dispatch()
	perHook := map[string][]string{}
	rs, err := w.pool.Query(ctx, `SELECT h.name, d.event_type FROM outbound_webhook_deliveries d JOIN outbound_webhooks h ON h.id = d.webhook_id ORDER BY d.event_seq`)
	if err != nil {
		t.Fatal(err)
	}
	for rs.Next() {
		var n, typ string
		if err := rs.Scan(&n, &typ); err != nil {
			t.Fatal(err)
		}
		perHook[n] = append(perHook[n], typ)
	}
	rs.Close()
	want := map[string]string{
		"Orb all":      "issue.created comment.created project.created",
		"Orb comments": "comment.created",
		"B only":       "issue.created project.created",
	}
	for name, w := range want {
		if got := strings.Join(perHook[name], " "); got != w {
			t.Errorf("%s got %q, want %q", name, got, w)
		}
	}
}

func TestWebhook_NoBacklogAndStaleEvents(t *testing.T) {
	w := newWebhookWorld(t)
	w.createIssue("chen", tracker.CreateIssueInput{Title: "before"})
	w.hook("Late", w.team, nil) // made after the event
	w.dispatch()
	w.want() // no backlog
	// An event older than 24 hours is not delivered.
	w.createIssue("chen", tracker.CreateIssueInput{Title: "old"})
	w.exec(`UPDATE events SET created_at = now() - interval '25 hours' WHERE seq = (SELECT max(seq) FROM events)`)
	w.exec(`UPDATE outbound_webhooks SET created_at = now() - interval '30 hours'`)
	if res := w.dispatch(); res.Stale == 0 {
		t.Errorf("dispatch %+v", res)
	}
	w.want()
}

func TestWebhook_RetriesAndDeadLetter(t *testing.T) {
	w := newWebhookWorld(t)
	w.hook("R", w.team, []string{"issue"})
	w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.dispatch()

	w.recv.setStatus(500)
	if res := w.pass(); res.Retried != 1 {
		t.Fatalf("pass %+v", res)
	}
	w.want("issue.created:pending")
	var attempts int
	var lastStatus *int32
	var lastErr *string
	q := `SELECT attempts, last_status, last_error FROM outbound_webhook_deliveries`
	if err := w.pool.QueryRow(context.Background(), q).Scan(&attempts, &lastStatus, &lastErr); err != nil {
		t.Fatal(err)
	}
	if attempts != 1 || lastStatus == nil || *lastStatus != 500 || lastErr == nil || *lastErr != notify.ChatUnavailable {
		t.Errorf("attempts %d status %v error %v", attempts, lastStatus, lastErr)
	}
	// Not due yet; due after the first delay; the same delivery id each time.
	if res := w.pass(); res.Sent+res.Retried != 0 {
		t.Errorf("sent before the delay: %+v", res)
	}
	w.clk.advance(notify.RetryDelays[0] + time.Second)
	w.recv.setStatus(200)
	if res := w.pass(); res.Sent != 1 {
		t.Fatalf("pass %+v", res)
	}
	hits := w.recv.got()
	if len(hits) != 2 || hits[0].Header.Get("Launchpad-Delivery") != hits[1].Header.Get("Launchpad-Delivery") || hits[0].Body != hits[1].Body {
		t.Errorf("a retry changed the delivery id or the body")
	}
	if hits[0].Header.Get("Launchpad-Signature") == hits[1].Header.Get("Launchpad-Signature") {
		t.Errorf("a retry did not get a fresh timestamp")
	}
	w.want("issue.created:sent")

	// Permanent answers are dead at once; a 404 retries; a 3xx is never followed.
	for status, wantState := range map[int]string{410: "dead", 400: "dead", 302: "dead", 404: "pending", 429: "pending"} {
		w.exec(`DELETE FROM outbound_webhook_deliveries`)
		w.exec(`INSERT INTO outbound_webhook_deliveries (org_id, webhook_id, event_seq, event_type, created_at, next_attempt_at)
			SELECT org_id, id, (SELECT max(seq) FROM events WHERE type = 'issue.created'), 'issue.created', $1, $1 FROM outbound_webhooks`, w.clk.now())
		w.recv.setStatus(status)
		w.pass()
		w.want("issue.created:" + wantState)
	}
}

func TestWebhook_SendTimeRechecks(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	hk := w.hook("S", w.team, []string{"issue"})
	w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.dispatch()

	// Switched off: the waiting rows are deleted at once (T90 #20).
	off := false
	if _, err := w.admin.Patch(ctx, w.org.ID, hk.ID, w.user["chen"], notify.WebhookPatchInput{Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	w.want()
	on := true
	if _, err := w.admin.Patch(ctx, w.org.ID, hk.ID, w.user["chen"], notify.WebhookPatchInput{Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	w.createIssue("chen", tracker.CreateIssueInput{Title: "y"})
	w.dispatch()
	w.want("issue.created:pending")

	// A row that is already claimed when the webhook goes off is skipped.
	w.exec(`UPDATE outbound_webhooks SET enabled = false`)
	w.pass()
	w.want("issue.created:skipped:disabled")
	w.exec(`UPDATE outbound_webhooks SET enabled = true`)

	// The resource is no longer ticked.
	for _, c := range []struct{ name, sql, reason string }{
		{"resource", `UPDATE outbound_webhooks SET resources = '{comment}'`, "not_selected"},
		{"team archived", `UPDATE teams SET archived_at = now() WHERE id = (SELECT team_id FROM outbound_webhooks)`, "gone"},
		{"another key", `UPDATE outbound_webhooks SET seal_scope = 'owh.other'`, "unreadable"},
		{"event gone", `DELETE FROM events WHERE seq = (SELECT event_seq FROM outbound_webhook_deliveries)`, "gone"},
	} {
		w.exec(`UPDATE outbound_webhooks SET enabled = true, resources = '{issue}', seal_scope = 'owh.' || org_id || '.' || id`)
		w.exec(`UPDATE teams SET archived_at = NULL`)
		w.exec(`UPDATE outbound_webhook_deliveries SET state = 'pending', skip_reason = NULL, next_attempt_at = $1`, w.clk.now())
		w.exec(c.sql)
		w.pass()
		w.want("issue.created:skipped:" + c.reason)
		if c.name == "event gone" {
			break
		}
	}
	if n := len(w.recv.got()); n != 0 {
		t.Errorf("%d deliveries were posted", n)
	}
}

func TestWebhook_RateCapDropsAndCounts(t *testing.T) {
	w := newWebhookWorld(t)
	hk := w.hook("C", w.team, []string{"issue"})
	w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.dispatch()
	w.exec(`INSERT INTO outbound_webhook_deliveries (org_id, webhook_id, event_seq, event_type, state, sent_at, created_at, next_attempt_at)
		SELECT org_id, id, 100000 + g, 'issue.updated', 'sent', $1, $1, $1 FROM outbound_webhooks, generate_series(1, $2) g`, w.clk.now(), notify.WebhookRateCap)
	if res := w.pass(); res.Skipped != 1 || res.Sent != 0 {
		t.Fatalf("pass %+v", res)
	}
	v, err := w.admin.Get(context.Background(), w.org.ID, hk.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.RateCappedCount != 1 {
		t.Errorf("rateCappedCount = %d", v.RateCappedCount)
	}
}

func TestWebhook_RotationOverlapSignsBoth(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	hk := w.hook("Rot", w.team, []string{"issue"})
	rot, err := w.admin.RotateSecret(ctx, w.org.ID, hk.ID, w.user["chen"])
	if err != nil {
		t.Fatal(err)
	}
	if rot.Secret == hk.Secret || rot.PreviousSecretUntil == nil {
		t.Fatalf("rotation %+v", rot)
	}
	w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.dispatch()
	w.pass()
	h := w.recv.got()[0].Header.Get("Launchpad-Signature")
	if strings.Count(h, "v1=") != 2 {
		t.Fatalf("header %q", h)
	}
	body := []byte(w.recv.got()[0].Body)
	verifySignature(t, h, rot.Secret, body)
	verifySignature(t, h, hk.Secret, body)
	// The new secret signs first.
	first := strings.Split(h, ",")[1]
	m := hmac.New(sha256.New, []byte(rot.Secret))
	ts := strings.TrimPrefix(strings.Split(h, ",")[0], "t=")
	m.Write([]byte(ts + "." + string(body)))
	if first != "v1="+hex.EncodeToString(m.Sum(nil)) {
		t.Errorf("the current secret is not first")
	}

	// After the overlap only the new secret signs.
	w.clk.advance(notify.WebhookSecretOverlap + time.Minute)
	w.recv.reset()
	w.createIssue("chen", tracker.CreateIssueInput{Title: "y"})
	w.dispatch()
	w.pass()
	h = w.recv.got()[0].Header.Get("Launchpad-Signature")
	if strings.Count(h, "v1=") != 1 {
		t.Fatalf("header after the overlap %q", h)
	}
	verifySignature(t, h, rot.Secret, []byte(w.recv.got()[0].Body))
	v, _ := w.admin.Get(ctx, w.org.ID, hk.ID)
	if v.PreviousSecretUntil != nil {
		t.Errorf("previousSecretUntil still set: %v", v.PreviousSecretUntil)
	}
	// The sender pass also dropped the retired secret from the row, so a dump of
	// the database holds only the current one (decisions-T90 #8).
	var prevNull, untilNull bool
	if err := w.pool.QueryRow(ctx, `SELECT secret_prev_enc IS NULL, secret_prev_until IS NULL FROM outbound_webhooks WHERE id = $1`, hk.ID).
		Scan(&prevNull, &untilNull); err != nil {
		t.Fatal(err)
	}
	if !prevNull || !untilNull {
		t.Errorf("the previous secret is still stored after the window: blob null %v, until null %v", prevNull, untilNull)
	}
}

// Every delay of the schedule, in order, with the injected clock: a delivery
// that keeps failing waits 1m, 5m, 30m, 2h, 12h, and the sixth failure is dead.
func TestWebhook_RetryScheduleAllDelaysThenDead(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	w.hook("Sched", w.team, []string{"issue"})
	w.createIssue("chen", tracker.CreateIssueInput{Title: "x"})
	w.dispatch()
	w.recv.setStatus(503)
	for i, delay := range notify.RetryDelays {
		if res := w.pass(); res.Retried != 1 || res.Dead != 0 {
			t.Fatalf("failure %d: %+v", i+1, res)
		}
		var attempts int
		var next time.Time
		if err := w.pool.QueryRow(ctx, `SELECT attempts, next_attempt_at FROM outbound_webhook_deliveries`).Scan(&attempts, &next); err != nil {
			t.Fatal(err)
		}
		if attempts != i+1 || !next.Equal(w.clk.now().Add(delay)) {
			t.Fatalf("failure %d: attempts %d, next %v, want %v", i+1, attempts, next, w.clk.now().Add(delay))
		}
		// Not due one second before the delay, due after it.
		w.clk.advance(delay - time.Second)
		if res := w.pass(); res.Retried+res.Dead+res.Sent != 0 {
			t.Fatalf("sent %d seconds early: %+v", 1, res)
		}
		w.clk.advance(time.Second)
	}
	if res := w.pass(); res.Dead != 1 || res.Retried != 0 {
		t.Fatalf("sixth failure: %+v", res)
	}
	w.want("issue.created:dead")
	w.clk.advance(24 * time.Hour)
	if res := w.pass(); res.Sent+res.Retried+res.Dead != 0 {
		t.Errorf("a dead delivery was tried again: %+v", res)
	}
}

func TestWebhook_TestPingAndNoSecretInView(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	hk := w.hook("P", w.team, []string{})
	if _, err := w.admin.Test(ctx, w.org.ID, hk.ID); err != nil {
		t.Fatalf("Test: %v", err)
	}
	h := w.recv.got()[0]
	verifySignature(t, h.Header.Get("Launchpad-Signature"), hk.Secret, []byte(h.Body))
	if h.Header.Get("Launchpad-Event") != "ping" || !strings.Contains(h.Body, `"type":"ping"`) {
		t.Errorf("ping %v %s", h.Header, h.Body)
	}
	// Another org's id is not found and takes no token.
	if _, err := w.admin.Test(ctx, uuid.New(), hk.ID); err == nil {
		t.Error("a webhook of another org was tested")
	}
	// The views never hold the URL or a secret.
	list, err := w.admin.List(ctx, w.org.ID)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(list)
	for _, leak := range []string{whURLToken, hk.Secret, "hooks/in", "whsec_"} {
		if strings.Contains(string(b), leak) {
			t.Errorf("the list holds %q: %s", leak, b)
		}
	}
	if list.Items[0].Host != "example.com" {
		t.Errorf("host %q", list.Items[0].Host)
	}
	// The sealed blobs are not the plaintext and carry their own scope.
	var urlEnc, secEnc []byte
	if err := w.pool.QueryRow(ctx, `SELECT url_enc, secret_enc FROM outbound_webhooks WHERE id = $1`, hk.ID).Scan(&urlEnc, &secEnc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(urlEnc), whURLToken) || strings.Contains(string(secEnc), "whsec_") {
		t.Error("a blob holds the plaintext")
	}
	scope := "owh." + w.org.ID.String() + "." + hk.ID.String()
	if pt, err := w.keys.OpenFor(platform.WebhookColSecret, scope, secEnc); err != nil || string(pt) != hk.Secret {
		t.Errorf("secret blob does not open: %v", err)
	}
	if _, err := w.keys.OpenFor(platform.WebhookColSecret, "owh."+w.org.ID.String()+"."+uuid.NewString(), secEnc); err == nil {
		t.Error("the blob opens under another webhook's scope")
	}
	if _, err := w.keys.OpenFor(platform.WebhookColURL, scope, secEnc); err == nil {
		t.Error("the secret blob opens as a URL blob")
	}
	// The events of the writes carry ids only.
	var payloads string
	if err := w.pool.QueryRow(ctx, `SELECT coalesce(string_agg(payload::text || scope, ' '), '') FROM events WHERE type = 'webhook.updated'`).Scan(&payloads); err != nil {
		t.Fatal(err)
	}
	for _, leak := range []string{whURLToken, hk.Secret, "example.com", `"P"`} {
		if strings.Contains(payloads, leak) {
			t.Errorf("an event holds %q: %s", leak, payloads)
		}
	}
	if !strings.Contains(payloads, "admin") {
		t.Errorf("webhook.updated is not admin scope: %s", payloads)
	}
}

func TestWebhook_Limits(t *testing.T) {
	w := newWebhookWorld(t)
	ctx := context.Background()
	for i := 0; i < notify.WebhookMaxPerOrg; i++ {
		w.hook("h"+strconv.Itoa(i), w.team, nil)
	}
	_, err := w.admin.Create(ctx, w.org.ID, w.user["chen"], notify.WebhookCreateInput{Name: "extra", TeamID: w.team, URL: whURL})
	if err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("the 11th webhook: %v", err)
	}
	if _, err := w.admin.Create(ctx, w.org.ID, w.user["chen"], notify.WebhookCreateInput{Name: "H1", TeamID: w.team, URL: whURL}); err == nil {
		t.Error("a name taken ignoring case was accepted")
	}
}
