package database_test

import (
	"context"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"devops/internal/testdb"
)

// TestMigration0194_ActivityKindOrderIndependent checks 0194 (LAUN-265,
// decisions-T104 #11): it appends 'delegate' to the live issue_activity kind
// CHECK, so a kind that another migration added before it (0080 'team', 0081
// 'triage' in other merge requests; 'zzextra' stands for them here) survives the
// up, and the down removes only 'delegate'.
func TestMigration0194_ActivityKindOrderIndependent(t *testing.T) {
	dsn := testdb.Fresh(t)
	m := migratorFor(t, dsn)
	migrateTo(t, m, 193) // develop's state
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	def := func() string {
		t.Helper()
		var s string
		if err := conn.QueryRow(ctx, `SELECT pg_get_constraintdef(oid) FROM pg_constraint
			WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check'`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// A lower-numbered migration of another merge request lands first.
	if _, err := conn.Exec(ctx, `DO $$
		DECLARE d text;
		BEGIN
		  SELECT pg_get_constraintdef(oid) INTO d FROM pg_constraint
		   WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check';
		  ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
		  EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check '
		    || regexp_replace(d, '::text\]\)', '::text, ''zzextra''::text])');
		END $$`); err != nil {
		t.Fatal(err)
	}
	migrateTo(t, m, 194)
	d := def()
	for _, k := range []string{"'zzextra'::text", "'delegate'::text", "'archived'::text"} {
		if !strings.Contains(d, k) {
			t.Fatalf("after up the CHECK lost %s: %s", k, d)
		}
	}
	if _, err := conn.Exec(ctx, `SELECT 1`); err != nil {
		t.Fatal(err)
	}
	migrateTo(t, m, 193)
	d = def()
	if strings.Contains(d, "'delegate'::text") || !strings.Contains(d, "'zzextra'::text") || !strings.Contains(d, "'unarchived'::text") {
		t.Fatalf("after down the CHECK is wrong: %s", d)
	}
}
