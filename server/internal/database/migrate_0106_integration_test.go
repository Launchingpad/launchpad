package database_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"devops/internal/testdb"
)

// TestMigration0106_ChatServicesTeams checks that 0106 (LAUN-317) widens the
// kind CHECK of chat services to 'teams', and that its down turns a Teams
// service into a custom one. It tests the 0070 to 0106 step independent of the
// gap: golang-migrate applies only versions above the current one, so the test
// starts at 70 (the highest number that exists on every branch). What matters in
// production is that the MRs merge in number order (0071 to 0105, then this one).
func TestMigration0106_ChatServicesTeams(t *testing.T) {
	dsn := testdb.Fresh(t)
	m := migratorFor(t, dsn)
	migrateTo(t, m, 70)
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	var org string
	if err := conn.QueryRow(ctx, `INSERT INTO orgs (slug, name) VALUES ('alpha-org', 'alpha') RETURNING id::text`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	var team string
	if err := conn.QueryRow(ctx, `INSERT INTO teams (org_id, key, name) VALUES ($1, 'ALP', 'Alpha') RETURNING id::text`, org).Scan(&team); err != nil {
		t.Fatal(err)
	}
	ins := func(kind string) error {
		_, err := conn.Exec(ctx, `INSERT INTO chat_services (org_id, team_id, name, kind, host, webhook_enc, seal_scope, events, enabled)
			VALUES ($1, $4, $2, $2, 'h.example.com', $3, 'svc.x.y', '{}', true)`, org, kind, []byte("0123456789abcdef0123456789abcdef-x"), team)
		return err
	}
	if err := ins("teams"); err == nil {
		t.Fatal("teams accepted before 0106")
	}
	migrateTo(t, m, 106)
	if err := ins("teams"); err != nil {
		t.Fatalf("teams refused after 0106: %v", err)
	}
	if err := ins("nope"); err == nil {
		t.Fatal("an unknown kind accepted")
	}
	migrateTo(t, m, 70)
	var kind string
	if err := conn.QueryRow(ctx, `SELECT kind FROM chat_services WHERE name = 'teams'`).Scan(&kind); err != nil || kind != "custom" {
		t.Fatalf("after down: kind %q err %v", kind, err)
	}
	if err := ins("teams"); err == nil {
		t.Fatal("teams accepted after the down")
	}
	migrateTo(t, m, 106)
}
