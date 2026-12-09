package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"devops/internal/api"
	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/idempotency"
	"devops/internal/setup"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// `server mint-token` against a real database (INTEGRATION=1).

func mintArgs(org, user, name string, scopes []string, days *int) mintTokenArgs {
	return mintTokenArgs{org: org, in: tracker.TokenInput{Name: name, User: user, Scopes: scopes, ExpiresInDays: days}}
}

// TestMintToken_PrintsTheSecretOnceAndStoresTheHash: stdout is the secret
// alone; stderr describes it without it; the row holds only sha256 of it,
// is an org-pinned PAT with no creator, and the token authenticates as the
// agent.
func TestMintToken_PrintsTheSecretOnceAndStoresTheHash(t *testing.T) {
	pool, _ := testdb.New(t)
	fx := testdb.Fixture(t, pool)
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	before := time.Now()
	if rc := mintToken(ctx, pool, mintArgs(" Orbit ", "Claude", "mcp", []string{"read", "write"}, new(90)), &stdout, &stderr); rc != 0 {
		t.Fatalf("exit %d: %s", rc, stderr.String())
	}
	secret := strings.TrimSuffix(stdout.String(), "\n")
	if strings.Count(stdout.String(), "\n") != 1 || !strings.HasPrefix(secret, "odt_") || strings.ContainsAny(secret, " \t") {
		t.Fatalf("stdout %q is not the secret alone", stdout.String())
	}
	if strings.Contains(stderr.String(), secret) {
		t.Fatal("stderr holds the secret")
	}
	for _, want := range []string{`token "mcp"`, "for claude in org orbit", "scopes read,write", "only copy"} {
		if !strings.Contains(stderr.String(), want) {
			t.Errorf("stderr lacks %q: %s", want, stderr.String())
		}
	}
	var (
		user, kind string
		pinned     bool
		createdBy  *string
		expires    time.Time
		n          int
	)
	if err := pool.QueryRow(ctx, `SELECT u.username, t.kind, t.org_id = $2, t.created_by::text, t.expires_at
		FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.token_hash = $1`, auth.HashToken(secret), fx.OrgID).
		Scan(&user, &kind, &pinned, &createdBy, &expires); err != nil {
		t.Fatalf("no row for sha256(secret): %v", err)
	}
	if user != "claude" || kind != auth.KindPAT || !pinned || createdBy != nil {
		t.Fatalf("row user %s kind %s pinned %v created_by %v", user, kind, pinned, createdBy)
	}
	if d := expires.Sub(before); d < 90*24*time.Hour-time.Minute || d > 90*24*time.Hour+time.Minute {
		t.Fatalf("expires in %v, want 90 days", d)
	}
	// The plaintext is in no column.
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE position($1 in name || prefix || encode(token_hash, 'escape')) > 0`, secret).Scan(&n); err != nil || n != 0 {
		t.Fatalf("plaintext stored (%d rows, %v)", n, err)
	}

	// It works against the real router, pinned to orbit.
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	q := dbq.New(pool)
	srv := api.NewServer(tracker.New(pool), auth.NewAuthenticator(q, log), events.NewBroker(),
		idempotency.Middleware(q, log, idempotency.Options{}), pool, log)
	hs := httptest.NewServer(srv.Routes())
	t.Cleanup(hs.Close)
	get := func(path string) int {
		req, _ := http.NewRequest("GET", hs.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+secret)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		return res.StatusCode
	}
	if c := get("/api/v1/orgs/orbit/issues"); c != 200 {
		t.Fatalf("the minted token gets %d on orbit", c)
	}
	if c := get("/api/v1/orgs/orbit/tokens"); c != 403 {
		t.Fatalf("a read/write agent token gets %d on an admin route", c)
	}
}

// TestMintToken_Rules: the tracker.CreateToken rules hold, and every refusal
// prints nothing on stdout and stores nothing.
func TestMintToken_Rules(t *testing.T) {
	pool, _ := testdb.New(t)
	testdb.Fixture(t, pool)
	ctx := context.Background()
	testdb.MustExec(t, pool, `INSERT INTO users (username, name, is_agent, deactivated_at) VALUES ('gone', 'Gone', true, now())`)
	testdb.MustExec(t, pool, `INSERT INTO org_members (org_id, user_id, role) SELECT o.id, u.id, 'member' FROM orgs o, users u WHERE o.slug = 'orbit' AND u.username = 'gone'`)
	testdb.MustExec(t, pool, `INSERT INTO users (username, name, is_agent) VALUES ('outsider', 'Outsider', true)`)
	tests := []struct {
		name string
		a    mintTokenArgs
		rc   int
		want string // on stderr
	}{
		{"agent needs an expiry", mintArgs("orbit", "claude", "mcp", []string{"read"}, nil), 1, "expiresInDays (1-365) is required"},
		{"agent at most 365 days", mintArgs("orbit", "claude", "mcp", []string{"read"}, new(400)), 1, "expiresInDays must be 1-365"},
		{"admin scope for a member", mintArgs("orbit", "claude", "mcp", []string{"read", "admin"}, new(30)), 1, "the admin scope needs a user with the org admin role"},
		{"unknown scope", mintArgs("orbit", "claude", "mcp", []string{"root"}, new(30)), 1, "unknown scope"},
		{"blank name", mintArgs("orbit", "claude", "  ", []string{"read"}, new(30)), 1, "name must be 1-200"},
		{"unknown org", mintArgs("nope", "claude", "mcp", []string{"read"}, new(30)), 1, `org "nope"`},
		{"unknown user", mintArgs("orbit", "nobody", "mcp", []string{"read"}, new(30)), 1, `"nobody" is not an active member`},
		{"deactivated user", mintArgs("orbit", "gone", "mcp", []string{"read"}, new(30)), 1, `"gone" is not an active member`},
		{"user of no org", mintArgs("orbit", "outsider", "mcp", []string{"read"}, new(30)), 1, `"outsider" is not an active member`},
	}
	count := func() int {
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if rc := mintToken(ctx, pool, tt.a, &stdout, &stderr); rc != tt.rc {
				t.Fatalf("exit %d, want %d: %s", rc, tt.rc, stderr.String())
			}
			if stdout.Len() != 0 {
				t.Fatalf("stdout %q on a refusal", stdout.String())
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Fatalf("stderr %q lacks %q", stderr.String(), tt.want)
			}
		})
	}
	if after := count(); after != before {
		t.Fatalf("tokens %d -> %d after refusals", before, after)
	}

	// The rescue: the org admin (a human) gets an admin token with no expiry.
	var stdout, stderr bytes.Buffer
	if rc := mintToken(ctx, pool, mintArgs("orbit", "chen", "rescue", []string{"read", "write", "admin"}, nil), &stdout, &stderr); rc != 0 {
		t.Fatalf("rescue exit %d: %s", rc, stderr.String())
	}
	if !strings.Contains(stderr.String(), "expires never") {
		t.Fatalf("stderr %q", stderr.String())
	}
}

// TestCLIActionsAreAudited: mint-token and grant-platform-admin write one row
// each, with no actor and via "cli" (LAUN-373, decisions-T126 #2). The row
// holds no name and no secret; a repeated grant writes nothing.
func TestCLIActionsAreAudited(t *testing.T) {
	pool, _ := testdb.New(t)
	testdb.Fixture(t, pool)
	ctx := context.Background()
	var stdout, stderr bytes.Buffer
	if rc := mintToken(ctx, pool, mintArgs("orbit", "claude", "mcp", []string{"read"}, new(30)), &stdout, &stderr); rc != 0 {
		t.Fatalf("mint exit %d: %s", rc, stderr.String())
	}
	secret := strings.TrimSpace(stdout.String())
	var n int
	var actor *string
	var via, subject string
	var detail *string
	if err := pool.QueryRow(ctx, `SELECT count(*), max(actor_id::text), max(via), max(subject_type) FROM audit_log WHERE action = 'token.created'`).
		Scan(&n, &actor, &via, &subject); err != nil {
		t.Fatal(err)
	}
	if n != 1 || actor != nil || via != "cli" || subject != "token" {
		t.Fatalf("token.created rows %d actor %v via %q subject %q", n, actor, via, subject)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE position($1 in coalesce(detail,'')) > 0`, secret).Scan(&n); err != nil || n != 0 {
		t.Fatalf("the secret is in the log: %d %v", n, err)
	}
	for i := 0; i < 2; i++ { // the second grant changes nothing
		if _, err := setup.GrantPlatformAdmin(ctx, pool, "chen"); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `SELECT count(*), max(actor_id::text), max(via), max(detail) FROM audit_log WHERE action = 'platform_admin.added' AND org_id IS NULL`).
		Scan(&n, &actor, &via, &detail); err != nil {
		t.Fatal(err)
	}
	if n != 1 || actor != nil || via != "cli" || detail != nil {
		t.Fatalf("platform_admin.added rows %d actor %v via %q", n, actor, via)
	}
}

