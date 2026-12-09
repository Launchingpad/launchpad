package api

import (
	"context"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"devops/internal/emailchange"
)

// Change my login email (LAUN-298, docs/internal/decisions-T88-profile-email-leave.md).

const (
	ecPath    = "/api/v1/me/email-change"
	ecConfirm = ecPath + "/confirm"
	ecOld     = "/api/v1/email-change/old-address"
	ecResend  = ecPath + "/resend"
)

var (
	fragment = regexp.MustCompile(`/email-change#([A-Za-z0-9_-]{43})`)
)

// testClock is a mutable clock for the expiry tests.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *testClock) Add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// ecMailsTo returns the email-change mails sent to addr, oldest first.
func (e *env) ecMailsTo(addr string) []sentText {
	var out []sentText
	for _, m := range e.ecmail.all() {
		if m.to == addr {
			out = append(out, m)
		}
	}
	return out
}

// ecCode is the code in the last mail to addr ("" when it holds none).
func (e *env) ecCode(addr string) string {
	ms := e.ecMailsTo(addr)
	if len(ms) == 0 {
		return ""
	}
	return sixDigits.FindString(ms[len(ms)-1].text)
}

// ecToken is the link token in the last mail to addr.
func (e *env) ecToken(addr string) string {
	e.t.Helper()
	ms := e.ecMailsTo(addr)
	if len(ms) == 0 {
		e.t.Fatalf("no mail to %s", addr)
	}
	m := fragment.FindStringSubmatch(ms[len(ms)-1].text)
	if m == nil {
		e.t.Fatalf("no link in the last mail to %s", addr)
	}
	return m[1]
}

func (e *env) ecRequest(session, addr string) resp {
	e.t.Helper()
	return e.do("POST", ecPath, session, map[string]any{"email": addr})
}

func (e *env) ecEmailOf(username string) string {
	e.t.Helper()
	u := e.user(username)
	if u.Email == nil {
		return ""
	}
	return *u.Email
}

func (e *env) ecDecide(token, action string) resp {
	e.t.Helper()
	return e.do("POST", ecOld, "", map[string]any{"token": token, "action": action})
}

func status(t *testing.T, r resp) string {
	t.Helper()
	var b struct {
		Status string `json:"status"`
	}
	r.json(t, &b)
	return b.Status
}

