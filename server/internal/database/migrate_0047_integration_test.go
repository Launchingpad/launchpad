package database_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"devops/internal/testdb"
)

// TestMigration0047_ChatServicesHourlyCap checks 0047 (LAUN-210, decisions-T50):
// a service that exists before gets the cap 60 (the old fixed cap); a new
// insert without a cap gets 60; NULL (no cap) and 1..10000 are accepted; 0 and
// 10001 are refused; the down drops the column; then up again.
func TestMigration0047_ChatServicesHourlyCap(t *testing.T) {
	dsn := testdb.Fresh(t)
	m := migratorFor(t, dsn)
	migrateTo(t, m, 46)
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
	blob := []byte("0123456789abcdef0123456789abcdef-x")
	org := one(`INSERT INTO orgs (slug, name) VALUES ('org-a', 'a') RETURNING id::text`)
	team := one(`INSERT INTO teams (org_id, key, name) VALUES ($1, 'ONE', 'one') RETURNING id::text`, org)
	ins := func(name string) {
		t.Helper()
		if _, err := conn.Exec(ctx, `INSERT INTO chat_services (org_id, name, kind, host, webhook_enc, seal_scope, team_id)
			VALUES ($1, $2, 'slack', 'h', $3, 's', $4)`, org, name, blob, team); err != nil {
			t.Fatal(err)
		}
	}
	ins("before")
	migrateTo(t, m, 47)
	if got := one(`SELECT hourly_cap::text FROM chat_services WHERE name = 'before'`); got != "60" {
		t.Errorf("existing service cap = %s, want 60", got)
	}
	ins("after")
	if got := one(`SELECT hourly_cap::text FROM chat_services WHERE name = 'after'`); got != "60" {
		t.Errorf("new service cap = %s, want 60", got)
	}
	for _, v := range []string{"NULL", "1", "10000"} {
		if _, err := conn.Exec(ctx, `UPDATE chat_services SET hourly_cap = `+v+` WHERE name = 'after'`); err != nil {
			t.Errorf("cap %s refused: %v", v, err)
		}
	}
	for _, v := range []string{"0", "10001", "-1"} {
		if _, err := conn.Exec(ctx, `UPDATE chat_services SET hourly_cap = `+v+` WHERE name = 'after'`); err == nil {
			t.Errorf("cap %s accepted", v)
		}
	}
	migrateTo(t, m, 46)
	if n := one(`SELECT count(*)::text FROM chat_services`); n != "2" {
		t.Errorf("after down: %s services, want 2", n)
	}
	migrateTo(t, m, 47)
	if got := one(`SELECT hourly_cap::text FROM chat_services WHERE name = 'before'`); got != "60" {
		t.Errorf("after up again: cap %s, want 60", got)
	}
}
