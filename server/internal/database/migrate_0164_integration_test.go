package database_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"devops/internal/testdb"
)

// TestMigration0164_TokenTeams checks 0164 (LAUN-300, T67): after it an old
// token is not team-limited; only a pinned PAT can be; a team row keeps the
// token's org (composite keys); the rows cascade with the token and the team.
// The down FAILS while a live team-limited token exists and changes nothing;
// after the operator revokes it the down passes, and up again works.
func TestMigration0164_TokenTeams(t *testing.T) {
	dsn := testdb.Fresh(t)
	m := migratorFor(t, dsn)
	migrateTo(t, m, 163)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	one := func(q string, args ...any) string {
		t.Helper()
		var s string
		if err := conn.QueryRow(ctx, q, args...).Scan(&s); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return s
	}
	exec := func(q string, args ...any) error {
		_, err := conn.Exec(ctx, q, args...)
		return err
	}
	org := one(`INSERT INTO orgs (slug, name) VALUES ('alpha-org', 'alpha') RETURNING id::text`)
	other := one(`INSERT INTO orgs (slug, name) VALUES ('beta-org', 'beta') RETURNING id::text`)
	team := one(`INSERT INTO teams (org_id, key, name) VALUES ($1, 'AAA', 'a') RETURNING id::text`, org)
	foreign := one(`INSERT INTO teams (org_id, key, name) VALUES ($1, 'CCC', 'c') RETURNING id::text`, other)
	user := one(`INSERT INTO users (username, name) VALUES ('ann', 'Ann') RETURNING id::text`)
	token := func(name, kind string, orgID any) string {
		return one(`INSERT INTO api_tokens (user_id, org_id, kind, name, token_hash, prefix, scopes)
			VALUES ($1, $2, $3, $4, sha256(convert_to($4::text, 'UTF8')), 'odt_12345678', ARRAY['read']) RETURNING id::text`, user, orgID, kind, name)
	}
	old := token("old", "pat", org)

	migrateTo(t, m, 164)
	if got := one(`SELECT team_limited::text FROM api_tokens WHERE id = $1`, old); got != "false" {
		t.Fatalf("an existing token is team_limited=%s after up, want false", got)
	}
	// Only a pinned PAT can be limited.
	if err := exec(`UPDATE api_tokens SET team_limited = true WHERE id = $1`, token("sess", "session", org)); err == nil {
		t.Fatal("a session token was team-limited")
	}
	unpinned := token("loose", "pat", nil)
	if err := exec(`UPDATE api_tokens SET team_limited = true WHERE id = $1`, unpinned); err == nil {
		t.Fatal("an unpinned token was team-limited")
	}
	lim := token("lim", "pat", org)
	if err := exec(`UPDATE api_tokens SET team_limited = true WHERE id = $1`, lim); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO token_teams (org_id, token_id, team_id) VALUES ($1, $2, $3)`, org, lim, team); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO token_teams (org_id, token_id, team_id) VALUES ($1, $2, $3)`, org, lim, foreign); err == nil {
		t.Fatal("a token of one org was limited to a team of another")
	}
	if err := exec(`INSERT INTO token_teams (org_id, token_id, team_id) VALUES ($1, $2, $3)`, other, lim, foreign); err == nil {
		t.Fatal("a token row was filed under another org")
	}

	// The down refuses while the limited token is live, and changes nothing.
	err = m.Steps(-1)
	if err == nil || !strings.Contains(err.Error(), "live team-limited API tokens exist") {
		t.Fatalf("down with a live limited token: %v", err)
	}
	if got := one(`SELECT count(*)::text FROM token_teams`); got != "1" {
		t.Fatalf("the refused down changed token_teams: %s rows", got)
	}
	// Revoked, it goes.
	if err := exec(`UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, lim); err != nil {
		t.Fatal(err)
	}
	// golang-migrate marks the version dirty on a failed step: clear it first.
	if err := m.Force(164); err != nil {
		t.Fatal(err)
	}
	if err := m.Steps(-1); err != nil {
		t.Fatalf("down after the revoke: %v", err)
	}
	if got := one(`SELECT count(*)::text FROM information_schema.tables WHERE table_name = 'token_teams'`); got != "0" {
		t.Fatal("token_teams is still there after the down")
	}
	migrateTo(t, m, 164)

	// The rows cascade with the team and with the token.
	lim2 := token("lim2", "pat", org)
	if err := exec(`UPDATE api_tokens SET team_limited = true WHERE id = $1`, lim2); err != nil {
		t.Fatal(err)
	}
	if err := exec(`INSERT INTO token_teams (org_id, token_id, team_id) VALUES ($1, $2, $3)`, org, lim2, team); err != nil {
		t.Fatal(err)
	}
	if err := exec(`DELETE FROM teams WHERE id = $1`, team); err != nil {
		t.Fatal(err)
	}
	if got := one(`SELECT count(*)::text FROM token_teams`); got != "0" {
		t.Fatalf("token_teams rows after the team went: %s", got)
	}
	if got := one(`SELECT team_limited::text FROM api_tokens WHERE id = $1`, lim2); got != "true" {
		t.Fatal("deleting the team cleared the limit: the token widened")
	}
}