// TestEmailChange_BothOrders: the change applies only when the code AND the
// old-address approval are done, in either order. Other login sessions end, the
// current one and PATs stay, the new address logs in, the old one does not.
func TestEmailChange_BothOrders(t *testing.T) {
	for _, tc := range []struct {
		name      string
		codeFirst bool
	}{{"code then approve", true}, {"approve then code", false}} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.newHuman("dana", "dana@example.com", "member")
			cur, _ := e.loginAs("dana@example.com")
			other, _ := e.loginAs("dana@example.com")
			pat, _ := e.newToken(e.user("dana").ID, tokenOpts{})

			e.must(202, e.ecRequest(cur, "Dana.New@Example.com"))
			if got := e.ecEmailOf("dana"); got != "dana@example.com" {
				t.Fatalf("email changed at request: %s", got)
			}
			code := e.ecCode("dana.new@example.com")
			if len(code) != 6 {
				t.Fatalf("no code in the mail to the new address: %v", e.ecMailsTo("dana.new@example.com"))
			}
			token := e.ecToken("dana@example.com")
			if oldMail := e.ecMailsTo("dana@example.com")[0].text; !strings.Contains(oldMail, "d***@example.com") || strings.Contains(oldMail, "dana.new") {
				t.Fatalf("the old-address mail must name the masked new address: %q", oldMail)
			}
			var st emailchange.Status
			e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &st)
			if !st.Pending || st.NewEmail != "dana.new@example.com" || st.NewAddressConfirmed || st.OldAddressApproved {
				t.Fatalf("status = %+v", st)
			}

			confirm := func() {
				want := "applied"
				if tc.codeFirst {
					want = "waiting_for_old_address"
				}
				r := e.must(200, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
				if got := status(t, r); got != want {
					t.Fatalf("confirm status = %s, want %s", got, want)
				}
			}
			approve := func() {
				want := "applied"
				if !tc.codeFirst {
					want = "approved"
				}
				if got := status(t, e.must(200, e.ecDecide(token, "approve"))); got != want {
					t.Fatalf("approve status = %s, want %s", got, want)
				}
			}
			if tc.codeFirst {
				confirm()
				if got := e.ecEmailOf("dana"); got != "dana@example.com" {
					t.Fatalf("email changed after the code alone: %s", got)
				}
				approve()
			} else {
				approve()
				if got := e.ecEmailOf("dana"); got != "dana@example.com" {
					t.Fatalf("email changed after the approval alone: %s", got)
				}
				confirm()
			}

			if got := e.ecEmailOf("dana"); got != "dana.new@example.com" {
				t.Fatalf("email = %s", got)
			}
			e.must(200, e.do("GET", "/api/v1/me", cur, nil))
			e.must(401, e.do("GET", "/api/v1/me", other, nil)) // another session ended
			e.must(200, e.do("GET", "/api/v1/me", pat, nil))   // PATs stay
			var closed struct{ N int }
			closed.N = e.countRows(`SELECT count(*) FROM email_changes WHERE user_id = $1 AND outcome = 'applied'`, e.user("dana").ID)
			if closed.N != 1 {
				t.Fatalf("applied rows = %d", closed.N)
			}
			e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &st)
			if st.Pending {
				t.Fatal("still pending after the apply")
			}
			// The new address logs in; the old one is a stranger.
			if c := e.requestCode("dana.new@example.com"); c == "" {
				t.Fatal("the new address got no login code")
			}
			if c := e.requestCode("dana@example.com"); c != "" {
				t.Fatal("the old address still gets a login code")
			}
			if len(e.ecMailsTo("dana@example.com")) != 2 || len(e.ecMailsTo("dana.new@example.com")) != 2 {
				t.Fatalf("mails: old %d, new %d", len(e.ecMailsTo("dana@example.com")), len(e.ecMailsTo("dana.new@example.com")))
			}
			// The single-use link and code are dead.
			e.must(401, e.ecDecide(token, "approve"))
			e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
		})
	}
}

// TestEmailChange_ApprovalAloneAndCodeAloneChangeNothing: a stolen session
// without the old mailbox cannot finish; the old mailbox without the session
// cannot either.
func TestEmailChange_ApprovalAloneAndCodeAloneChangeNothing(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	e.must(200, e.do("POST", ecConfirm, cur, map[string]any{"code": e.ecCode("dana.new@example.com")}))
	if e.ecEmailOf("dana") != "dana@example.com" {
		t.Fatal("the code alone changed the email")
	}
	var st emailchange.Status
	e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &st)
	if !st.Pending || !st.NewAddressConfirmed || st.OldAddressApproved {
		t.Fatalf("status = %+v", st)
	}
	// The same code a second time: used.
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": e.ecCode("dana.new@example.com")}))
}

// TestEmailChange_WrongCodeLocksAndExpires: wrong code, five tries lock the code
// (the right one fails after), expiry, and a new request replaces the old one.
func TestEmailChange_WrongCodeLocksAndExpires(t *testing.T) {
	clock := &testClock{t: time.Now()}
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Now: clock.Now}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")

	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code := e.ecCode("dana.new@example.com")
	wrong := "000000"
	if code == wrong {
		wrong = "111111"
	}
	for i := 0; i < 5; i++ {
		r := e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": wrong}))
		if r.errCode(t) != "invalid_code" {
			t.Fatalf("code = %s", r.errCode(t))
		}
	}
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": code})) // locked: even the right one
	// A malformed code is a format error, not a try.
	e.must(400, e.do("POST", ecConfirm, cur, map[string]any{"code": "12ab56"}))

	// A new request makes a fresh row and code.
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code2 := e.ecCode("dana.new@example.com")
	clock.Add(61 * time.Minute) // expired
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": code2}))
	var st emailchange.Status
	e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &st)
	if st.Pending {
		t.Fatal("an expired change still shows as pending")
	}
	// An expired link is the same 401.
	e.must(401, e.ecDecide(e.ecToken("dana@example.com"), "approve"))
}

