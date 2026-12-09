package notify_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/httpx"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// Document subscriptions (LAUN-395, docs/internal/decisions-T134-document-subscriptions.md).

func (w *world) mkDoc(in tracker.CreateDocumentInput) tracker.Document {
	w.t.Helper()
	d, err := w.svc.CreateDocument(context.Background(), w.org, w.user["chen"], in)
	if err != nil {
		w.t.Fatalf("CreateDocument: %v", err)
	}
	return d
}

func (w *world) subscribeDoc(user string, d tracker.Document) {
	w.t.Helper()
	if _, err := notify.New(w.pool).SubscribeDocument(context.Background(), w.org.ID, w.user[user].UserID, d.ID); err != nil {
		w.t.Fatalf("SubscribeDocument: %v", err)
	}
}

// docRows reads the document_update rows of one user: "what" words.
func (w *world) docRows(user string) []string {
	w.t.Helper()
	rs, err := w.pool.Query(context.Background(), `SELECT data->>'what' FROM notifications
		WHERE recipient_id = $1 AND kind = 'document_update' AND inbox ORDER BY inbox_seq`, w.user[user].UserID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var s string
		if err := rs.Scan(&s); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, s)
	}
	return out
}

func (w *world) editDoc(by string, d tracker.Document, content string) {
	w.t.Helper()
	if _, err := w.svc.UpdateDocument(context.Background(), w.org, w.user[by], d.ID.String(),
		tracker.UpdateDocumentInput{Content: httpx.Opt[string]{Set: true, V: content}}); err != nil {
		w.t.Fatalf("UpdateDocument: %v", err)
	}
}

// An edit and a comment tell the subscriber; the actor, a non-subscriber and a
// replay get nothing more. The row is inbox only and holds no text.
func TestDocumentSubscription_EditAndComment(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	d := w.mkDoc(tracker.CreateDocumentInput{Title: "Secret title", Content: "one"})
	w.subscribeDoc("alice", d)
	w.subscribeDoc("chen", d) // the actor of every change below
	w.run()
	if got := w.docRows("alice"); len(got) != 0 {
		t.Fatalf("a create notified: %v", got)
	}

	w.editDoc("chen", d, "two")
	if _, err := w.svc.CreateDocumentComment(ctx, w.org, w.user["chen"], d.ID.String(), tracker.CommentInput{Body: "secret body"}); err != nil {
		t.Fatal(err)
	}
	w.run()
	w.run() // replay
	eq(t, "alice", w.docRows("alice"), []string{"edited", "comment"})
	eq(t, "bob", w.docRows("bob"), nil)
	eq(t, "chen (actor)", w.docRows("chen"), nil)

	var emails int
	var data string
	if err := w.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM notification_emails WHERE recipient_id = $1),
		(SELECT string_agg(data::text, ' ') FROM notifications WHERE recipient_id = $1 AND kind = 'document_update')`,
		w.user["alice"].UserID).Scan(&emails, &data); err != nil {
		t.Fatal(err)
	}
	if emails != 0 {
		t.Errorf("a document row made mail: %d", emails)
	}
	for _, bad := range []string{"secret", "Secret"} {
		if strings.Contains(data, bad) {
			t.Errorf("data holds text %q: %s", bad, data)
		}
	}

	// A change that is not the title or the content tells nobody.
	w.editDoc("chen", d, "two") // same content: no change
	w.run()
	eq(t, "alice after a no-op", w.docRows("alice"), []string{"edited", "comment"})

	// Unsubscribe: the next edit is silent.
	if err := notify.New(w.pool).UnsubscribeDocument(ctx, w.org.ID, w.user["alice"].UserID, d.ID); err != nil {
		t.Fatal(err)
	}
	w.editDoc("chen", d, "three")
	w.run()
	eq(t, "alice after unsubscribe", w.docRows("alice"), []string{"edited", "comment"})
}

// A subscriber who cannot see the document's team gets nothing (T20), and the
// row a hidden document leaves is not listed in the inbox.
func TestDocumentSubscription_HiddenTeam(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := tracker.CreateTeamTx(ctx, w.q, w.org.ID, "BBB", "Team B", ""); err != nil {
		t.Fatal(err)
	}
	var teamB uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'BBB'`, w.org.ID).Scan(&teamB); err != nil {
		t.Fatal(err)
	}
	d := w.mkDoc(tracker.CreateDocumentInput{Title: "Team B doc", TeamID: &teamB})
	w.restrict("bob", "ORB")
	for _, u := range []string{"alice", "bob"} {
		w.exec(`INSERT INTO document_subscriptions (org_id, document_id, user_id) VALUES ($1, $2, $3)`, w.org.ID, d.ID, w.user[u].UserID)
	}
	w.editDoc("chen", d, "changed")
	w.run()
	eq(t, "alice (sees all)", w.docRows("alice"), []string{"edited"})
	eq(t, "bob (hidden team)", w.docRows("bob"), nil)

	// A row made while bob saw the team: a later restriction hides it from the inbox.
	w.exec(`INSERT INTO notifications (org_id, recipient_id, kind, document_id, data, dedupe_key, inbox)
		VALUES ($1, $2, 'document_update', $3, '{"what":"edited"}', 'old', true)`, w.org.ID, w.user["bob"].UserID, d.ID)
	bob := *w.org
	bob.Role = "member"
	bob.Access = auth.NewTeamAccess("member", "selected", []uuid.UUID{w.teamID()})
	page, err := notify.New(w.pool).ListInbox(ctx, &bob, w.user["bob"].UserID, notify.InboxQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 0 {
		t.Errorf("the inbox shows a hidden document row: %+v", page.Items)
	}
	n, err := notify.New(w.pool).UnreadCount(ctx, &bob, w.user["bob"].UserID)
	if err != nil || n != 0 {
		t.Errorf("unread count = %v, %v", n, err)
	}
}

