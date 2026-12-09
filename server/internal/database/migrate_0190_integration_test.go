package database_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"devops/internal/testdb"
)

// TestMigration0190_ChangeRequestKindOrderIndependent checks 0190 (LAUN-311,
// decisions-T68 #11): it appends 'change_request' to the live CHECK lists of
// notifications.kind (already there since 0177, left alone) and
// notification_settings.event, so a kind another migration added first
// ('zzextra' stands for it here) survives the up. The down removes
// 'change_request' from the settings list only: the notifications list keeps
// it, as in the state before 0190.
func TestMigration0190_ChangeRequestKindOrderIndependent(t *testing.T) {
	dsn := testdb.Fresh(t)
	m := migratorFor(t, dsn)
	migrateTo(t, m, 189) // develop's state
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	checks := []struct{ table, name string }{
		{"notifications", "notifications_kind_check"},
		{"notification_settings", "notification_settings_event_check"},
	}
	def := func(table, name string) string {
		t.Helper()
		var s string
		if err := conn.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid = $1::regclass AND conname = $2`, table, name).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// A lower-numbered migration of another merge request lands first.
	for _, c := range checks {
		if _, err := conn.Exec(ctx, `DO $$
			DECLARE d text;
			BEGIN
			  SELECT pg_get_constraintdef(oid) INTO d FROM pg_constraint
			   WHERE conrelid = '`+c.table+`'::regclass AND conname = '`+c.name+`';
			  ALTER TABLE `+c.table+` DROP CONSTRAINT `+c.name+`;
			  EXECUTE 'ALTER TABLE `+c.table+` ADD CONSTRAINT `+c.name+` '
			    || regexp_replace(d, '::text\]\)', '::text, ''zzextra''::text])');
			END $$`); err != nil {
			t.Fatal(err)
		}
	}
	migrateTo(t, m, 190)
	for _, c := range checks {
		d := def(c.table, c.name)
		for _, k := range []string{"'zzextra'::text", "'change_request'::text", "'assigned'::text"} {
			if !strings.Contains(d, k) {
				t.Fatalf("after up %s lost %s: %s", c.name, k, d)
			}
		}
	}
	migrateTo(t, m, 189)
	for _, c := range checks {
		d := def(c.table, c.name)
		if (strings.Contains(d, "'change_request'::text") != (c.table == "notifications")) || !strings.Contains(d, "'zzextra'::text") || !strings.Contains(d, "'assigned'::text") {
			t.Fatalf("after down %s is wrong: %s", c.name, d)
		}
	}
}