// TestEmailChange_NewRequestReplacesOld: the first link and code die.
func TestEmailChange_NewRequestReplacesOld(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "one@example.com"))
	code1, token1 := e.ecCode("one@example.com"), e.ecToken("dana@example.com")
	e.must(202, e.ecRequest(cur, "two@example.com"))
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": code1}))
	e.must(401, e.ecDecide(token1, "approve"))
	if n := e.countRows(`SELECT count(*) FROM email_changes WHERE closed_at IS NULL`); n != 1 {
		t.Fatalf("open rows = %d", n)
	}
}

// TestEmailChange_NoOracle: a free address, a taken address, the caller's own
// address and a capped caller get the same 202, headers and body; the taken
// address's mail holds no code; the confirm answer is the same 401.
func TestEmailChange_NoOracle(t *testing.T) {
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Floor: 150 * time.Millisecond}})
	e.newHuman("dana", "dana@example.com", "member")
	e.newHuman("erin", "erin@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")

	type shot struct {
		status int
		body   string
		ct     string
		cc     string
	}
	take := func(addr string) (shot, time.Duration) {
		start := time.Now()
		r := e.ecRequest(cur, addr)
		d := time.Since(start)
		return shot{r.status, string(r.body), r.header.Get("Content-Type"), r.header.Get("Cache-Control")}, d
	}
	free, d1 := take("free@example.com")
	own, d3 := take("dana@example.com")
	taken, d2 := take("erin@example.com") // the last request stays open
	if free.status != 202 || free != taken || free != own {
		t.Fatalf("answers differ: %+v %+v %+v", free, taken, own)
	}
	for i, d := range []time.Duration{d1, d2, d3} {
		if d < 140*time.Millisecond {
			t.Fatalf("request %d took %s: the floor is missing", i, d)
		}
	}
	// The taken address got a mail with no code and no link; the free one got a code.
	if got := e.ecCode("free@example.com"); len(got) != 6 {
		t.Fatalf("free address: no code")
	}
	for _, m := range e.ecMailsTo("erin@example.com") {
		if sixDigits.MatchString(m.text) || strings.Contains(m.text, "#") {
			t.Fatalf("the taken-address mail holds a secret: %q", m.text)
		}
	}
	if len(e.ecMailsTo("erin@example.com")) != 1 {
		t.Fatalf("taken address mails = %d", len(e.ecMailsTo("erin@example.com")))
	}
	// A taken address's row behaves like a free one: pending, confirm = 401.
	var st emailchange.Status
	e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &st)
	if !st.Pending || st.NewEmail != "erin@example.com" {
		t.Fatalf("status = %+v", st)
	}
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": "123456"}))
	// Even with the old address approved, nothing applies and nobody learns why.
	if got := status(t, e.must(200, e.ecDecide(e.ecToken("dana@example.com"), "approve"))); got != "approved" {
		t.Fatalf("approve status = %s", got)
	}
	if e.ecEmailOf("erin") != "erin@example.com" || e.ecEmailOf("dana") != "dana@example.com" {
		t.Fatal("an email changed")
	}
	// A bad format is a 400 whoever owns what.
	e.must(400, e.ecRequest(cur, "not-an-email"))
}

