package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// LAUN-293 (decisions-T86): snooze, reminders and delete-read. Every time is
// injected; nothing reads the wall clock.

var t0 = time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)

func isStatus(err error, status int) bool {
	var he *httpx.Error
	return errors.As(err, &he) && he.Status == status
}

// reminderWorld is a world with a service whose clock is t0.
func newReminderWorld(t *testing.T) (*world, *notify.Service) {
	w := newWorld(t)
	svc := notify.New(w.pool)
	svc.SetClock(func() time.Time { return t0 })
	return w, svc
}

func (w *world) notes(user string) []dbq.Notification {
	w.t.Helper()
	rows, err := w.pool.Query(context.Background(), `SELECT id FROM notifications WHERE recipient_id = $1 AND kind = 'reminder' ORDER BY created_at`, w.user[user].UserID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rows.Close()
	var out []dbq.Notification
	for rows.Next() {
		var n dbq.Notification
		if err := rows.Scan(&n.ID); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, n)
	}
	return out
}

func (w *world) pendingReminders() int {
	w.t.Helper()
	var n int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM reminders`).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func TestReminder_SetValidatesAndIsOnePerItem(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	alice := w.user["alice"].UserID
	at := func(d time.Duration) notify.ReminderInput { x := t0.Add(d); return notify.ReminderInput{RemindAt: &x} }

	for name, in := range map[string]notify.ReminderInput{
		"none": {}, "now": at(0), "past": at(-time.Hour), "too far": at(notify.MaxReminderAhead + time.Hour)} {
		if _, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderIssue, is.ID, in); !isStatus(err, http.StatusBadRequest) {
			t.Errorf("%s: %v, want 400", name, err)
		}
	}
	r1, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderIssue, is.ID, at(time.Hour))
	if err != nil || r1.TargetType != "issue" || r1.TargetID != is.ID {
		t.Fatalf("set: %+v %v", r1, err)
	}
	// A second call changes the time; there is still one row, with the same id.
	r2, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderIssue, is.ID, at(2*time.Hour))
	if err != nil || r2.ID != r1.ID || !r2.RemindAt.Equal(t0.Add(2*time.Hour)) || w.pendingReminders() != 1 {
		t.Fatalf("edit: %+v %v, rows %d", r2, err, w.pendingReminders())
	}
	// Another member has their own.
	if _, err := svc.SetReminder(ctx, w.org, w.user["bob"].UserID, notify.ReminderIssue, is.ID, at(time.Hour)); err != nil || w.pendingReminders() != 2 {
		t.Fatalf("bob: %v, rows %d", err, w.pendingReminders())
	}
	list, err := svc.ListReminders(ctx, w.org, alice)
	if err != nil || len(list.Items) != 1 || list.Items[0].ID != r1.ID {
		t.Fatalf("list: %+v %v", list, err)
	}
	// Cancel: another member's id is 404; the owner's works once.
	if err := svc.DeleteReminder(ctx, w.org, w.user["bob"].UserID, r1.ID); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("bob deletes alice's: %v", err)
	}
	if err := svc.DeleteReminder(ctx, w.org, alice, r1.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteReminder(ctx, w.org, alice, r1.ID); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("second delete: %v", err)
	}
}

func TestReminder_CapOf200(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	alice := w.user["alice"].UserID
	w.exec(`INSERT INTO documents (org_id, title, slug) SELECT $1, 'd' || g, 'd' || g FROM generate_series(1, 201) g`, w.org.ID)
	w.exec(`INSERT INTO reminders (org_id, user_id, document_id, remind_at)
		SELECT $1, $2, id, $3 FROM documents WHERE org_id = $1 ORDER BY slug LIMIT 200`, w.org.ID, alice, t0.Add(time.Hour))
	var extra, existing uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT d.id FROM documents d WHERE d.org_id = $1 AND NOT EXISTS (SELECT 1 FROM reminders r WHERE r.document_id = d.id)`, w.org.ID).Scan(&extra); err != nil {
		t.Fatal(err)
	}
	if err := w.pool.QueryRow(ctx, `SELECT document_id FROM reminders LIMIT 1`).Scan(&existing); err != nil {
		t.Fatal(err)
	}
	in := notify.ReminderInput{RemindAt: ptr(t0.Add(3 * time.Hour))}
	if _, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderDocument, extra, in); !isStatus(err, http.StatusBadRequest) {
		t.Fatalf("201st: %v, want 400", err)
	}
	if w.pendingReminders() != 200 {
		t.Fatalf("the refused call left %d rows", w.pendingReminders())
	}
	// Changing one of the 200 is not a new reminder.
	if _, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderDocument, existing, in); err != nil {
		t.Fatalf("edit at the cap: %v", err)
	}
}

