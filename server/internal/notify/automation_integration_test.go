package notify_test

import (
	"context"
	"testing"
	"time"

	"devops/internal/tracker"
)

// LAUN-257 (decisions-T80 #9): a team automation notifies nobody. The same
// close made by a person notifies (the control), the job's close does not.
func TestConsume_TeamAutomationNotifiesNobody(t *testing.T) {
	w := newWorld(t)
	w.exec(`UPDATE teams SET auto_close_days = 30, auto_archive_months = 1`)
	byHand := w.createIssue("carol", tracker.CreateIssueInput{Assignee: "alice", State: "Backlog"})
	w.createIssue("carol", tracker.CreateIssueInput{Assignee: "alice", State: "Backlog"})
	w.run()
	w.clear()

	w.updateIssue("chen", byHand.Identifier, tracker.UpdateIssueInput{State: str("Canceled")})
	w.run()
	if n := len(w.rows(w.org.ID)); n == 0 {
		t.Fatal("control: a close by a person made no notification")
	}
	w.clear()

	now := time.Now().Add(100 * 24 * time.Hour) // the job's clock: every issue is old
	if r, err := w.svc.RunTeamAutomations(context.Background(), now); err != nil || r.Closed != 1 {
		t.Fatalf("job: %+v %v", r, err)
	}
	w.run()
	w.wantRows()
	// The archive: the closed issues are old enough a month later.
	if r, err := w.svc.RunTeamAutomations(context.Background(), now.Add(40*24*time.Hour)); err != nil || r.Archived == 0 {
		t.Fatalf("archive: %+v %v", r, err)
	}
	w.run()
	w.wantRows()
}
