package notify_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/httpx"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// Project follows (LAUN-277, docs/internal/decisions-T73-project-follow.md).

func (w *world) mkProject(name string, teams ...string) tracker.Project {
	w.t.Helper()
	p, err := w.svc.CreateProject(context.Background(), w.org, w.user["chen"], tracker.CreateProjectInput{Name: name, Teams: teams})
	if err != nil {
		w.t.Fatalf("CreateProject: %v", err)
	}
	return p
}

func (w *world) follow(user string, p tracker.Project, in notify.ProjectFollowInput) {
	w.t.Helper()
	if _, err := notify.New(w.pool).FollowProject(context.Background(), w.org, w.user[user].UserID, p.ID, in); err != nil {
		w.t.Fatalf("FollowProject: %v", err)
	}
}

func bp(b bool) *bool { return &b }

// whatOf reads data.what of the notifications of one user.
func (w *world) whatOf(user string) []string {
	w.t.Helper()
	rs, err := w.pool.Query(context.Background(), `SELECT data FROM notifications WHERE recipient_id = $1 AND kind = 'project_follow' ORDER BY inbox_seq`, w.user[user].UserID)
	if err != nil {
		w.t.Fatal(err)
	}
	defer rs.Close()
	var out []string
	for rs.Next() {
		var raw []byte
		if err := rs.Scan(&raw); err != nil {
			w.t.Fatal(err)
		}
		var d struct{ What, StateType string }
		_ = json.Unmarshal(raw, &d)
		out = append(out, strings.Trim(d.What+" "+d.StateType, " "))
	}
	return out
}