func ptr[T any](v T) *T { return &v }

func TestReminder_DeliverDue(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	alice, bob := w.user["alice"].UserID, w.user["bob"].UserID
	is := w.createIssue("chen", tracker.CreateIssueInput{Title: "secret title"})
	pr, err := w.svc.CreateProject(ctx, w.org, w.user["chen"], tracker.CreateProjectInput{Name: "Proj"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := w.svc.CreateDocument(ctx, w.org, w.user["chen"], tracker.CreateDocumentInput{Title: "Doc"})
	if err != nil {
		t.Fatal(err)
	}
	due := t0.Add(time.Hour)
	for _, c := range []struct {
		typ string
		id  uuid.UUID
	}{{notify.ReminderIssue, is.ID}, {notify.ReminderProject, pr.ID}, {notify.ReminderDocument, doc.ID}} {
		if _, err := svc.SetReminder(ctx, w.org, alice, c.typ, c.id, notify.ReminderInput{RemindAt: &due}); err != nil {
			t.Fatal(err)
		}
	}
	later := t0.Add(5 * time.Hour)
	if _, err := svc.SetReminder(ctx, w.org, bob, notify.ReminderIssue, is.ID, notify.ReminderInput{RemindAt: &later}); err != nil {
		t.Fatal(err)
	}

	// Before the time: nothing.
	if r, err := svc.DeliverDue(ctx, due.Add(-time.Second)); err != nil || r.Delivered != 0 || w.pendingReminders() != 4 {
		t.Fatalf("early: %+v %v", r, err)
	}
	// At the time: alice's three, once; bob's stays; the reminders are gone.
	r, err := svc.DeliverDue(ctx, due)
	if err != nil || r.Delivered != 3 || r.Dropped != 0 {
		t.Fatalf("due: %+v %v", r, err)
	}
	if w.pendingReminders() != 1 || len(w.notes("alice")) != 3 || len(w.notes("bob")) != 0 {
		t.Fatalf("after: %d pending, alice %d, bob %d", w.pendingReminders(), len(w.notes("alice")), len(w.notes("bob")))
	}
	// A repeat, and a fresh Service (a restart or a second instance): nothing more.
	for _, s := range []*notify.Service{svc, notify.New(w.pool)} {
		if r, err := s.DeliverDue(ctx, due.Add(time.Minute)); err != nil || r.Delivered != 0 || len(w.notes("alice")) != 3 {
			t.Fatalf("repeat: %+v %v", r, err)
		}
	}
	// The row: unread, in the inbox, created at the job's clock, ids only.
	var data json.RawMessage
	var kind string
	var inbox bool
	var created time.Time
	var issueID, projectID, docID *uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT kind, inbox, created_at, data, issue_id, project_id, document_id FROM notifications
		WHERE recipient_id = $1 AND document_id IS NOT NULL`, alice).Scan(&kind, &inbox, &created, &data, &issueID, &projectID, &docID); err != nil {
		t.Fatal(err)
	}
	if kind != "reminder" || !inbox || !created.Equal(due) || issueID != nil || projectID != nil || *docID != doc.ID {
		t.Fatalf("row: %s %v %v %v %v %v", kind, inbox, created, issueID, projectID, docID)
	}
	var d map[string]any
	if err := json.Unmarshal(data, &d); err != nil || len(d) != 2 || d["reminderId"] == nil || d["remindAt"] == nil {
		t.Fatalf("data %s", data)
	}
	if strings.Contains(string(data), "secret title") || strings.Contains(string(data), "Doc") {
		t.Fatalf("data holds a title: %s", data)
	}
	// The inbox shows it with the item as it is now.
	page, err := svc.ListInbox(ctx, w.org, alice, notify.InboxQuery{})
	if err != nil || len(page.Items) != 3 {
		t.Fatalf("inbox: %d %v", len(page.Items), err)
	}
	seen := map[string]bool{}
	for _, it := range page.Items {
		if it.Kind != "reminder" || it.ReadAt != nil {
			t.Fatalf("item %+v", it)
		}
		switch {
		case it.Issue != nil && it.Issue.Title == "secret title":
			seen["issue"] = true
		case it.Project != nil && it.Project.Name == "Proj":
			seen["project"] = true
		case it.Document != nil && it.Document.Title == "Doc":
			seen["document"] = true
		}
	}
	if len(seen) != 3 {
		t.Fatalf("inbox targets %v", seen)
	}
	// Bob's comes at its time.
	if r, err := svc.DeliverDue(ctx, later); err != nil || r.Delivered != 1 || len(w.notes("bob")) != 1 {
		t.Fatalf("bob: %+v %v", r, err)
	}
}

// A hidden item at the due time delivers nothing (T86 #10): the member lost
// the team, the project or the document's project; an agent and a member who
// left have nothing either.
func TestReminder_HiddenAtDueTimeDeliversNothing(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	if _, err := tracker.CreateTeamTx(ctx, w.q, w.org.ID, "BBB", "Team B", ""); err != nil {
		t.Fatal(err)
	}
	issue := w.createIssue("chen", tracker.CreateIssueInput{Title: "in orb"})
	prOrb, err := w.svc.CreateProject(ctx, w.org, w.user["chen"], tracker.CreateProjectInput{Name: "orb", Teams: []string{"ORB"}})
	if err != nil {
		t.Fatal(err)
	}
	docOrb, err := w.svc.CreateDocument(ctx, w.org, w.user["chen"], tracker.CreateDocumentInput{Title: "orb doc", ProjectID: &prOrb.ID})
	if err != nil {
		t.Fatal(err)
	}
	docOpen, err := w.svc.CreateDocument(ctx, w.org, w.user["chen"], tracker.CreateDocumentInput{Title: "open doc"})
	if err != nil {
		t.Fatal(err)
	}
	due := t0.Add(time.Hour)
	in := notify.ReminderInput{RemindAt: &due}
	set := func(user, typ string, id uuid.UUID) {
		t.Helper()
		if _, err := svc.SetReminder(ctx, w.org, w.user[user].UserID, typ, id, in); err != nil {
			t.Fatalf("%s %s: %v", user, typ, err)
		}
	}
	// alice and bob can see ORB now; then alice loses everything, bob keeps ORB only.
	for _, who := range []string{"alice", "bob"} {
		set(who, notify.ReminderIssue, issue.ID)
		set(who, notify.ReminderProject, prOrb.ID)
		set(who, notify.ReminderDocument, docOrb.ID)
		set(who, notify.ReminderDocument, docOpen.ID)
	}
	w.restrict("alice") // selected, no team
	w.restrict("bob", "BBB")
	// carol keeps access; an agent has a reminder row too (made by SQL: the route refuses agents).
	set("carol", notify.ReminderIssue, issue.ID)
	w.exec(`INSERT INTO reminders (org_id, user_id, issue_id, remind_at) VALUES ($1, $2, $3, $4)`, w.org.ID, w.user["claude"].UserID, issue.ID, due)

	r, err := svc.DeliverDue(ctx, due)
	if err != nil {
		t.Fatal(err)
	}
	// alice: only the open document (no project). bob: the same. carol: the issue.
	if r.Delivered != 3 || r.Dropped != 7 || w.pendingReminders() != 0 {
		t.Fatalf("run %+v, pending %d", r, w.pendingReminders())
	}
	for who, want := range map[string]int{"alice": 1, "bob": 1, "carol": 1, "claude": 0} {
		if got := len(w.notes(who)); got != want {
			t.Errorf("%s: %d reminder rows, want %d", who, got, want)
		}
	}
	var onOpenDoc int
	if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE document_id = $1`, docOpen.ID).Scan(&onOpenDoc); err != nil || onOpenDoc != 2 {
		t.Fatalf("open doc rows %d %v", onOpenDoc, err)
	}
}

func TestReminder_CascadesAndOrgIsolation(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	due := t0.Add(time.Hour)
	if _, err := svc.SetReminder(ctx, w.org, w.user["alice"].UserID, notify.ReminderIssue, is.ID, notify.ReminderInput{RemindAt: &due}); err != nil {
		t.Fatal(err)
	}
	// A reminder in another org is not listed and not deletable here.
	other := uuid.New()
	w.exec(`INSERT INTO orgs (id, slug, name) VALUES ($1, 'other', 'Other')`, other)
	other2 := &auth.Org{ID: other, Slug: "other", Role: "member", Access: auth.TeamAccess{All: true}}
	list, err := svc.ListReminders(ctx, other2, w.user["alice"].UserID)
	if err != nil || len(list.Items) != 0 {
		t.Fatalf("other org list: %+v %v", list, err)
	}
	var id uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM reminders`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if err := svc.DeleteReminder(ctx, other2, w.user["alice"].UserID, id); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("other org delete: %v", err)
	}
	// Deleting the issue takes the reminder; removing the member takes theirs.
	if _, err := svc.SetReminder(ctx, w.org, w.user["bob"].UserID, notify.ReminderIssue, is.ID, notify.ReminderInput{RemindAt: &due}); err != nil {
		t.Fatal(err)
	}
	w.exec(`DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, w.org.ID, w.user["bob"].UserID)
	if w.pendingReminders() != 1 {
		t.Fatalf("member removal left %d reminders", w.pendingReminders())
	}
	w.exec(`DELETE FROM issues WHERE id = $1`, is.ID)
	if w.pendingReminders() != 0 {
		t.Fatalf("issue delete left %d reminders", w.pendingReminders())
	}
}

