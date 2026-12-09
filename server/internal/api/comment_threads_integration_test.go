package api

import (
	"context"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"devops/internal/events"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// LAUN-261 (decisions-T60-comment-threads.md): resolve a thread, and make an
// issue or sub-issue from a comment.

func (e *env) threadComment(token, issue string, body string, parent any) tracker.Comment {
	e.t.Helper()
	in := map[string]any{"body": body}
	if parent != nil {
		in["parentId"] = parent
	}
	var c tracker.Comment
	e.must(201, e.do("POST", O+"/issues/"+issue+"/comments", token, in)).json(e.t, &c)
	return c
}

func (e *env) resolvedEventCount(flag bool) int {
	e.t.Helper()
	return e.countRows(`SELECT count(*) FROM events WHERE type = 'comment.updated' AND payload ? 'resolved' AND (payload->>'resolved')::boolean = $1`, flag)
}

// Resolving an issue thread reuses the T117 routes, side table and event.
func TestCommentThreads_Resolve(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "thread"})
	root := e.threadComment(e.chen, is.Identifier, "root words", nil)
	reply := e.threadComment(e.claude, is.Identifier, "reply", root.ID)
	if root.ResolvedAt != nil || root.ResolvedBy != nil {
		t.Fatalf("a new comment is open: %+v", root)
	}
	// A reply cannot be resolved (T117 #15).
	e.must(400, e.do("POST", O+"/comments/"+reply.ID.String()+"/resolve", e.chen, nil))

	// Any writer (here an agent) may resolve the root.
	before := e.resolvedEventCount(true)
	var got tracker.Comment
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/resolve", e.claude, nil)).json(t, &got)
	if got.ID != root.ID || got.ResolvedAt == nil || got.ResolvedBy == nil || got.ResolvedBy.Username != "claude" || got.Author == nil || got.Author.Username != "chen" {
		t.Fatalf("resolve answers the root with the resolver: %+v", got)
	}
	if e.resolvedEventCount(true) != before+1 {
		t.Fatal("no comment.updated event with resolved=true")
	}
	// A repeat changes nothing and emits nothing; the first resolver stays.
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/resolve", e.chen, nil)).json(t, &got)
	if e.resolvedEventCount(true) != before+1 || got.ResolvedBy.Username != "claude" {
		t.Fatalf("a repeat changed something: %+v", got)
	}
	// The payload holds ids and the flag only.
	var payload string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT payload::text FROM events WHERE type = 'comment.updated' AND payload ? 'resolved' ORDER BY seq DESC LIMIT 1`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(payload, "words") || !strings.Contains(payload, root.ID.String()) {
		t.Fatalf("payload %s", payload)
	}

	// Reads show the state on the root only; a new reply does not reopen.
	e.threadComment(e.chen, is.Identifier, "late reply", root.ID)
	var list struct {
		Items []tracker.Comment `json:"items"`
	}
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier+"/comments", e.chen, nil)).json(t, &list)
	open := 0
	for _, c := range list.Items {
		if c.ID == root.ID {
			if c.ResolvedAt == nil || c.ResolvedBy == nil || c.ResolvedBy.Username != "claude" {
				t.Fatalf("list: %+v", c)
			}
		} else if c.ResolvedAt != nil || c.ResolvedBy != nil {
			t.Fatalf("a reply carries the state: %+v", c)
		} else {
			open++
		}
	}
	if open != 2 {
		t.Fatalf("replies in the list: %d", open)
	}

	// Reopen, and a repeat reopen.
	ub := e.resolvedEventCount(false)
	got = tracker.Comment{} // the resolved fields are omitted when open: decode into a fresh value
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/unresolve", e.chen, nil)).json(t, &got)
	if got.ID != root.ID || got.ResolvedAt != nil || got.ResolvedBy != nil {
		t.Fatalf("reopen: %+v", got)
	}
	e.must(200, e.do("POST", O+"/comments/"+root.ID.String()+"/unresolve", e.chen, nil))
	if e.resolvedEventCount(false) != ub+1 {
		t.Fatal("reopen events")
	}
	e.must(404, e.do("POST", O+"/comments/00000000-0000-7000-8000-000000000000/resolve", e.chen, nil))
}

// A read token cannot resolve or make an issue.
func TestCommentThreads_NeedsWriteScope(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "thread"})
	c := e.threadComment(e.chen, is.Identifier, "x", nil)
	tok, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	e.must(403, e.do("POST", O+"/comments/"+c.ID.String()+"/resolve", tok, nil))
	e.must(403, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", tok, map[string]any{}))
}

func TestCommentThreads_IssueFromComment(t *testing.T) {
	e := newEnv(t)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	src := e.createIssue(e.chen, map[string]any{"title": "source", "projectId": p.ID.String(), "assignee": "chen", "labels": []string{}})
	body := "## Fix the login bug\nSteps: open the page.\n\nSecond paragraph."
	c := e.threadComment(e.claude, src.Identifier, body, nil)

	var is tracker.Issue
	r := e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{}, "Idempotency-Key", "k1")
	e.must(201, r).json(t, &is)
	if is.Title != "Fix the login bug" || is.Parent != nil || is.Team.Key != src.Team.Key || is.Assignee != nil || len(is.Labels) != 0 ||
		is.ProjectID == nil || *is.ProjectID != p.ID || is.Creator == nil || is.Creator.Username != "chen" {
		t.Fatalf("issue: %+v", is)
	}
	for _, want := range []string{"> ## Fix the login bug", "> Steps: open the page.", ">\n> Second paragraph.", "by claude", src.Identifier, "#comment-" + c.ID.String()} {
		if !strings.Contains(is.Description, want) {
			t.Errorf("description lacks %q:\n%s", want, is.Description)
		}
	}
	if is.SourceComment == nil || is.SourceComment.ID != c.ID || is.SourceComment.Issue.Identifier != src.Identifier {
		t.Fatalf("sourceComment: %+v", is.SourceComment)
	}
	// A repeat with the same key replays; the comment is unchanged.
	var again tracker.Issue
	e.must(201, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{}, "Idempotency-Key", "k1")).json(t, &again)
	if again.ID != is.ID {
		t.Fatal("the idempotent repeat made another issue")
	}
	var list struct {
		Items []tracker.Comment `json:"items"`
	}
	e.must(200, e.do("GET", O+"/issues/"+src.Identifier+"/comments", e.chen, nil)).json(t, &list)
	if len(list.Items) != 1 || list.Items[0].Body != body || list.Items[0].EditedAt != nil {
		t.Fatalf("the comment changed: %+v", list.Items)
	}
	// The read of the issue carries the link, and the event holds ids only.
	var got tracker.Issue
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier, e.chen, nil)).json(t, &got)
	if got.SourceComment == nil || got.SourceComment.ID != c.ID {
		t.Fatalf("get: %+v", got.SourceComment)
	}
	var plain tracker.Issue
	e.must(200, e.do("GET", O+"/issues/"+src.Identifier, e.chen, nil)).json(t, &plain)
	if plain.SourceComment != nil {
		t.Fatal("an ordinary issue has a source comment")
	}

	// A sub-issue with overrides.
	var sub tracker.Issue
	e.must(201, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen,
		map[string]any{"asSubIssue": true, "title": "Mine", "description": "own text"})).json(t, &sub)
	if sub.Parent == nil || sub.Parent.Identifier != src.Identifier || sub.Title != "Mine" || sub.Description != "own text" || sub.SourceComment == nil {
		t.Fatalf("sub-issue: %+v", sub)
	}
	e.must(400, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{"title": " "}))

	// Deleting the comment clears the link only.
	e.must(204, e.do("DELETE", O+"/comments/"+c.ID.String(), e.claude, nil))
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier, e.chen, nil)).json(t, &got)
	if got.SourceComment != nil || got.Title != is.Title {
		t.Fatalf("after the comment was deleted: %+v", got)
	}
	e.must(404, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{}))
}

func TestCommentThreads_DocumentCommentIsRefused(t *testing.T) {
	e := newEnv(t)
	var doc tracker.Document
	e.must(201, e.do("POST", O+"/documents", e.chen, map[string]any{"title": "D", "content": "x"})).json(t, &doc)
	var c tracker.Comment
	e.must(201, e.do("POST", O+"/documents/"+doc.ID.String()+"/comments", e.chen, map[string]any{"body": "doc comment"})).json(t, &c)
	e.must(400, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{}))
}

// chen belongs to both orgs with an unpinned token: only the org in the path
// stops him, so another org's comment is 404 on both routes.
func TestCommentThreads_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit"})
	c := e.threadComment(tok, is.Identifier, "secret", nil)
	A := "/api/v1/orgs/acme"
	e.must(404, e.do("POST", A+"/comments/"+c.ID.String()+"/resolve", tok, nil))
	e.must(404, e.do("POST", A+"/comments/"+c.ID.String()+"/issues", tok, map[string]any{}))
	if n := e.countRows(`SELECT count(*) FROM document_comment_threads WHERE resolved_at IS NOT NULL`); n != 0 {
		t.Fatal("a cross-org resolve changed a row")
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE source_comment_id IS NOT NULL`); n != 0 {
		t.Fatal("a cross-org create made an issue")
	}
}