// The bell rows are composite-keyed: another org's document cannot be
// subscribed to, and the row goes with the document.
func TestDocumentSubscription_OrgKeysAndCascade(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	d := w.mkDoc(tracker.CreateDocumentInput{Title: "Doc"})
	org2, err := w.q.InsertOrg(ctx, dbq.InsertOrgParams{Slug: "other", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := notify.New(w.pool).SubscribeDocument(ctx, org2.ID, w.user["alice"].UserID, d.ID); err == nil {
		t.Error("subscribed to a document through another org")
	}
	w.subscribeDoc("alice", d)
	w.subscribeDoc("alice", d) // a repeat is fine
	got, err := notify.New(w.pool).GetDocumentSubscription(ctx, w.org.ID, w.user["alice"].UserID, d.ID)
	if err != nil || !got.Subscribed {
		t.Fatalf("get: %+v %v", got, err)
	}
	if other, _ := notify.New(w.pool).GetDocumentSubscription(ctx, w.org.ID, w.user["bob"].UserID, d.ID); other.Subscribed {
		t.Error("bob is subscribed through alice's row")
	}
	w.exec(`DELETE FROM documents WHERE org_id = $1 AND id = $2`, w.org.ID, d.ID)
	var n int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM document_subscriptions`).Scan(&n)
	if n != 0 {
		t.Errorf("rows left after the document went: %d", n)
	}
}

// docKinds makes one document of each parent kind in team BBB (hidden for a
// member who only sees ORB) and one org-level document. Each has an inbox row
// and a reminder for bob. Dropping one branch of the document scope in any of
// the inbox, count, single-item or reminder queries fails this test.
func TestDocumentScope_AllParentKinds(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := tracker.CreateTeamTx(ctx, w.q, w.org.ID, "BBB", "Team B", ""); err != nil {
		t.Fatal(err)
	}
	var teamB uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'BBB'`, w.org.ID).Scan(&teamB); err != nil {
		t.Fatal(err)
	}
	isB := w.createIssue("chen", tracker.CreateIssueInput{Team: "BBB", Title: "b issue"})
	isA := w.createIssue("chen", tracker.CreateIssueInput{Team: "ORB", Title: "a issue"})
	var cycB uuid.UUID
	w.exec(`INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at) VALUES ($1, $2, 1, now(), now() + interval '7 days')`, w.org.ID, teamB)
	if err := w.pool.QueryRow(ctx, `SELECT id FROM cycles WHERE org_id = $1 AND team_id = $2`, w.org.ID, teamB).Scan(&cycB); err != nil {
		t.Fatal(err)
	}
	var teamA uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'ORB'`, w.org.ID).Scan(&teamA); err != nil {
		t.Fatal(err)
	}
	projB := w.mkProject("Only B", "BBB")
	cases := []struct {
		name    string
		in      tracker.CreateDocumentInput
		visible bool
	}{
		{"org-level", tracker.CreateDocumentInput{Title: "org"}, true},
		{"project of hidden team", tracker.CreateDocumentInput{Title: "p", ProjectID: &projB.ID}, false},
		{"hidden team", tracker.CreateDocumentInput{Title: "t", TeamID: &teamB}, false},
		{"visible team", tracker.CreateDocumentInput{Title: "ta", TeamID: &teamA}, true},
		{"issue of hidden team", tracker.CreateDocumentInput{Title: "i", IssueID: &isB.ID}, false},
		{"issue of visible team", tracker.CreateDocumentInput{Title: "ia", IssueID: &isA.ID}, true},
		{"cycle of hidden team", tracker.CreateDocumentInput{Title: "c", CycleID: &cycB}, false},
	}
	w.restrict("bob", "ORB")
	bobID := w.user["bob"].UserID
	ids := map[string]uuid.UUID{}
	for i, c := range cases {
		d := w.mkDoc(c.in)
		ids[c.name] = d.ID
		w.exec(`INSERT INTO notifications (org_id, recipient_id, kind, document_id, data, dedupe_key, inbox)
			VALUES ($1, $2, 'document_update', $3, '{"what":"edited"}', $4, true)`, w.org.ID, bobID, d.ID, fmt.Sprintf("k%d", i))
		w.exec(`INSERT INTO reminders (org_id, user_id, document_id, remind_at) VALUES ($1, $2, $3, now() + interval '2 days')`, w.org.ID, bobID, d.ID)
	}
	bob := *w.org
	bob.Role = "member"
	bob.Access = auth.NewTeamAccess("member", "selected", []uuid.UUID{w.teamID()})
	svc := notify.New(w.pool)
	page, err := svc.ListInbox(ctx, &bob, bobID, notify.InboxQuery{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	inInbox := map[uuid.UUID]uuid.UUID{} // document id -> notification id
	for _, it := range page.Items {
		if it.Document != nil {
			inInbox[it.Document.ID] = it.ID
		}
	}
	want := 0
	for _, c := range cases {
		if c.visible {
			want++
		}
	}
	unread, err := svc.UnreadCount(ctx, &bob, bobID)
	if err != nil || int(unread) != want {
		t.Errorf("unread count = %d (%v), want %d", unread, err, want)
	}
	rems, err := svc.ListReminders(ctx, &bob, bobID)
	if err != nil {
		t.Fatal(err)
	}
	inRem := map[uuid.UUID]bool{}
	for _, r := range rems.Items {
		inRem[r.TargetID] = true
	}
	for _, c := range cases {
		id := ids[c.name]
		if _, got := inInbox[id]; got != c.visible {
			t.Errorf("%s: in inbox = %v, want %v", c.name, got, c.visible)
		}
		if inRem[id] != c.visible {
			t.Errorf("%s: in reminders = %v, want %v", c.name, inRem[id], c.visible)
		}
		var nid uuid.UUID
		_ = w.pool.QueryRow(ctx, `SELECT id FROM notifications WHERE recipient_id = $1 AND document_id = $2`, bobID, id).Scan(&nid)
		all, ids := bob.Access.Args()
		if _, err := w.q.GetInboxItem(ctx, dbq.GetInboxItemParams{OrgID: w.org.ID, RecipientID: bobID, ID: nid, AllTeams: all, TeamIds: ids}); (err == nil) != c.visible {
			t.Errorf("%s: GetInboxItem err = %v, want visible=%v", c.name, err, c.visible)
		}
	}
}

// The consumer's live check covers every parent kind: bob sees only ORB, so a
// subscription to a document under team BBB (by team, issue or cycle) or a
// BBB project gives nothing, and the ORB ones give a row.
func TestDocumentSubscription_ParentKindEligibility(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := tracker.CreateTeamTx(ctx, w.q, w.org.ID, "BBB", "Team B", ""); err != nil {
		t.Fatal(err)
	}
	var teamB uuid.UUID
	if err := w.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1 AND key = 'BBB'`, w.org.ID).Scan(&teamB); err != nil {
		t.Fatal(err)
	}
	isB := w.createIssue("chen", tracker.CreateIssueInput{Team: "BBB", Title: "b"})
	isA := w.createIssue("chen", tracker.CreateIssueInput{Team: "ORB", Title: "a"})
	var cycB uuid.UUID
	w.exec(`INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at) VALUES ($1, $2, 1, now(), now() + interval '7 days')`, w.org.ID, teamB)
	if err := w.pool.QueryRow(ctx, `SELECT id FROM cycles WHERE org_id = $1 AND team_id = $2`, w.org.ID, teamB).Scan(&cycB); err != nil {
		t.Fatal(err)
	}
	projB := w.mkProject("Only B", "BBB")
	w.restrict("bob", "ORB")
	cases := []struct {
		name string
		in   tracker.CreateDocumentInput
		want []string
	}{
		{"issue hidden", tracker.CreateDocumentInput{Title: "i", IssueID: &isB.ID}, nil},
		{"issue visible", tracker.CreateDocumentInput{Title: "ia", IssueID: &isA.ID}, []string{"edited"}},
		{"cycle hidden", tracker.CreateDocumentInput{Title: "c", CycleID: &cycB}, nil},
		{"project hidden", tracker.CreateDocumentInput{Title: "p", ProjectID: &projB.ID}, nil},
	}
	for _, c := range cases {
		w.exec(`DELETE FROM notifications WHERE kind = 'document_update'`)
		d := w.mkDoc(c.in)
		w.exec(`INSERT INTO document_subscriptions (org_id, document_id, user_id) VALUES ($1, $2, $3)`, w.org.ID, d.ID, w.user["bob"].UserID)
		w.editDoc("chen", d, "changed "+c.name)
		w.run()
		eq(t, c.name, w.docRows("bob"), c.want)
	}
}