// ---- snooze and delete-read ----

func (w *world) note(user string, issue uuid.UUID, key string, at time.Time) uuid.UUID {
	w.t.Helper()
	n, err := w.q.InsertNotification(context.Background(), dbq.InsertNotificationParams{OrgID: w.org.ID, RecipientID: w.user[user].UserID,
		Kind: "assigned", IssueID: &issue, Data: []byte(`{}`), DedupeKey: key, Inbox: true})
	if err != nil {
		w.t.Fatal(err)
	}
	w.exec(`UPDATE notifications SET created_at = $2 WHERE id = $1`, n.ID, at)
	return n.ID
}

func listIDs(t *testing.T, svc *notify.Service, w *world, user string, q notify.InboxQuery) []uuid.UUID {
	t.Helper()
	page, err := svc.ListInbox(context.Background(), w.org, w.user[user].UserID, q)
	if err != nil {
		t.Fatal(err)
	}
	var out []uuid.UUID
	for _, it := range page.Items {
		out = append(out, it.ID)
	}
	return out
}

func TestSnooze_HidesThenReturnsUnreadAtTheTop(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	alice := w.user["alice"].UserID
	old := w.note("alice", is.ID, "old", t0.Add(-48*time.Hour))
	mid := w.note("alice", is.ID, "mid", t0.Add(-24*time.Hour))
	read := true
	if _, err := svc.PatchInbox(ctx, w.org, alice, old, notify.InboxPatch{Read: &read}); err != nil {
		t.Fatal(err)
	}
	until := t0.Add(3 * time.Hour)
	it, err := svc.PatchInbox(ctx, w.org, alice, old, notify.InboxPatch{SnoozedUntil: notify.OptionalTime{Set: true, Value: &until}})
	if err != nil || it.SnoozedUntil == nil || !it.SnoozedUntil.Equal(until) {
		t.Fatalf("snooze: %+v %v", it, err)
	}
	// Hidden from the list, the count and the stream; listed by snoozed=true.
	if got := listIDs(t, svc, w, "alice", notify.InboxQuery{}); len(got) != 1 || got[0] != mid {
		t.Fatalf("live list %v", got)
	}
	if got := listIDs(t, svc, w, "alice", notify.InboxQuery{Snoozed: true}); len(got) != 1 || got[0] != old {
		t.Fatalf("snoozed list %v", got)
	}
	if n, _ := svc.UnreadCount(ctx, w.org, alice); n != 1 {
		t.Fatalf("count %d, want 1 (mid only)", n)
	}
	rows, _ := svc.StreamRows(ctx, w.org, alice, 0, 50)
	if len(rows) != 1 || rows[0].ID != mid {
		t.Fatalf("stream %v", rows)
	}
	var seqBefore int64
	_ = w.pool.QueryRow(ctx, `SELECT inbox_seq FROM notifications WHERE id = $1`, old).Scan(&seqBefore)

	// Not due yet: it stays. Due: it returns unread, at the top, with a new seq.
	if r, err := svc.DeliverDue(ctx, until.Add(-time.Second)); err != nil || r.Returned != 0 {
		t.Fatalf("early: %+v %v", r, err)
	}
	if r, err := svc.DeliverDue(ctx, until); err != nil || r.Returned != 1 {
		t.Fatalf("due: %+v %v", r, err)
	}
	got := listIDs(t, svc, w, "alice", notify.InboxQuery{})
	if len(got) != 2 || got[0] != old {
		t.Fatalf("after return %v, want the returned row first", got)
	}
	var snoozed, readAt *time.Time
	var created time.Time
	var seqAfter int64
	if err := w.pool.QueryRow(ctx, `SELECT snoozed_until, read_at, created_at, inbox_seq FROM notifications WHERE id = $1`, old).Scan(&snoozed, &readAt, &created, &seqAfter); err != nil {
		t.Fatal(err)
	}
	if snoozed != nil || readAt != nil || !created.Equal(until) || seqAfter <= seqBefore {
		t.Fatalf("returned row: snoozed %v read %v created %v seq %d->%d", snoozed, readAt, created, seqBefore, seqAfter)
	}
	if n, _ := svc.UnreadCount(ctx, w.org, alice); n != 2 {
		t.Fatalf("count after return %d", n)
	}
	if rows, _ := svc.StreamRows(ctx, w.org, alice, seqBefore, 50); len(rows) == 0 || rows[len(rows)-1].ID != old {
		t.Fatalf("stream after return %v", rows)
	}
	// A repeat changes nothing.
	if r, _ := svc.DeliverDue(ctx, until.Add(time.Hour)); r.Returned != 0 {
		t.Fatalf("repeat %+v", r)
	}
}