func eq(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// The four things, each behind its own choice: alice follows with every choice
// on, bob only the updates. The actor is never told.
func TestProjectFollow_FourKinds(t *testing.T) {
	w := newWorld(t)
	p := w.mkProject("Alpha")
	w.follow("alice", p, notify.ProjectFollowInput{DescriptionChanges: bp(true)})
	w.follow("bob", p, notify.ProjectFollowInput{NewIssues: bp(false), ClosedIssues: bp(false)})
	w.follow("chen", p, notify.ProjectFollowInput{DescriptionChanges: bp(true)}) // the actor of every change below

	is := w.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID})
	w.run()
	eq(t, "alice after the new issue", w.whatOf("alice"), []string{"new_issue"})
	eq(t, "bob after the new issue", w.whatOf("bob"), nil)

	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{State: str("In Progress")})
	w.run()
	eq(t, "a started issue is no closed issue", w.whatOf("alice"), []string{"new_issue"})
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{State: str("Done")})
	w.run()
	eq(t, "alice after the completed issue", w.whatOf("alice"), []string{"new_issue", "issue_closed completed"})
	is2 := w.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID})
	w.updateIssue("chen", is2.Identifier, tracker.UpdateIssueInput{State: str("Canceled")})
	w.run()
	eq(t, "alice after the canceled issue", w.whatOf("alice"), []string{"new_issue", "issue_closed completed", "new_issue", "issue_closed canceled"})

	if _, err := w.svc.CreateProjectUpdate(context.Background(), w.org, w.user["chen"], p.ID, tracker.CreateProjectUpdateInput{Health: "on_track", Body: "SECRET BODY"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.UpdateProject(context.Background(), w.org, w.user["chen"], p.ID, tracker.UpdateProjectInput{Description: str("SECRET TEXT")}); err != nil {
		t.Fatal(err)
	}
	w.run()
	eq(t, "bob", w.whatOf("bob"), []string{"update"})
	got := w.whatOf("alice")
	eq(t, "alice's last two", got[len(got)-2:], []string{"update", "description"})
	if n := len(w.whatOf("chen")); n != 0 {
		t.Errorf("the actor got %d notifications", n)
	}
	var leak int
	if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE data::text ILIKE '%secret%'`).Scan(&leak); err != nil || leak != 0 {
		t.Errorf("a notification holds text: %d %v", leak, err)
	}
	// An issue moved into the project is a new issue; a move out gives nothing.
	other := w.createIssue("chen", tracker.CreateIssueInput{})
	w.run()
	before := len(w.whatOf("alice"))
	w.updateIssue("chen", other.Identifier, tracker.UpdateIssueInput{ProjectID: httpx.Opt[uuid.UUID]{Set: true, V: p.ID}})
	w.run()
	if got := w.whatOf("alice"); len(got) != before+1 || got[len(got)-1] != "new_issue" {
		t.Errorf("moved in: %v", got)
	}
}

// A muted issue gives no project follow notification; an assignee who also
// follows gets one notification from the event, the assigned one; the replay
// of the feed makes nothing new; an agent and a follower of another project
// get nothing.
func TestProjectFollow_MutedAssignedReplayAgents(t *testing.T) {
	w := newWorld(t)
	p, q := w.mkProject("Alpha"), w.mkProject("Beta")
	for _, u := range []string{"alice", "bob"} {
		w.follow(u, p, notify.ProjectFollowInput{})
	}
	w.follow("carol", q, notify.ProjectFollowInput{})
	w.exec(`INSERT INTO project_follows (org_id, user_id, project_id) VALUES ($1, $2, $3)`, w.org.ID, w.user["claude"].UserID, p.ID) // an agent row, made by hand

	is := w.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID, Assignee: "alice"})
	w.run()
	w.wantRows("alice:assigned", "bob:project_follow")

	// bob mutes the issue: nothing for the completed issue.
	w.exec(`INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'muted', 'manual')`, w.org.ID, is.ID, w.user["bob"].UserID)
	w.clear()
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{State: str("Done")})
	w.run()
	w.wantRows("alice:state_change") // the assignee hears the state change once; bob muted; chen acted
	w.run()
	w.wantRows("alice:state_change")

	// The replay of the whole feed makes no second row.
	count := func() (n int) {
		if err := w.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	w.clear()
	w.exec(`UPDATE notification_cursors SET last_seq = 0 WHERE org_id = $1`, w.org.ID)
	w.exec(`UPDATE events SET created_at = now()`)
	w.run()
	first := count()
	w.exec(`UPDATE notification_cursors SET last_seq = 0 WHERE org_id = $1`, w.org.ID)
	w.run()
	if again := count(); again != first || first == 0 {
		t.Errorf("rows after a replay: %d, then %d", first, again)
	}
	for _, r := range w.rows(w.org.ID) {
		if r.To == "claude" || r.To == "carol" || r.To == "chen" {
			t.Errorf("notified %s", r)
		}
	}
}

// A follower who cannot see the project, or the issue's team, gets nothing,
// and the follow of a hidden project is 404 and not listed.
func TestProjectFollow_HiddenProjectAndTeam(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := tracker.CreateTeamTx(ctx, w.q, w.org.ID, "BBB", "Team B", ""); err != nil {
		t.Fatal(err)
	}
	pb := w.mkProject("Only B", "BBB")         // hidden for bob
	pab := w.mkProject("Shared", "ORB", "BBB") // visible for bob, but an issue of BBB is not
	w.restrict("bob", "ORB")
	for _, p := range []tracker.Project{pb, pab} {
		w.exec(`INSERT INTO project_follows (org_id, user_id, project_id) VALUES ($1, $2, $3)`, w.org.ID, w.user["bob"].UserID, p.ID)
		w.exec(`INSERT INTO project_follows (org_id, user_id, project_id) VALUES ($1, $2, $3)`, w.org.ID, w.user["alice"].UserID, p.ID)
	}
	w.createIssue("chen", tracker.CreateIssueInput{Team: "BBB", ProjectID: &pb.ID})
	w.createIssue("chen", tracker.CreateIssueInput{Team: "BBB", ProjectID: &pab.ID})
	w.createIssue("chen", tracker.CreateIssueInput{Team: "ORB", ProjectID: &pab.ID})
	if _, err := w.svc.CreateProjectUpdate(ctx, w.org, w.user["chen"], pb.ID, tracker.CreateProjectUpdateInput{Health: "on_track"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.CreateProjectUpdate(ctx, w.org, w.user["chen"], pab.ID, tracker.CreateProjectUpdateInput{Health: "on_track"}); err != nil {
		t.Fatal(err)
	}
	w.run()
	// alice sees everything: 3 issues + 2 updates. bob: the ORB issue and the update of the shared project.
	if n := len(w.whatOf("alice")); n != 5 {
		t.Errorf("alice: %d, want 5", n)
	}
	eq(t, "bob", w.whatOf("bob"), []string{"new_issue", "update"})

	bob := *w.org
	bob.Role, bob.Access = "member", auth.NewTeamAccess("member", "selected", []uuid.UUID{w.teamID()})
	svc := notify.New(w.pool)
	list, err := svc.ListProjectFollows(ctx, &bob, w.user["bob"].UserID)
	if err != nil || len(list.Items) != 1 || list.Items[0].ProjectID != pab.ID {
		t.Errorf("list: %+v %v", list, err)
	}
	var he *httpx.Error
	if _, err := svc.FollowProject(ctx, &bob, w.user["bob"].UserID, pb.ID, notify.ProjectFollowInput{}); !errors.As(err, &he) || he.Status != http.StatusNotFound {
		t.Errorf("follow hidden: %v", err)
	}
	if err := svc.UnfollowProject(ctx, &bob, w.user["bob"].UserID, pb.ID); !errors.As(err, &he) || he.Status != http.StatusNotFound {
		t.Errorf("unfollow hidden: %v", err)
	}
	var rows int
	_ = w.pool.QueryRow(ctx, `SELECT count(*) FROM project_follows WHERE user_id = $1`, w.user["bob"].UserID).Scan(&rows)
	if rows != 2 {
		t.Errorf("a refused call changed the follows: %d", rows)
	}
}

// The settings: the event project_follow resolves like the others (inbox on,
// email off by default), and email follows the setting.
func TestProjectFollow_ChannelsFollowSettings(t *testing.T) {
	w := newWorld(t)
	p := w.mkProject("Alpha")
	w.follow("alice", p, notify.ProjectFollowInput{})
	w.follow("bob", p, notify.ProjectFollowInput{})
	w.exec(`INSERT INTO notification_settings (org_id, user_id, event, email, inbox) VALUES ($1, $2, 'project_follow', 'on', 'off')`, w.org.ID, w.user["bob"].UserID)
	w.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID})
	w.run()
	got := map[string]string{}
	for _, r := range w.rows(w.org.ID) {
		got[r.To] = r.String()
	}
	if got["alice"] != "alice:project_follow inbox=true email=false" || got["bob"] != "bob:project_follow inbox=false email=true" {
		t.Errorf("rows %v", got)
	}
}

// The mail and the inbox item of a follow of an issue event: fixed sentences,
// the issue identifier, no title; the inbox item holds the project and the
// issue. A recipient who lost the issue's team before the send gets no mail
// (access_removed).
func TestProjectFollow_InboxItemAndMail(t *testing.T) {
	sw := newSWorld(t)
	p := sw.mkProject("Launch <b>")
	sw.follow("alice", p, notify.ProjectFollowInput{})
	sw.follow("bob", p, notify.ProjectFollowInput{})
	for _, u := range []string{"alice", "bob"} {
		sw.exec(`INSERT INTO notification_settings (org_id, user_id, event, email) VALUES ($1, $2, 'project_follow', 'on')`, sw.org.ID, sw.user[u].UserID)
	}
	is := sw.createIssue("chen", tracker.CreateIssueInput{ProjectID: &p.ID, Title: "TOPSECRETTITLE"})
	sw.run()
	// bob loses the team before the mail goes out.
	sw.restrict("bob")
	res := sw.send()
	if res.Mails != 1 || res.Skipped != 1 {
		t.Fatalf("send %+v", res)
	}
	msgs := sw.m.sent()
	if len(msgs) != 1 || msgs[0].To != "alice@example.test" {
		t.Fatalf("mail %+v", msgs)
	}
	m := msgs[0]
	if m.Subject != "Launch <b>: New issue" || !strings.Contains(m.Text, "A new issue was added to Launch <b>.") ||
		!strings.Contains(m.Text, testBase+"/orbit/issue/"+is.Identifier) || strings.Contains(m.Text, "TOPSECRETTITLE") || strings.Contains(m.HTML, "TOPSECRETTITLE") ||
		!strings.Contains(m.Headers["List-Unsubscribe"], "/api/v1/notifications/unsubscribe/") {
		t.Fatalf("mail %+v", m)
	}
	var reason string
	if err := sw.pool.QueryRow(context.Background(), `SELECT skip_reason FROM notification_emails WHERE recipient_id = $1`, sw.user["bob"].UserID).Scan(&reason); err != nil || reason != notify.SkipAccessRemoved {
		t.Fatalf("bob's mail: %q %v", reason, err)
	}
	page, err := notify.New(sw.pool).ListInbox(context.Background(), sw.org, sw.user["alice"].UserID, notify.InboxQuery{})
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("inbox %+v %v", page, err)
	}
	it := page.Items[0]
	if it.Kind != "project_follow" || it.Project == nil || it.Project.ID != p.ID || it.Issue == nil || it.Issue.ID != is.ID ||
		it.Data.What == nil || *it.Data.What != "new_issue" || it.Actor == nil {
		t.Fatalf("item %+v", it)
	}
}

// A project moved from A to B tells the followers of B only; a move out of a
// project tells nobody; a move into a project and a close in ONE update are two
// facts and make two notifications; a bulk create makes one row per issue.
func TestProjectFollow_MovesBothKindsAndBulk(t *testing.T) {
	w := newWorld(t)
	a, b := w.mkProject("A"), w.mkProject("B")
	w.follow("alice", a, notify.ProjectFollowInput{})
	w.follow("bob", b, notify.ProjectFollowInput{})
	proj := func(id uuid.UUID) httpx.Opt[uuid.UUID] { return httpx.Opt[uuid.UUID]{Set: true, V: id} }

	is := w.createIssue("chen", tracker.CreateIssueInput{ProjectID: &a.ID})
	w.run()
	w.clear()
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{ProjectID: proj(b.ID)})
	w.run()
	w.wantRows("bob:project_follow") // A's follower hears nothing of the move out

	// Out of every project: nobody.
	w.clear()
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{ProjectID: httpx.Opt[uuid.UUID]{Set: true, Null: true}})
	w.run()
	w.wantRows()

	// Moved into A and Done in one update: two facts.
	w.updateIssue("chen", is.Identifier, tracker.UpdateIssueInput{ProjectID: proj(a.ID), State: str("Done")})
	w.run()
	got := w.whatOf("alice")
	slices.Sort(got) // both rows are made in one transaction: no order between them
	eq(t, "alice", got, []string{"issue_closed completed", "new_issue"})

	// A bulk create: one row per issue and follower.
	w.clear()
	for i := 0; i < 5; i++ {
		w.createIssue("chen", tracker.CreateIssueInput{ProjectID: &a.ID})
	}
	w.run()
	if n := len(w.whatOf("alice")); n != 5 {
		t.Errorf("bulk: %d rows, want 5", n)
	}
}

// A follow row kept after access loss: its project_follow notification is hidden
// in the list, the unread count and the stream.
func TestProjectFollow_RowHiddenAfterAccessLoss(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	if _, err := tracker.CreateTeamTx(ctx, w.q, w.org.ID, "BBB", "Team B", ""); err != nil {
		t.Fatal(err)
	}
	p := w.mkProject("Only B", "BBB")
	w.follow("bob", p, notify.ProjectFollowInput{})
	w.createIssue("chen", tracker.CreateIssueInput{Team: "BBB", ProjectID: &p.ID})
	w.run()
	svc := notify.New(w.pool)
	bob := w.user["bob"].UserID
	count := func(o *auth.Org) (list int, unread int64, stream int) {
		page, err := svc.ListInbox(ctx, o, bob, notify.InboxQuery{})
		if err != nil {
			t.Fatal(err)
		}
		u, err := svc.UnreadCount(ctx, o, bob)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := svc.StreamRows(ctx, o, bob, 0, 50)
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Items), u, len(rows)
	}
	if l, u, s := count(w.org); l != 1 || u != 1 || s != 1 {
		t.Fatalf("with access: %d %d %d", l, u, s)
	}
	orb := *w.org
	orb.Role, orb.Access = "member", auth.NewTeamAccess("member", "selected", []uuid.UUID{w.teamID()})
	if l, u, s := count(&orb); l != 0 || u != 0 || s != 0 {
		t.Fatalf("after access loss: %d %d %d", l, u, s)
	}
}
