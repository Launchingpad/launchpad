package api

import (
	"context"
	"crypto/sha256"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"devops/internal/testdb"
)

// The cycle calendar feed (LAUN-269, docs/internal/decisions-T77-cycle-calendar-feed.md).

const (
	calMe   = O + "/me/calendar-feed"
	calDown = O + "/cycles.ics"
)

type calFeed struct {
	Enabled   bool    `json:"enabled"`
	CreatedAt *string `json:"createdAt"`
	URL       string  `json:"url"`
}

func (e *env) calCycle(teamKey string, number int, name string) {
	e.t.Helper()
	var team string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE org_id = $1 AND key = $2`, e.orgID, teamKey).Scan(&team); err != nil {
		e.t.Fatal(err)
	}
	var n *string
	if name != "" {
		n = &name
	}
	start := time.Now().Add(time.Duration(number) * 24 * time.Hour).Truncate(24 * time.Hour)
	if _, err := e.pool.Exec(context.Background(), `INSERT INTO cycles (org_id, team_id, number, name, starts_at, ends_at)
		VALUES ($1, $2::uuid, $3, $4, $5, $6)`, e.orgID, team, number, n, start, start.Add(14*24*time.Hour)); err != nil {
		e.t.Fatal(err)
	}
}

// calMint makes (or rotates) the feed of a web session and returns its path.
func (e *env) calMint(session string) string {
	e.t.Helper()
	var f calFeed
	e.must(200, e.do("PUT", calMe, session, nil)).json(e.t, &f)
	if !f.Enabled || !strings.HasPrefix(f.URL, "/api/v1/calendar/") || !strings.HasSuffix(f.URL, ".ics") {
		e.t.Fatalf("feed answer = %+v", f)
	}
	return f.URL
}

func (e *env) calGet(path string, headers ...string) resp {
	e.t.Helper()
	return e.do("GET", path, "", nil, headers...)
}

func calToken(path string) string {
	return strings.TrimSuffix(strings.TrimPrefix(path, "/api/v1/calendar/"), ".ics")
}

func TestCalendarFeed_Lifecycle(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: slog.LevelDebug}) // every log line, so "no secret in the logs" is not vacuous
	e.calCycle("ORB", 1, "Alpha")
	web, _ := e.loginAs(chenEmail)

	var st calFeed
	e.must(200, e.do("GET", calMe, web, nil)).json(t, &st)
	if st.Enabled || st.URL != "" {
		t.Fatalf("before: %+v", st)
	}
	events := e.countAllEvents()
	url1 := e.calMint(web)
	r := e.must(200, e.calGet(url1))
	body := string(r.body)
	if ct := r.header.Get("Content-Type"); ct != "text/calendar; charset=utf-8" {
		t.Errorf("content type = %q", ct)
	}
	if cc := r.header.Get("Cache-Control"); cc != "private, max-age=900" {
		t.Errorf("cache control = %q", cc)
	}
	if !strings.Contains(body, "SUMMARY:ORB cycle 1: Alpha\r\n") || !strings.Contains(body, "BEGIN:VCALENDAR\r\n") {
		t.Errorf("body:\n%s", body)
	}
	// ETag and 304.
	etag := r.header.Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	if r2 := e.calGet(url1, "If-None-Match", etag); r2.status != 304 || len(r2.body) != 0 {
		t.Errorf("If-None-Match: %d %q", r2.status, r2.body)
	}
	for _, inm := range []string{"W/" + etag, `"other", ` + etag, "*"} {
		if r2 := e.calGet(url1, "If-None-Match", inm); r2.status != 304 {
			t.Errorf("If-None-Match %q: %d, want 304", inm, r2.status)
		}
	}
	if r2 := e.calGet(url1, "If-None-Match", `"nope"`); r2.status != 200 {
		t.Errorf("a different ETag: %d, want 200", r2.status)
	}
	// Status holds no URL; the database holds only the sha256.
	e.must(200, e.do("GET", calMe, web, nil)).json(t, &st)
	if !st.Enabled || st.URL != "" || st.CreatedAt == nil {
		t.Errorf("status after: %+v", st)
	}
	tok := calToken(url1)
	var stored string
	if err := e.pool.QueryRow(context.Background(), `SELECT row_to_json(f)::text FROM calendar_feeds f`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, tok) {
		t.Error("the table holds the token")
	}
	h := sha256.Sum256([]byte(tok))
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM calendar_feeds WHERE token_hash = $1`, h[:]).Scan(&n)
	if n != 1 {
		t.Error("the row is not the sha256 of the token")
	}

	// Rotate: the old URL is gone, the new one works.
	url2 := e.calMint(web)
	if url2 == url1 {
		t.Fatal("rotate gave the same URL")
	}
	unknownBody := string(e.calGet("/api/v1/calendar/" + strings.Repeat("A", 43) + ".ics").body)
	if r := e.calGet(url1); r.status != 404 || string(r.body) != unknownBody {
		t.Errorf("rotated token: %d %s", r.status, r.body)
	}
	e.must(200, e.calGet(url2))
	if e.count(`SELECT count(*) FROM calendar_feeds`) != 1 {
		t.Error("rotate made a second row")
	}

	// Revoke: 204, again 204, the URL is 404.
	e.must(204, e.do("DELETE", calMe, web, nil))
	e.must(204, e.do("DELETE", calMe, web, nil))
	if r := e.calGet(url2); r.status != 404 || string(r.body) != unknownBody {
		t.Errorf("revoked token: %d %s", r.status, r.body)
	}
	if got := e.countAllEvents(); got != events {
		t.Errorf("events %d -> %d: feed routes emit none", events, got)
	}
	// An Idempotency-Key on the PUT is refused (the answer holds a secret).
	calStatus(t, e.do("PUT", calMe, web, nil, "Idempotency-Key", "k1"), 400)
	// No secret in any log line.
	for _, s := range []string{tok, calToken(url2)} {
		if strings.Contains(e.logs.String(), s) {
			t.Error("a log line holds a feed token")
		}
	}
	if !strings.Contains(e.logs.String(), "/api/v1/calendar/{token}") {
		t.Error("the feed request is not logged as /calendar/{token}")
	}
}