func TestSnooze_Rules(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	alice := w.user["alice"].UserID
	n := w.note("alice", is.ID, "n", t0.Add(-time.Hour))
	at := func(d time.Duration) notify.OptionalTime {
		x := t0.Add(d)
		return notify.OptionalTime{Set: true, Value: &x}
	}
	yes := true

	for name, p := range map[string]notify.InboxPatch{
		"past": {SnoozedUntil: at(-time.Minute)}, "now": {SnoozedUntil: at(0)},
		"too far":      {SnoozedUntil: at(notify.MaxSnooze + time.Hour)},
		"with archive": {Archived: &yes, SnoozedUntil: at(time.Hour)}, "empty": {}} {
		if _, err := svc.PatchInbox(ctx, w.org, alice, n, p); !isStatus(err, http.StatusBadRequest) {
			t.Errorf("%s: %v, want 400", name, err)
		}
	}
	// Another member's row is 404.
	if _, err := svc.PatchInbox(ctx, w.org, w.user["bob"].UserID, n, notify.InboxPatch{SnoozedUntil: at(time.Hour)}); !isStatus(err, http.StatusNotFound) {
		t.Fatalf("bob: %v", err)
	}
	// null wakes the row now (without moving it).
	if _, err := svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{SnoozedUntil: at(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	it, err := svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{SnoozedUntil: notify.OptionalTime{Set: true}})
	if err != nil || it.SnoozedUntil != nil {
		t.Fatalf("wake: %+v %v", it, err)
	}
	// Archive clears a snooze; an archived row cannot be snoozed; un-archive and snooze in one patch is fine.
	if _, err := svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{SnoozedUntil: at(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	it, err = svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{Archived: &yes})
	if err != nil || it.SnoozedUntil != nil || it.ArchivedAt == nil {
		t.Fatalf("archive: %+v %v", it, err)
	}
	if _, err := svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{SnoozedUntil: at(time.Hour)}); !isStatus(err, http.StatusBadRequest) {
		t.Fatalf("snooze archived: %v", err)
	}
	no := false
	it, err = svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{Archived: &no, SnoozedUntil: at(time.Hour)})
	if err != nil || it.SnoozedUntil == nil || it.ArchivedAt != nil {
		t.Fatalf("unarchive and snooze: %+v %v", it, err)
	}
	if _, err := svc.ListInbox(ctx, w.org, alice, notify.InboxQuery{Snoozed: true, Archived: true}); !isStatus(err, http.StatusBadRequest) {
		t.Fatalf("snoozed and archived: %v", err)
	}
}