// The resolve event of an issue comment has the scope of its issue's hidden team.
func TestCommentThreads_EventScope(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	id := f.hidden["comment"]
	var base int64
	for _, r := range f.eventRows() {
		base = max(base, r.seq)
	}
	e.must(200, e.do("POST", f.orgPath("/comments/"+id+"/resolve"), e.chen, nil))
	e.must(200, e.do("POST", f.orgPath("/comments/"+id+"/unresolve"), e.chen, nil))
	n := 0
	for _, r := range f.eventRows() {
		if r.seq <= base || r.typ != events.CommentUpdated {
			continue
		}
		n++
		if r.visibleTo(f.orbID) {
			t.Errorf("event %d %s is visible to the restricted member", r.seq, r.typ)
		}
		if !slices.Contains(r.teams, f.hidID) {
			t.Errorf("event %d does not carry the hidden team", r.seq)
		}
	}
	if n < 2 {
		t.Fatalf("events %d", n)
	}
}

// "Nothing notifies" also holds for the issue made from a comment: its
// description names the comment's author, and a mention there would notify a
// HUMAN author who is not the caller (an agent author cannot show this).
func TestCommentThreads_IssueFromCommentNotifiesNobody(t *testing.T) {
	e := newEnv(t)
	dana := e.newHuman("dana", "dana@example.com", "member")
	danaTok, _ := e.newToken(dana.ID, tokenOpts{})
	src := e.createIssue(e.chen, map[string]any{"title": "source"})
	c := e.threadComment(danaTok, src.Identifier, "dana's thoughts", nil)
	ctx := context.Background()
	cons := notify.NewConsumer(e.pool, slog.Default())
	if _, err := cons.RunOnce(ctx); err != nil { // drain the events above
		t.Fatal(err)
	}
	base := e.countRows(`SELECT count(*) FROM notifications`)
	baseEmails := e.countRows(`SELECT count(*) FROM notification_emails`)
	baseDana := e.countRows(`SELECT count(*) FROM notifications WHERE recipient_id = $1`, dana.ID)
	var is tracker.Issue
	e.must(201, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{})).json(t, &is)
	if strings.Contains(is.Description, "@") || !strings.Contains(is.Description, "dana") {
		t.Fatalf("the description names the author with an @ or not at all:\n%s", is.Description)
	}
	res, err := cons.RunOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events == 0 || res.Notifications != 0 || res.Emails != 0 || res.Pushes != 0 || res.Poison != 0 {
		t.Fatalf("the consumer read issue.created and made something: %+v", res)
	}
	if e.countRows(`SELECT count(*) FROM notifications`) != base ||
		e.countRows(`SELECT count(*) FROM notifications WHERE recipient_id = $1`, dana.ID) != baseDana ||
		e.countRows(`SELECT count(*) FROM notification_emails`) != baseEmails {
		t.Fatal("making an issue from a comment notified someone")
	}
}

