package notify_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/notify"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-311 (decisions-T68): the assignee of an issue is told when a linked
// change request is approved, gets changes requested, or is merged or closed
// without moving the issue. The recipient is never picked by a git handle.

// emitMR emits the issue.updated event a webhook link change makes.
func (w *world) emitMR(is tracker.Issue, assignee *uuid.UUID, outcome string, changes ...string) {
	w.t.Helper()
	p := map[string]any{"id": is.ID, "identifier": is.Identifier, "changes": changes, "source": "github",
		"mergeRequest": map[string]any{"repoKey": "r", "number": 1, "url": "https://example.com/pr/1"},
		"teamId":       w.teamID(), "assigneeId": assignee}
	if outcome != "" {
		p["mrOutcome"] = outcome
	}
	if _, err := events.Emit(context.Background(), w.q, w.org.ID,
		events.Event{Type: events.IssueUpdated, EntityType: "issue", EntityID: is.ID, Payload: p}, events.ScopeTeams(w.teamID())); err != nil {
		w.t.Fatal(err)
	}
}

func TestConsume_ChangeRequestOutcome(t *testing.T) {
	w := newWorld(t)
	is := w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.run()
	w.clear()
	alice := w.user["alice"].UserID

	for _, o := range []string{"approved", "changes_requested", "merged", "closed"} {
		w.emitMR(is, &alice, o, "changeRequests")
		w.run()
		w.wantRows("alice:change_request")
		rs := w.rows(w.org.ID)
		// The default: inbox on, email off (as state_change).
		if !rs[0].Inbox || rs[0].Email {
			t.Errorf("%s: row = %v, want inbox on and no mail", o, rs[0])
		}
		var data string
		if err := w.pool.QueryRow(context.Background(), `SELECT data::text FROM notifications`).Scan(&data); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(data, `"outcome": "`+o+`"`) && !strings.Contains(data, `"outcome":"`+o+`"`) {
			t.Errorf("data = %s, want outcome %s", data, o)
		}
		w.clear()
	}

	// An unknown word, no word, and an event with no changeRequests: nothing.
	w.emitMR(is, &alice, "bogus", "changeRequests")
	w.emitMR(is, &alice, "", "changeRequests")
	w.emitMR(is, &alice, "approved", "title")
	w.run()
	w.wantRows()

	// No assignee: nobody is told (no member is picked by a handle).
	w.emitMR(is, nil, "approved", "changeRequests")
	w.run()
	w.wantRows()

	// An agent assignee gets nothing.
	claude := w.user["claude"].UserID
	w.emitMR(is, &claude, "approved", "changeRequests")
	w.run()
	w.wantRows()

	// A merge that moved the issue: both on gives the assignee ONE row, the
	// state change (the creator gets the state change as for any move).
	w.emitMR(is, &alice, "merged", "state", "changeRequests")
	w.run()
	w.wantRows("alice:state_change", "chen:state_change")
	w.clear()

	// state_change off, change_request on: the assignee gets one change_request.
	w.exec(`INSERT INTO notification_settings (org_id, user_id, event, email, inbox) VALUES ($1, $2, 'state_change', 'off', 'off')`, w.org.ID, alice)
	w.emitMR(is, &alice, "merged", "state", "changeRequests")
	w.run()
	w.wantRows("alice:change_request", "chen:state_change")
	w.clear()

	// Both off: nothing for the assignee.
	w.exec(`INSERT INTO notification_settings (org_id, user_id, event, email, inbox) VALUES ($1, $2, 'change_request', 'off', 'off')`, w.org.ID, alice)
	w.emitMR(is, &alice, "merged", "state", "changeRequests")
	w.run()
	w.wantRows("chen:state_change")
}

func TestConsume_ChangeRequestOutcome_HiddenMutedAndSettings(t *testing.T) {
	w := newWorld(t)
	is := w.createIssue("chen", tracker.CreateIssueInput{Assignee: "alice"})
	w.run()
	w.clear()
	alice := w.user["alice"].UserID

	// Muted: nothing.
	w.exec(`INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'muted', 'manual')`, w.org.ID, is.ID, alice)
	w.emitMR(is, &alice, "approved", "changeRequests")
	w.run()
	w.wantRows()
	w.exec(`DELETE FROM issue_subscriptions`)

	// A hidden team: nothing.
	w.restrict("alice")
	w.emitMR(is, &alice, "approved", "changeRequests")
	w.run()
	w.wantRows()
	w.exec(`DELETE FROM team_members WHERE user_id = $1`, alice)
	w.exec(`UPDATE org_members SET team_access = 'all' WHERE org_id = $1 AND user_id = $2`, w.org.ID, alice)

	// The person's own setting: inbox off and email on gives a mail row only.
	w.exec(`INSERT INTO notification_settings (org_id, user_id, event, email, inbox) VALUES ($1, $2, 'change_request', 'on', 'off')`, w.org.ID, alice)
	w.emitMR(is, &alice, "changes_requested", "changeRequests")
	w.run()
	rs := w.rows(w.org.ID)
	if len(rs) != 1 || rs[0].Inbox || !rs[0].Email {
		t.Fatalf("rows = %v, want one mail-only row", rs)
	}
	w.clear()

	// Both off: nothing.
	w.exec(`UPDATE notification_settings SET email = 'off' WHERE event = 'change_request'`)
	w.emitMR(is, &alice, "approved", "changeRequests")
	w.run()
	w.wantRows()

	// No handle, title or address in the logs.
	for _, n := range []string{"example.com/pr", "@example.test", testdb.TeamKey + "-"} {
		if strings.Contains(w.logs.String(), n) {
			t.Errorf("the log holds %q:\n%s", n, w.logs)
		}
	}
}

// Chat services do not offer the new kind (decisions-T37 stays as it is).
func TestChangeRequestNotAChatEvent(t *testing.T) {
	if !notify.ValidOutcome("approved") || notify.ValidOutcome("x") {
		t.Fatal("ValidOutcome")
	}
	for _, e := range notify.ChatEvents {
		if e == notify.EventChangeRequest {
			t.Fatal("change_request is a chat event")
		}
	}
	if _, ok := notify.ParseEvent("change_request"); !ok {
		t.Fatal("change_request is not a notification event")
	}
}