// A snoozed row is not pruned by retention, whatever its age.
func TestSnooze_RetentionKeepsSnoozedRows(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	alice := w.user["alice"].UserID
	n := w.note("alice", is.ID, "ancient", t0.Add(-400*24*time.Hour))
	until := t0.Add(24 * time.Hour)
	if _, err := svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{SnoozedUntil: notify.OptionalTime{Set: true, Value: &until}}); err != nil {
		t.Fatal(err)
	}
	if res, err := notify.Prune(ctx, w.q, t0); err != nil || res.Notifications != 0 {
		t.Fatalf("prune: %+v %v", res, err)
	}
	if _, err := svc.PatchInbox(ctx, w.org, alice, n, notify.InboxPatch{SnoozedUntil: notify.OptionalTime{Set: true}}); err != nil {
		t.Fatal(err)
	}
	if res, err := notify.Prune(ctx, w.q, t0); err != nil || res.Notifications != 1 {
		t.Fatalf("prune after wake: %+v %v", res, err)
	}
}

func TestDeleteRead(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	alice := w.user["alice"].UserID
	readOld := w.note("alice", is.ID, "r1", t0.Add(-3*time.Hour))
	readArch := w.note("alice", is.ID, "r2", t0.Add(-2*time.Hour))
	unread := w.note("alice", is.ID, "u", t0.Add(-time.Hour))
	readNew := w.note("alice", is.ID, "r3", t0.Add(time.Hour))
	readSnoozed := w.note("alice", is.ID, "r4", t0.Add(-4*time.Hour))
	bobs := w.note("bob", is.ID, "b", t0.Add(-5*time.Hour))
	yes := true
	for _, id := range []uuid.UUID{readOld, readArch, readNew, readSnoozed} {
		if _, err := svc.PatchInbox(ctx, w.org, alice, id, notify.InboxPatch{Read: &yes}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.PatchInbox(ctx, w.org, w.user["bob"].UserID, bobs, notify.InboxPatch{Read: &yes}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PatchInbox(ctx, w.org, alice, readArch, notify.InboxPatch{Archived: &yes}); err != nil {
		t.Fatal(err)
	}
	until := t0.Add(time.Hour)
	if _, err := svc.PatchInbox(ctx, w.org, alice, readSnoozed, notify.InboxPatch{SnoozedUntil: notify.OptionalTime{Set: true, Value: &until}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.DeleteRead(ctx, w.org, alice, notify.DeleteReadInput{}); !isStatus(err, http.StatusBadRequest) {
		t.Fatalf("no before: %v", err)
	}
	before := t0
	res, err := svc.DeleteRead(ctx, w.org, alice, notify.DeleteReadInput{Before: &before})
	if err != nil || res.Deleted != 2 {
		t.Fatalf("deleted %+v %v, want the read old and the read archived", res, err)
	}
	var left []uuid.UUID
	rows, _ := w.pool.Query(ctx, `SELECT id FROM notifications WHERE recipient_id = $1`, alice)
	for rows.Next() {
		var id uuid.UUID
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	rows.Close()
	if len(left) != 3 {
		t.Fatalf("left %v, want unread, read-newer-than-before and read-snoozed", left)
	}
	var bobLeft int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE recipient_id = $1`, w.user["bob"].UserID).Scan(&bobLeft)
	if bobLeft != 1 {
		t.Fatal("deleted another member's row")
	}
	// A repeat deletes nothing; a restricted caller keeps the rows it cannot see.
	if res, _ := svc.DeleteRead(ctx, w.org, alice, notify.DeleteReadInput{Before: &before}); res.Deleted != 0 {
		t.Fatalf("repeat %+v", res)
	}
	w.exec(`UPDATE notifications SET read_at = now() WHERE id = $1`, unread)
	restricted := *w.org
	restricted.Role, restricted.Access = "member", auth.NewTeamAccess("member", "selected", nil)
	later := t0.Add(24 * time.Hour)
	if res, err := svc.DeleteRead(ctx, &restricted, alice, notify.DeleteReadInput{Before: &later}); err != nil || res.Deleted != 0 {
		t.Fatalf("restricted %+v %v, want 0 (the issue is hidden)", res, err)
	}
	// An event was never written by any of this.
	var ev int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE type LIKE 'reminder%' OR type LIKE 'notification%'`).Scan(&ev)
	if ev != 0 {
		t.Fatalf("%d events", ev)
	}
}

// A reminder on a muted issue still delivers: the person asked for it (T86 #9).
func TestReminder_MutedIssueStillDelivers(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	alice := w.user["alice"].UserID
	w.exec(`INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'muted', 'manual')`, w.org.ID, is.ID, alice)
	due := t0.Add(time.Hour)
	if _, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderIssue, is.ID, notify.ReminderInput{RemindAt: &due}); err != nil {
		t.Fatal(err)
	}
	if r, err := svc.DeliverDue(ctx, due); err != nil || r.Delivered != 1 || len(w.notes("alice")) != 1 {
		t.Fatalf("muted: %+v %v", r, err)
	}
}

// One reminder that always fails never blocks the later ones, and it is parked
// after 5 attempts (T86 #11).
func TestReminder_PoisonRowIsSkippedAndParked(t *testing.T) {
	w, svc := newReminderWorld(t)
	ctx := context.Background()
	bad := w.createIssue("chen", tracker.CreateIssueInput{Title: "bad"})
	good := w.createIssue("chen", tracker.CreateIssueInput{Title: "good"})
	alice := w.user["alice"].UserID
	early, late := t0.Add(time.Hour), t0.Add(2*time.Hour)
	if _, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderIssue, bad.ID, notify.ReminderInput{RemindAt: &early}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetReminder(ctx, w.org, alice, notify.ReminderIssue, good.ID, notify.ReminderInput{RemindAt: &late}); err != nil {
		t.Fatal(err)
	}
	// Every insert of a reminder row for the bad issue fails.
	w.exec(`CREATE FUNCTION fail_reminder() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'poison'; END $$`)
	w.exec(`CREATE TRIGGER fail_reminder BEFORE INSERT ON notifications FOR EACH ROW WHEN (NEW.issue_id = '` + bad.ID.String() + `') EXECUTE FUNCTION fail_reminder()`)

	for run := 1; run <= 5; run++ {
		r, err := svc.DeliverDue(ctx, late)
		if err == nil || r.Failed != 1 {
			t.Fatalf("run %d: %+v %v, want one failure", run, r, err)
		}
		// The later reminder delivered on the first run, in spite of the failure before it.
		if got := len(w.notes("alice")); got != 1 {
			t.Fatalf("run %d: %d rows, want 1", run, got)
		}
	}
	var attempts int
	if err := w.pool.QueryRow(ctx, `SELECT attempts FROM reminders WHERE issue_id = $1`, bad.ID).Scan(&attempts); err != nil || attempts != 5 {
		t.Fatalf("attempts %d %v", attempts, err)
	}
	// Parked: the sixth run does not claim it.
	if r, err := svc.DeliverDue(ctx, late); err != nil || r.Failed != 0 {
		t.Fatalf("parked: %+v %v", r, err)
	}
	if w.pendingReminders() != 1 {
		t.Fatalf("the parked reminder is gone: %d", w.pendingReminders())
	}
}

// Every notification kind can be inserted after `up`, so a later migration that
// rewrites the CHECK lists and drops one fails here (T86 #17).
func TestNotificationKinds_AllInsertable(t *testing.T) {
	w, _ := newReminderWorld(t)
	is := w.createIssue("chen", tracker.CreateIssueInput{})
	pr, err := w.svc.CreateProject(context.Background(), w.org, w.user["chen"], tracker.CreateProjectInput{Name: "P"})
	if err != nil {
		t.Fatal(err)
	}
	doc, err := w.svc.CreateDocument(context.Background(), w.org, w.user["chen"], tracker.CreateDocumentInput{Title: "D"})
	if err != nil {
		t.Fatal(err)
	}
	alice := w.user["alice"].UserID
	ins := func(kind string, issue, project, document *uuid.UUID) {
		t.Helper()
		w.exec(`INSERT INTO notifications (org_id, recipient_id, kind, issue_id, project_id, document_id, dedupe_key, inbox)
			VALUES ($1, $2, $3, $4, $5, $6, $7, true)`, w.org.ID, alice, kind, issue, project, document, "kind:"+kind+uuid.NewString())
	}
	for _, k := range []string{"assigned", "state_change", "comment", "mention", "new_issue", "change_request"} {
		ins(k, &is.ID, nil, nil)
	}
	ins("project_update_due", nil, &pr.ID, nil)
	ins("project_follow", &is.ID, &pr.ID, nil)
	ins("reminder", &is.ID, nil, nil)
	ins("reminder", nil, &pr.ID, nil)
	w.exec(`INSERT INTO notifications (org_id, recipient_id, kind, document_id, dedupe_key, inbox) VALUES ($1, $2, 'reminder', $3, 'kind:reminder-doc', true)`, w.org.ID, alice, doc.ID)
}