// A comment near the description limit does not make a confusing 400: the
// quote is clamped.
func TestCommentThreads_LongCommentIsClamped(t *testing.T) {
	e := newEnv(t)
	src := e.createIssue(e.chen, map[string]any{"title": "source"})
	// 50000 one-letter lines: 100000 runes, the comment limit. Quoted ("> a") it is about 200000.
	body := strings.Repeat("a\n", 50_000)
	c := e.threadComment(e.chen, src.Identifier, body, nil)
	var is tracker.Issue
	e.must(201, e.do("POST", O+"/comments/"+c.ID.String()+"/issues", e.chen, map[string]any{})).json(t, &is)
	if strings.Contains(is.Description, "\r") || !strings.HasPrefix(is.Description, "> a\n> a\n") || !strings.Contains(is.Description, "\n> …\n\nFrom [a comment by chen") {
		t.Fatalf("quote: %q", is.Description[:40])
	}
}

// The link back is read-time redacted: a source comment in a team the viewer
// cannot see (the state after its issue moves there) reads as null.
func TestCommentThreads_SourceInHiddenTeamIsNull(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var vis tracker.Issue
	e.must(200, e.do("GET", f.orgPath("/issues/"+f.visible), e.chen, nil)).json(t, &vis)
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET source_comment_id = $2 WHERE org_id = $1 AND id = $3`,
		e.orgID, f.hidden["comment"], vis.ID); err != nil {
		t.Fatal(err)
	}
	var got tracker.Issue
	e.must(200, e.do("GET", f.orgPath("/issues/"+f.visible), e.chen, nil)).json(t, &got)
	if got.SourceComment == nil || got.SourceComment.ID.String() != f.hidden["comment"] {
		t.Fatalf("an admin sees the link: %+v", got.SourceComment)
	}
	body := e.must(200, e.do("GET", f.orgPath("/issues/"+f.visible), f.restricted, nil))
	body.json(t, &got)
	if got.SourceComment != nil || strings.Contains(string(body.body), f.hidden["comment"]) {
		t.Fatalf("the restricted member sees the link: %+v", got.SourceComment)
	}
	var list page[tracker.Issue]
	e.must(200, e.do("GET", f.orgPath("/issues?limit=200"), f.restricted, nil)).json(t, &list)
	for _, it := range list.Items {
		if it.SourceComment != nil {
			t.Fatalf("a list row shows the hidden source: %+v", it)
		}
	}
}
