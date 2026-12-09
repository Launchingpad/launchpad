package notify_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-283 (decisions-T106 #6): a new Triage issue notifies the people on duty
// (the new_issue kind, no follow needed); an agent on duty gets nothing; the
// assign mode makes an ordinary assigned notification.
func TestConsume_TriageSettingsDutyNotify(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	set := func(in tracker.TriageSettingsInput) {
		t.Helper()
		if _, err := w.svc.SetTriageSettings(ctx, w.org, w.user["chen"], "ORB", in); err != nil {
			t.Fatal(err)
		}
	}
	notify, assign := "notify", "assign"
	set(tracker.TriageSettingsInput{Mode: &notify, Duty: &[]uuid.UUID{w.user["alice"].UserID, w.user["claude"].UserID}})
	w.createIssue("carol", tracker.CreateIssueInput{State: "Triage"})
	w.run()
	w.wantRows("alice:new_issue") // the agent gets none; carol is not on duty and does not follow
	w.clear()

	// An issue that is not in Triage notifies nobody.
	w.createIssue("carol", tracker.CreateIssueInput{State: "Backlog"})
	w.run()
	w.wantRows()

	// A move into Triage counts as a new Triage issue.
	is := w.createIssue("carol", tracker.CreateIssueInput{State: "Backlog"})
	w.run()
	w.clear()
	w.updateIssue("carol", is.Identifier, tracker.UpdateIssueInput{State: str("Triage")})
	w.run()
	w.wantRows("alice:new_issue")
	w.clear()

	// The person who made the issue is not notified of it.
	w.createIssue("alice", tracker.CreateIssueInput{State: "Triage"})
	w.run()
	w.wantRows()

	// Assign mode: the person on duty is the assignee and gets the assigned kind.
	set(tracker.TriageSettingsInput{Mode: &assign})
	w.createIssue("carol", tracker.CreateIssueInput{State: "Triage"})
	w.run()
	w.wantRows("alice:assigned")
}