func TestCalendarFeed_Credentials(t *testing.T) {
	e := newEnv(t)
	web, _ := e.loginAs(chenEmail)
	native, _ := e.nativeLogin(chenEmail)
	readOnly, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	exp := time.Now().Add(time.Hour)
	if _, err := e.pool.Exec(context.Background(), `UPDATE org_members SET role = 'admin' WHERE user_id = $1`, e.user("claude").ID); err != nil {
		t.Fatal(err)
	}
	agentAdmin, _ := e.newToken(e.user("claude").ID, tokenOpts{expires: &exp})

	for _, m := range []string{"GET", "PUT", "DELETE"} {
		calStatus(t, e.do(m, calMe, "", nil), 401)
		// Agents: 403, even an admin agent with every scope.
		expectCode(t, e.do(m, calMe, e.claude, nil), 403, "forbidden")
		expectCode(t, e.do(m, calMe, agentAdmin, nil), 403, "forbidden")
	}
	// A token (any kind of PAT, which stands for a limited one) reads the state but cannot make or revoke.
	e.must(200, e.do("GET", calMe, readOnly, nil))
	for _, m := range []string{"PUT", "DELETE"} {
		expectCode(t, e.do(m, calMe, e.chen, nil), 403, "forbidden")
		calStatus(t, e.do(m, calMe, readOnly, nil), 403)
	}
	if e.count(`SELECT count(*) FROM calendar_feeds`) != 0 {
		t.Error("a token made a feed")
	}
	// A native login may.
	e.calMint(native)
	e.must(204, e.do("DELETE", calMe, native, nil))
	e.calMint(web)
}