// TestEmailChange_Limits: the durable cap (3 an hour) and the in-memory
// limits. The durable cap sends nothing and answers 202.
func TestEmailChange_Limits(t *testing.T) {
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{RequestsPerUserPerHour: 100}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	for i := 0; i < 3; i++ {
		e.must(202, e.ecRequest(cur, "a"+string(rune('0'+i))+"@example.com"))
	}
	before := len(e.ecmail.all())
	e.must(202, e.ecRequest(cur, "a9@example.com")) // durable cap: 202, nothing sent
	if len(e.ecmail.all()) != before {
		t.Fatal("a capped request sent mail")
	}

	// The per-address limit: 3 an hour for any address, so a 429 says nothing.
	e2 := newEnvWith(t, envOpts{emailChange: emailchange.Options{RequestsPerAddressPerHour: 2}})
	e2.newHuman("dana", "dana@example.com", "member")
	e2.newHuman("erin", "erin@example.com", "member")
	d, _ := e2.loginAs("dana@example.com")
	n, _ := e2.loginAs("erin@example.com")
	e2.must(202, e2.ecRequest(d, "target@example.com"))
	e2.must(202, e2.ecRequest(n, "target@example.com"))
	r := e2.must(429, e2.ecRequest(d, "target@example.com"))
	if r.header.Get("Retry-After") == "" || r.errCode(t) != "rate_limited" {
		t.Fatalf("429 = %s %v", r.body, r.header)
	}
	// Confirm: 10 an hour per person.
	e3 := newEnvWith(t, envOpts{emailChange: emailchange.Options{ConfirmPerUserPerHour: 2}})
	e3.newHuman("dana", "dana@example.com", "member")
	c, _ := e3.loginAs("dana@example.com")
	e3.must(401, e3.do("POST", ecConfirm, c, map[string]any{"code": "123456"}))
	e3.must(401, e3.do("POST", ecConfirm, c, map[string]any{"code": "123456"}))
	e3.must(429, e3.do("POST", ecConfirm, c, map[string]any{"code": "123456"}))
	// The public route: 20 an hour per client.
	e4 := newEnvWith(t, envOpts{emailChange: emailchange.Options{OldPerClientPerHour: 2}, trustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}})
	tok := strings.Repeat("A", 43)
	for i := 0; i < 2; i++ {
		e4.must(401, e4.do("POST", ecOld, "", map[string]any{"token": tok, "action": "approve"}, "X-Forwarded-For", "203.0.113.5"))
	}
	e4.must(429, e4.do("POST", ecOld, "", map[string]any{"token": tok, "action": "approve"}, "X-Forwarded-For", "203.0.113.5"))
}

// TestEmailChange_OldAddressCancel: the cancel link closes the change and ends
// every login session (not PATs); the code is dead after. A repeat is 401.
func TestEmailChange_OldAddressCancel(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	other, _ := e.loginAs("dana@example.com")
	pat, _ := e.newToken(e.user("dana").ID, tokenOpts{})

	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code, token := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
	if got := status(t, e.must(200, e.ecDecide(token, "cancel"))); got != "cancelled" {
		t.Fatalf("status = %s", got)
	}
	e.must(401, e.do("GET", "/api/v1/me", cur, nil))
	e.must(401, e.do("GET", "/api/v1/me", other, nil))
	e.must(200, e.do("GET", "/api/v1/me", pat, nil))
	e.must(401, e.ecDecide(token, "cancel"))
	e.must(401, e.ecDecide(token, "approve"))
	// The code does nothing: log in again first (the session is gone).
	cur2, _ := e.loginAs("dana@example.com")
	e.must(401, e.do("POST", ecConfirm, cur2, map[string]any{"code": code}))
	if e.ecEmailOf("dana") != "dana@example.com" {
		t.Fatal("the email changed")
	}
	if !strings.Contains(e.logs.String(), "audit: email change cancelled") || !strings.Contains(e.logs.String(), "sessions_revoked=2") {
		t.Fatalf("audit line missing:\n%s", e.logs.String())
	}
}

// TestEmailChange_CancelInApp: DELETE cancels, revokes nothing, a repeat is 204.
func TestEmailChange_CancelInApp(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(204, e.do("DELETE", ecPath, cur, nil)) // nothing open: still 204
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code, token := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
	e.must(204, e.do("DELETE", ecPath, cur, nil))
	e.must(204, e.do("DELETE", ecPath, cur, nil))
	e.must(200, e.do("GET", "/api/v1/me", cur, nil))
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	e.must(401, e.ecDecide(token, "approve"))
}

// TestEmailChange_ClashAtApply: the address is taken between the request and the
// apply. The answer is the same 401 and the row closes as a conflict.
func TestEmailChange_ClashAtApply(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code, token := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
	e.newHuman("erin", "dana.new@example.com", "member") // someone takes it
	e.must(200, e.ecDecide(token, "approve"))
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	if e.ecEmailOf("dana") != "dana@example.com" {
		t.Fatal("dana's email changed")
	}
	if n := e.countRows(`SELECT count(*) FROM email_changes WHERE outcome = 'conflict'`); n != 1 {
		t.Fatalf("conflict rows = %d", n)
	}
}