// A table that refuses audit rows stops both CLI actions (LAUN-373): no token
// is minted and no platform admin is made without its row.
func TestCLIActionsRollBackWithoutTheirRow(t *testing.T) {
	pool, _ := testdb.New(t)
	testdb.Fixture(t, pool)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `ALTER TABLE audit_log ADD CONSTRAINT audit_refuse CHECK (action = 'x.y') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	var tokens int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&tokens)
	var stdout, stderr bytes.Buffer
	if rc := mintToken(ctx, pool, mintArgs("orbit", "claude", "mcp", []string{"read"}, new(30)), &stdout, &stderr); rc != 1 {
		t.Fatalf("mint exit %d, want 1", rc)
	}
	if stdout.Len() != 0 {
		t.Error("a secret was printed for a token that was not stored")
	}
	var after int
	_ = pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens`).Scan(&after)
	if after != tokens {
		t.Errorf("tokens %d -> %d", tokens, after)
	}
	if _, err := setup.GrantPlatformAdmin(ctx, pool, "chen"); err == nil {
		t.Error("the grant succeeded without its audit row")
	}
	var admin bool
	_ = pool.QueryRow(ctx, `SELECT is_platform_admin FROM users WHERE username = 'chen'`).Scan(&admin)
	if admin {
		t.Error("chen is a platform admin without an audit row")
	}
}

