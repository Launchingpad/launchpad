package tracker_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

// LAUN-265 (decisions-T104 #7): the team automation rewrites the issue with
// UpdateIssue and must keep its delegate.
func TestAutomation_CloseKeepsTheDelegate(t *testing.T) {
	e := newAutoEnv(t)
	e.settings(30, 0)
	is := e.mk("stale with a delegate", "Todo")
	e.exec(`UPDATE issues SET delegate_id = (SELECT id FROM users WHERE username = 'claude') WHERE id = $1`, is.ID)
	e.age(is.ID, 60*24*time.Hour)
	e.runAuto()
	var state string
	var delegate *uuid.UUID
	if err := e.pool.QueryRow(context.Background(),
		`SELECT s.type, i.delegate_id FROM issues i JOIN workflow_states s ON s.id = i.state_id WHERE i.id = $1`, is.ID).Scan(&state, &delegate); err != nil {
		t.Fatal(err)
	}
	if state != "canceled" {
		t.Fatalf("state type %q, want canceled (the job did not run on it)", state)
	}
	if delegate == nil {
		t.Fatal("the automatic close dropped the delegate")
	}
}