// TestEmailChange_Credentials: an agent and a PAT are 403 on every caller route;
// a native token works; another person has no change to confirm; unproven is 409;
// mail off is 503; a bad body is 400.
func TestEmailChange_Credentials(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	e.newHuman("erin", "erin@example.com", "member")
	pat, _ := e.newToken(e.user("dana").ID, tokenOpts{})
	for _, tok := range []string{pat, e.claude} {
		e.must(403, e.do("GET", ecPath, tok, nil))
		e.must(403, e.ecRequest(tok, "x@example.com"))
		e.must(403, e.do("POST", ecConfirm, tok, map[string]any{"code": "123456"}))
		e.must(403, e.do("DELETE", ecPath, tok, nil))
		e.must(403, e.do("POST", ecResend, tok, nil))
	}
	e.must(401, e.do("POST", ecResend, "", nil))
	e.must(401, e.do("GET", ecPath, "", nil))
	e.must(401, e.ecRequest("", "x@example.com"))

	// A native token works.
	nat, _ := e.nativeLogin("dana@example.com")
	e.must(202, e.ecRequest(nat, "dana.new@example.com"))
	code := e.ecCode("dana.new@example.com")
	// Another person cannot use dana's code.
	erin, _ := e.loginAs("erin@example.com")
	e.must(401, e.do("POST", ecConfirm, erin, map[string]any{"code": code}))
	var st emailchange.Status
	e.must(200, e.do("GET", ecPath, erin, nil)).json(t, &st)
	if st.Pending {
		t.Fatal("erin sees dana's change")
	}
	// An Idempotency-Key is refused on the POSTs.
	e.must(400, e.do("POST", ecPath, nat, map[string]any{"email": "q@example.com"}, "Idempotency-Key", "k1"))
	e.must(400, e.do("POST", ecConfirm, nat, map[string]any{"code": code}, "Idempotency-Key", "k2"))
	e.must(400, e.do("POST", ecOld, "", map[string]any{"token": strings.Repeat("A", 43), "action": "approve"}, "Idempotency-Key", "k3"))
	// A bad body.
	e.must(400, e.do("POST", ecPath, nat, map[string]any{"email": ""}))
	e.must(400, e.do("POST", ecOld, "", map[string]any{"token": "x", "action": "dance"}))
	// The public route needs JSON.
	e.must(415, e.do("POST", ecOld, "", nil))

	// Unproven email: 409, about the caller only.
	mustExec(t, e, `UPDATE users SET email_unproven = true WHERE username = 'erin'`)
	e.must(409, e.ecRequest(erin, "e2@example.com"))

	// Mail off: 503 on the routes, 401 on the public one.
	e.ecmail.ready.Store(false)
	e.must(503, e.ecRequest(nat, "m@example.com"))
	e.must(503, e.do("POST", ecConfirm, nat, map[string]any{"code": code}))
	e.must(401, e.ecDecide(strings.Repeat("A", 43), "approve"))
}