func TestCalendarFeed_PublicRouteFailsClosed(t *testing.T) {
	e := newEnv(t)
	web, _ := e.loginAs(chenEmail)
	good := e.calMint(web)
	tok := calToken(good)
	unknown := "/api/v1/calendar/" + strings.Repeat("A", 43) + ".ics"
	want := e.calGet(unknown)
	expectCode(t, want, 404, "not_found")
	for _, p := range []string{
		"/api/v1/calendar/" + tok,               // no .ics
		"/api/v1/calendar/" + tok + ".ical",     // wrong suffix
		"/api/v1/calendar/" + tok + "x.ics",     // wrong length
		"/api/v1/calendar/" + tok[:10] + ".ics", // short
		"/api/v1/calendar/.ics",
		"/api/v1/calendar/" + strings.Repeat("A", 5000) + ".ics",
		"/api/v1/calendar/%00.ics",
	} {
		r := e.calGet(p)
		if r.status != 404 || string(r.body) != string(want.body) {
			t.Errorf("%.40s: %d %s, want the unknown-token answer", p, r.status, r.body)
		}
	}
	// The bearer or cookie of a caller changes nothing: the token alone decides.
	if r := e.do("GET", good, web, nil); r.status != 200 {
		t.Errorf("with a session: %d", r.status)
	}
	// Not a GET: 405. A query string does not matter.
	expectCode(t, e.do("POST", good, "", nil), 405, "method_not_allowed")
	// HEAD is the same check without a body; the other methods are 405.
	if r := e.do("HEAD", good, "", nil); r.status != 200 || len(r.body) != 0 {
		t.Errorf("HEAD: %d %q", r.status, r.body)
	}
	calStatus(t, e.do("HEAD", unknown, "", nil), 404)
	calStatus(t, e.do("PUT", good, "", nil), 405)
	// A padded token is not trimmed: exact shape only.
	for _, p := range []string{"/api/v1/calendar/%20" + tok + ".ics", "/api/v1/calendar/" + tok + "%20.ics", "/api/v1/calendar/%0A" + tok + ".ics"} {
		if r := e.calGet(p); r.status != 404 || string(r.body) != string(want.body) {
			t.Errorf("padded %.30s: %d %s", p, r.status, r.body)
		}
	}
	e.must(200, e.calGet(good+"?x=1"))

	// The owner stops being an active human member: the same 404.
	exec := func(q string, a ...any) {
		t.Helper()
		testdb.MustExec(t, e.pool, q, a...)
	}
	same := func(what string) {
		t.Helper()
		if r := e.calGet(good); r.status != 404 || string(r.body) != string(want.body) {
			t.Errorf("%s: %d %s, want the unknown-token answer", what, r.status, r.body)
		}
	}
	exec(`UPDATE users SET deactivated_at = now() WHERE id = $1`, e.user("chen").ID)
	same("deactivated owner")
	exec(`UPDATE users SET deactivated_at = NULL WHERE id = $1`, e.user("chen").ID)
	e.must(200, e.calGet(good))
	// A feed row of an agent (it cannot be made by the API) is dead.
	exec(`UPDATE users SET is_agent = true WHERE id = $1`, e.user("chen").ID)
	same("agent owner")
	exec(`UPDATE users SET is_agent = false WHERE id = $1`, e.user("chen").ID)
	// Leaving the org deletes the feed.
	exec(`DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.orgID, e.user("chen").ID)
	same("removed member")
	if e.count(`SELECT count(*) FROM calendar_feeds`) != 0 {
		t.Error("the feed outlived the membership")
	}
}

func TestCalendarFeed_TeamAccessAtEachFetch(t *testing.T) {
	e := newEnv(t)
	e.mkTeam("HID")
	e.calCycle("ORB", 1, "Visible")
	e.calCycle("HID", 2, "Secret plan")
	dana := e.newHuman("dana", "dana@example.com", "member")
	web, _ := e.loginAs("dana@example.com")
	exec := func(q string, a ...any) { t.Helper(); testdb.MustExec(t, e.pool, q, a...) }
	var orb string
	if err := e.pool.QueryRow(context.Background(), `SELECT id::text FROM teams WHERE org_id = $1 AND key = 'ORB'`, e.orgID).Scan(&orb); err != nil {
		t.Fatal(err)
	}
	url := e.calMint(web)
	all := string(e.must(200, e.calGet(url)).body)
	if !strings.Contains(all, "HID cycle 2") || !strings.Contains(all, "ORB cycle 1") {
		t.Fatalf("an all-teams member misses a cycle:\n%s", all)
	}
	// Restrict to ORB: the same URL no longer holds HID, nor the download.
	exec(`UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)
	exec(`INSERT INTO team_members (org_id, team_id, user_id) VALUES ($1, $2::uuid, $3)`, e.orgID, orb, dana.ID)
	for name, body := range map[string]string{
		"feed":     string(e.must(200, e.calGet(url)).body),
		"download": string(e.must(200, e.do("GET", calDown, web, nil)).body),
	} {
		if !strings.Contains(body, "ORB cycle 1") || strings.Contains(body, "HID") || strings.Contains(body, "Secret") {
			t.Errorf("%s of a restricted member:\n%s", name, body)
		}
	}
	// 'selected' with no team sees nothing (fails closed).
	exec(`DELETE FROM team_members WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)
	if b := string(e.must(200, e.calGet(url)).body); strings.Contains(b, "VEVENT") {
		t.Errorf("a member with no team:\n%s", b)
	}
	// An archived team and an archived cycle are left out.
	exec(`UPDATE org_members SET team_access = 'all' WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)
	exec(`UPDATE teams SET archived_at = now() WHERE org_id = $1 AND key = 'HID'`, e.orgID)
	exec(`UPDATE cycles SET archived_at = now() WHERE org_id = $1 AND number = 1`, e.orgID)
	if b := string(e.must(200, e.calGet(url)).body); strings.Contains(b, "VEVENT") {
		t.Errorf("archived rows:\n%s", b)
	}
}