// TestMintToken_Teams (LAUN-300, T67): --teams limits the token; the operator may
// name any team of the org; a token with teams cannot have the admin scope; an
// unknown team or an empty list is refused and stores nothing.
func TestMintToken_Teams(t *testing.T) {
	pool, _ := testdb.New(t)
	testdb.Fixture(t, pool)
	ctx := context.Background()
	mint := func(teams []string, scopes ...string) (int, string, string) {
		var stdout, stderr bytes.Buffer
		a := mintArgs("orbit", "chen", "limited", scopes, nil)
		a.in.Teams = teams
		rc := mintToken(ctx, pool, a, &stdout, &stderr)
		return rc, stdout.String(), stderr.String()
	}
	for name, c := range map[string]struct {
		teams  []string
		scopes []string
		want   string
	}{
		"unknown team":     {[]string{"NOPE"}, []string{"read"}, `unknown team "NOPE"`},
		"empty list":       {[]string{}, []string{"read"}, "teams must name at least one team"},
		"admin with teams": {[]string{"ORB"}, []string{"read", "admin"}, "cannot have the admin scope"},
		"more than fifty":  {make([]string, 51), []string{"read"}, "at most 50 teams"},
	} {
		rc, out, errOut := mint(c.teams, c.scopes...)
		if rc != 1 || out != "" || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: rc %d stdout %q stderr %q, want a refusal with %q", name, rc, out, errOut, c.want)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE team_limited`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("limited tokens after refusals: %d %v", n, err)
	}
	rc, out, errOut := mint([]string{"orb", "ORB"}, "read", "write")
	if rc != 0 || out == "" || !strings.Contains(errOut, "teams only ORB") {
		t.Fatalf("mint: rc %d stdout empty %v stderr %q", rc, out == "", errOut)
	}
	var keys []string
	rows, err := pool.Query(ctx, `SELECT t.key FROM token_teams tt JOIN teams t ON t.id = tt.team_id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		keys = append(keys, k)
	}
	if len(keys) != 1 || keys[0] != "ORB" {
		t.Fatalf("token_teams holds %v, want one ORB row (duplicates collapse)", keys)
	}
}