// TestEmailChange_NoSecretsAnywhere: the code, the link token and both addresses
// are not in the log, the events, the idempotency rows or the email_changes row.
func TestEmailChange_NoSecretsAnywhere(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	eventsBefore := e.countRows(`SELECT count(*) FROM events`)
	e.must(202, e.ecRequest(cur, "secret.new@example.com"))
	code, token := e.ecCode("secret.new@example.com"), e.ecToken("dana@example.com")
	e.must(200, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	e.must(200, e.ecDecide(token, "approve"))
	e.must(401, e.ecDecide(token, "approve"))
	e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": "000001"}))

	corpus := e.logs.String()
	for _, q := range []string{
		`SELECT coalesce(string_agg(row_to_json(t)::text, ' '), '') FROM events t`,
		`SELECT coalesce(string_agg(row_to_json(t)::text, ' '), '') FROM idempotency_keys t`,
		`SELECT coalesce(string_agg(row_to_json(t)::text, ' '), '') FROM email_changes t`,
	} {
		var s string
		if err := e.pool.QueryRow(context.Background(), q).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(q, "email_changes t") {
			// The row holds the new address (the request's own input) but no code or token.
			if strings.Contains(s, token) || strings.Contains(s, code) {
				t.Fatalf("the email_changes row holds a secret: %s", s)
			}
			continue
		}
		corpus += s
	}
	for what, secret := range map[string]string{"code": code, "token": token, "new address": "secret.new@example.com", "old address": "dana@example.com"} {
		if secret != "" && strings.Contains(corpus, secret) {
			t.Fatalf("the %s is in the log, the events or the idempotency rows", what)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM events`); n != eventsBefore {
		t.Fatalf("events %d -> %d: an email change emits none", eventsBefore, n)
	}
	if !strings.Contains(e.logs.String(), "audit: email change applied") {
		t.Fatalf("no audit line:\n%s", e.logs.String())
	}
}

// TestEmailChange_ShowAfterTokenCheck: the page asks "show" first; it returns the
// masked new address only for a valid token and changes nothing.
func TestEmailChange_ShowAfterTokenCheck(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "jane.roe@example.org"))
	token := e.ecToken("dana@example.com")
	r := e.must(200, e.ecDecide(token, "show"))
	var b emailchange.DecideResponse
	r.json(t, &b)
	if b.Status != "pending" || b.NewEmailMasked != "j***@example.org" {
		t.Fatalf("show = %+v", b)
	}
	if strings.Contains(string(r.body), "jane") {
		t.Fatal("the full local part leaked")
	}
	// A junk token learns nothing.
	e.must(401, e.ecDecide(strings.Repeat("B", 43), "show"))
	// Show changed nothing: the change is still open and approvable.
	if got := status(t, e.must(200, e.ecDecide(token, "approve"))); got != "approved" {
		t.Fatalf("approve = %s", got)
	}
	e.must(200, e.ecDecide(token, "cancel"))
	e.must(401, e.ecDecide(token, "show")) // closed: dead link
}

// TestEmailChange_ClosedRowsKeepNoAddressAndArePurged: closing clears the typed
// address; the purge deletes rows older than a day.
func TestEmailChange_ClosedRowsKeepNoAddressAndArePurged(t *testing.T) {
	clock := &testClock{t: time.Now()}
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Now: clock.Now}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "one@example.com"))
	e.must(202, e.ecRequest(cur, "two@example.com")) // replaces the first
	e.must(204, e.do("DELETE", ecPath, cur, nil))
	if n := e.countRows(`SELECT count(*) FROM email_changes WHERE new_email IS NOT NULL`); n != 0 {
		t.Fatalf("%d rows keep an address after closing", n)
	}
	e.must(202, e.ecRequest(cur, "three@example.com")) // open: keeps its address
	if err := e.ec.Purge(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.countRows(`SELECT count(*) FROM email_changes`); n != 3 {
		t.Fatalf("rows = %d, a young row was purged", n)
	}
	clock.Add(25 * time.Hour)
	if err := e.ec.Purge(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := e.countRows(`SELECT count(*) FROM email_changes`); n != 0 {
		t.Fatalf("rows = %d after the purge", n)
	}
}

// TestEmailChange_ConfirmDecideRace: the code and the approval at the same time
// apply the change exactly once.
func TestEmailChange_ConfirmDecideRace(t *testing.T) {
	for i := 0; i < 5; i++ {
		e := newEnv(t)
		e.newHuman("dana", "dana@example.com", "member")
		cur, _ := e.loginAs("dana@example.com")
		e.must(202, e.ecRequest(cur, "dana.new@example.com"))
		code, token := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
		var wg sync.WaitGroup
		var rc, rd resp
		wg.Add(2)
		go func() {
			defer wg.Done()
			rc, _ = e.request("POST", ecConfirm, cur, map[string]any{"code": code})
		}()
		go func() {
			defer wg.Done()
			rd, _ = e.request("POST", ecOld, "", map[string]any{"token": token, "action": "approve"})
		}()
		wg.Wait()
		if rc.status != 200 || rd.status != 200 {
			t.Fatalf("confirm %d %s, decide %d %s", rc.status, rc.body, rd.status, rd.body)
		}
		applied := 0
		for _, r := range []resp{rc, rd} {
			if status(t, r) == "applied" {
				applied++
			}
		}
		if applied != 1 {
			t.Fatalf("applied answers = %d, want exactly 1 (%s / %s)", applied, rc.body, rd.body)
		}
		if e.ecEmailOf("dana") != "dana.new@example.com" {
			t.Fatal("not applied")
		}
		if n := e.countRows(`SELECT count(*) FROM email_changes WHERE outcome = 'applied'`); n != 1 {
			t.Fatalf("applied rows = %d", n)
		}
		if len(e.ecMailsTo("dana.new@example.com")) != 2 {
			t.Fatalf("mails to the new address = %d, want code + one applied notice", len(e.ecMailsTo("dana.new@example.com")))
		}
	}
}

// TestEmailChange_FloorOnConfirmAndDecide: every answer, success or failure, takes
// the 300 ms floor (a 150 ms floor here, a real lower bound).
func TestEmailChange_FloorOnConfirmAndDecide(t *testing.T) {
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Floor: 150 * time.Millisecond}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	timed := func(name string, f func() resp) {
		start := time.Now()
		f()
		if d := time.Since(start); d < 140*time.Millisecond {
			t.Fatalf("%s took %s: the floor is missing", name, d)
		}
	}
	timed("confirm wrong", func() resp { return e.do("POST", ecConfirm, cur, map[string]any{"code": "000000"}) })
	timed("decide junk", func() resp { return e.ecDecide(strings.Repeat("C", 43), "approve") })
	timed("decide valid", func() resp { return e.ecDecide(e.ecToken("dana@example.com"), "show") })
	timed("confirm right", func() resp {
		return e.do("POST", ecConfirm, cur, map[string]any{"code": e.ecCode("dana.new@example.com")})
	})
}

// TestEmailChange_Resend (LAUN-368): a resend mails a NEW link to the old address
// only, kills the earlier link, keeps the expiry and the code, never tells more
// than the caller's own state, and is limited and refused to a PAT.
func TestEmailChange_Resend(t *testing.T) {
	clock := &testClock{t: time.Now()}
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Now: clock.Now, ResendPerUserPerHour: 10}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")

	// No open change: 202, nothing sent.
	before := len(e.ecmail.all())
	e.must(202, e.do("POST", ecResend, cur, nil))
	if len(e.ecmail.all()) != before {
		t.Fatal("a resend with no change sent mail")
	}

	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code, token1 := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
	var exp1 emailchange.Status
	e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &exp1)
	clock.Add(10 * time.Minute)
	e.must(202, e.do("POST", ecResend, cur, nil))
	if n := len(e.ecMailsTo("dana@example.com")); n != 2 {
		t.Fatalf("mails to the old address = %d", n)
	}
	if n := len(e.ecMailsTo("dana.new@example.com")); n != 1 {
		t.Fatalf("a resend mailed the new address: %d", n)
	}
	token2 := e.ecToken("dana@example.com")
	if token2 == token1 {
		t.Fatal("the resend reused the token")
	}
	if m := e.ecMailsTo("dana@example.com")[1].text; !strings.Contains(m, "d***@example.com") || strings.Contains(m, "dana.new") {
		t.Fatalf("resent mail: %q", m)
	}
	var exp2 emailchange.Status
	e.must(200, e.do("GET", ecPath, cur, nil)).json(t, &exp2)
	if !exp2.ExpiresAt.Equal(*exp1.ExpiresAt) {
		t.Fatal("a resend moved the expiry")
	}
	// The earlier link is dead; the new link and the original code still work.
	e.must(401, e.ecDecide(token1, "approve"))
	e.must(200, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	if s := status(t, e.must(200, e.ecDecide(token2, "approve"))); s != "applied" {
		t.Fatalf("status = %s", s)
	}
	// Closed: a resend sends nothing.
	n := len(e.ecmail.all())
	e.must(202, e.do("POST", ecResend, cur, nil))
	if len(e.ecmail.all()) != n {
		t.Fatal("a resend after the change sent mail")
	}
}

// TestEmailChange_ResendLimitsAndApproved: after the old address approved there is
// nothing to resend; limits answer 429; mail off is 503.
func TestEmailChange_ResendLimitsAndApproved(t *testing.T) {
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{ResendPerUserPerHour: 2}})
	e.newHuman("dana", "dana@example.com", "member")
	e.newHuman("erin", "erin@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	other, _ := e.loginAs("erin@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	// Erin cannot resend dana's link: her own state is empty.
	n := len(e.ecmail.all())
	e.must(202, e.do("POST", ecResend, other, nil))
	if len(e.ecmail.all()) != n {
		t.Fatal("erin's resend sent mail")
	}
	e.must(202, e.do("POST", ecResend, cur, nil))
	e.must(202, e.do("POST", ecResend, cur, nil))
	r := e.must(429, e.do("POST", ecResend, cur, nil))
	if r.header.Get("Retry-After") == "" || r.errCode(t) != "rate_limited" {
		t.Fatalf("429 = %s", r.body)
	}
	e.must(400, e.do("POST", ecResend, cur, nil, "Idempotency-Key", "k1"))

	e2 := newEnv(t)
	e2.newHuman("dana", "dana@example.com", "member")
	c2, _ := e2.loginAs("dana@example.com")
	e2.must(202, e2.ecRequest(c2, "dana.new@example.com"))
	e2.must(200, e2.ecDecide(e2.ecToken("dana@example.com"), "approve"))
	n = len(e2.ecmail.all())
	e2.must(202, e2.do("POST", ecResend, c2, nil))
	if len(e2.ecmail.all()) != n {
		t.Fatal("a resend after approval sent mail")
	}
	e2.ecmail.ready.Store(false)
	e2.must(503, e2.do("POST", ecResend, c2, nil))
}

// TestEmailChange_ResendExpiredAndLocked: an expired change and one locked by 5
// wrong codes answer 202 and send nothing.
func TestEmailChange_ResendExpiredAndLocked(t *testing.T) {
	clock := &testClock{t: time.Now()}
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Now: clock.Now, ResendPerUserPerHour: 10}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	wrong := "000000"
	if e.ecCode("dana.new@example.com") == wrong {
		wrong = "111111"
	}
	for i := 0; i < 5; i++ {
		e.must(401, e.do("POST", ecConfirm, cur, map[string]any{"code": wrong}))
	}
	n := len(e.ecmail.all())
	e.must(202, e.do("POST", ecResend, cur, nil)) // locked
	if len(e.ecmail.all()) != n {
		t.Fatal("a resend on a locked change sent mail")
	}
	e.must(202, e.ecRequest(cur, "dana.two@example.com"))
	n = len(e.ecmail.all())
	clock.Add(61 * time.Minute) // expired
	e.must(202, e.do("POST", ecResend, cur, nil))
	if len(e.ecmail.all()) != n {
		t.Fatal("a resend on an expired change sent mail")
	}
}

// TestEmailChange_ResendFloor: the resend route takes the 300 ms floor (150 ms here).
func TestEmailChange_ResendFloor(t *testing.T) {
	e := newEnvWith(t, envOpts{emailChange: emailchange.Options{Floor: 150 * time.Millisecond}})
	e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	for _, name := range []string{"resend with a change", "resend again"} {
		start := time.Now()
		e.must(202, e.do("POST", ecResend, cur, nil))
		if d := time.Since(start); d < 140*time.Millisecond {
			t.Fatalf("%s took %s: the floor is missing", name, d)
		}
	}
	e.must(204, e.do("DELETE", ecPath, cur, nil))
	start := time.Now()
	e.must(202, e.do("POST", ecResend, cur, nil)) // no change
	if d := time.Since(start); d < 140*time.Millisecond {
		t.Fatalf("resend with no change took %s: the floor is missing", d)
	}
}