func TestCalendarFeed_CrossOrg(t *testing.T) {
	e := newEnv(t)
	e.calCycle("ORB", 1, "Orbit cycle")
	other := e.newOrg("other", "OTH")
	em := "eve@example.com"
	eve := e.newHuman("eve", em, "member")
	// eve is also a member of the other org only through newOrg's team: move her.
	testdb.MustExec(t, e.pool, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.orgID, eve.ID)
	e.addMember(other, eve.ID, "member")
	testdb.MustExec(t, e.pool, `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		SELECT $1, id, 5, now(), now() + interval '7 days' FROM teams WHERE org_id = $1`, other)
	web, _ := e.loginAs(em)
	var f calFeed
	e.must(200, e.do("PUT", "/api/v1/orgs/other/me/calendar-feed", web, nil)).json(t, &f)
	body := string(e.must(200, e.calGet(f.URL)).body)
	if !strings.Contains(body, "OTH cycle 5") || strings.Contains(body, "ORB") || strings.Contains(body, "Orbit cycle") {
		t.Errorf("another org's feed:\n%s", body)
	}
	// A non-member cannot touch the org's feed routes (404).
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		expectCode(t, e.do(m, calMe, web, nil), 404, "not_found")
	}
	expectCode(t, e.do("GET", calDown, web, nil), 404, "not_found")
}

func TestCalendarFeed_NameInjectionAndFolding(t *testing.T) {
	e := newEnv(t)
	e.calCycle("ORB", 1, "x")
	name := "x\r\nBEGIN:VEVENT\r\nSUMMARY:evil\r\n" + strings.Repeat("ü;,\\", 60)
	testdb.MustExec(t, e.pool, `UPDATE cycles SET name = $2 WHERE org_id = $1`, e.orgID, name[:250])
	web, _ := e.loginAs(chenEmail)
	url := e.calMint(web)
	for _, body := range []string{string(e.must(200, e.calGet(url)).body), string(e.must(200, e.do("GET", calDown, web, nil)).body)} {
		unfolded := strings.ReplaceAll(body, "\r\n ", "")
		events, evil := 0, 0
		for _, l := range strings.Split(unfolded, "\r\n") {
			if l == "BEGIN:VEVENT" {
				events++
			}
			if strings.HasPrefix(l, "SUMMARY:evil") {
				evil++
			}
		}
		if events != 1 || evil != 0 {
			t.Errorf("injected event:\n%s", body)
		}
		for _, l := range strings.Split(strings.TrimSuffix(body, "\r\n"), "\r\n") {
			if len(l) > 75 {
				t.Errorf("a line of %d octets", len(l))
			}
		}
	}
	// The download is an attachment.
	r := e.must(200, e.do("GET", calDown, web, nil))
	if !strings.Contains(r.header.Get("Content-Disposition"), "attachment") {
		t.Errorf("disposition = %q", r.header.Get("Content-Disposition"))
	}
}

func TestLogPathHidesCalendarToken(t *testing.T) {
	r, _ := http.NewRequest("GET", "http://x/api/v1/calendar/SECRETSECRETSECRET.ics", nil)
	if got := logPath(r); got != "/api/v1/calendar/{token}" {
		t.Errorf("logPath = %q", got)
	}
}

func calStatus(t *testing.T, r resp, status int) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
}

// The busy path: with every build slot taken, a valid token gets 503 with
// Retry-After and code overloaded; an unknown token is still 404 (it takes no slot).
func TestCalendarFeed_Busy(t *testing.T) {
	var srv *Server
	e := newEnvWith(t, envOpts{configure: func(_ *env, s *Server) { srv = s; s.cal.SetMax(2) }})
	web, _ := e.loginAs(chenEmail)
	good := e.calMint(web)
	r1, ok1 := srv.cal.Hold()
	r2, ok2 := srv.cal.Hold()
	if !ok1 || !ok2 {
		t.Fatal("could not fill the slots")
	}
	r := e.calGet(good)
	expectCode(t, r, 503, "overloaded")
	if r.header.Get("Retry-After") != "30" {
		t.Errorf("Retry-After = %q", r.header.Get("Retry-After"))
	}
	expectCode(t, e.calGet("/api/v1/calendar/"+strings.Repeat("A", 43)+".ics"), 404, "not_found")
	r1()
	e.must(200, e.calGet(good))
	r2()
}
