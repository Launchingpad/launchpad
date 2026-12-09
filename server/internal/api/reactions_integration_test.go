package api

import (
	"context"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/events"
	"devops/internal/notify"
	"devops/internal/tracker"
)

// LAUN-260 (decisions-T48-reactions.md): emoji reactions on an issue, a
// comment and a project update.

const thumbs = "\U0001F44D"

func reactionPath(base string) string { return base + "/reactions" }

func reactionDelPath(base, emoji string) string {
	return base + "/reactions?emoji=" + url.QueryEscape(emoji)
}

func groupOf(gs []tracker.ReactionGroup, emoji string) *tracker.ReactionGroup {
	for i := range gs {
		if gs[i].Emoji == emoji {
			return &gs[i]
		}
	}
	return nil
}

func TestReactions_AddRemoveAndRead(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "react to me"})
	var cm tracker.Comment
	e.must(201, e.do("POST", O+"/issues/"+is.Identifier+"/comments", e.chen, map[string]any{"body": "secret words"})).json(t, &cm)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	var pu tracker.ProjectUpdate
	e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", e.chen, map[string]any{"health": "on_track", "body": "update words"})).json(t, &pu)
	if cm.Reactions == nil || pu.Reactions == nil || len(cm.Reactions) != 0 {
		t.Fatalf("a new comment and update carry an empty reactions list: %+v %+v", cm.Reactions, pu.Reactions)
	}

	targets := map[string]string{
		"issue":   O + "/issues/" + is.Identifier,
		"comment": O + "/comments/" + cm.ID.String(),
		"update":  O + "/projects/" + p.ID.String() + "/updates/" + pu.ID.String(),
	}
	for name, base := range targets {
		t.Run(name, func(t *testing.T) {
			var gs []tracker.ReactionGroup
			e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs})).json(t, &gs)
			if g := groupOf(gs, thumbs); g == nil || g.Count != 1 || len(g.Users) != 1 || g.Users[0].Username != "chen" {
				t.Fatalf("after add: %+v", gs)
			}
			// A repeat changes nothing; another member joins the group; an agent may react.
			before := e.eventCount("reaction.added")
			e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs}))
			if e.eventCount("reaction.added") != before {
				t.Fatal("a repeat emitted an event")
			}
			e.must(200, e.do("POST", reactionPath(base), e.claude, map[string]any{"emoji": thumbs})).json(t, &gs)
			e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": "\U0001F389"})).json(t, &gs)
			if g := groupOf(gs, thumbs); g == nil || g.Count != 2 || g.Users[0].Username != "chen" || g.Users[1].Username != "claude" {
				t.Fatalf("two reactors: %+v", gs)
			}
			if len(gs) != 2 || gs[0].Emoji != thumbs {
				t.Fatalf("groups are in order of first reaction: %+v", gs)
			}
			// Removing is the caller's own reaction only.
			e.must(200, e.do("DELETE", reactionDelPath(base, thumbs), e.claude, nil)).json(t, &gs)
			if g := groupOf(gs, thumbs); g == nil || g.Count != 1 || g.Users[0].Username != "chen" {
				t.Fatalf("after claude removed: %+v", gs)
			}
			rb := e.eventCount("reaction.removed")
			e.must(200, e.do("DELETE", reactionDelPath(base, thumbs), e.claude, nil)) // not there: no-op
			if e.eventCount("reaction.removed") != rb {
				t.Fatal("removing nothing emitted an event")
			}
			e.must(200, e.do("DELETE", reactionDelPath(base, thumbs), e.chen, nil)).json(t, &gs)
			e.must(200, e.do("DELETE", reactionDelPath(base, "\U0001F389"), e.chen, nil)).json(t, &gs)
			if len(gs) != 0 {
				t.Fatalf("all removed: %+v", gs)
			}
		})
	}

	// Reads carry the groups.
	for _, base := range targets {
		e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs}))
	}
	var got tracker.Issue
	e.must(200, e.do("GET", targets["issue"]+"?include=comments", e.chen, nil)).json(t, &got)
	if g := groupOf(got.Reactions, thumbs); g == nil || g.Count != 1 {
		t.Fatalf("issue read: %+v", got.Reactions)
	}
	if len(got.Comments) != 1 || groupOf(got.Comments[0].Reactions, thumbs) == nil {
		t.Fatalf("include=comments: %+v", got.Comments)
	}
	var cms []tracker.Comment
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier+"/comments", e.chen, nil)).json(t, &struct {
		Items *[]tracker.Comment `json:"items"`
	}{&cms})
	if len(cms) != 1 || groupOf(cms[0].Reactions, thumbs) == nil {
		t.Fatalf("comment list: %+v", cms)
	}
	var pg page[tracker.ProjectUpdate]
	e.must(200, e.do("GET", O+"/projects/"+p.ID.String()+"/updates", e.chen, nil)).json(t, &pg)
	if len(pg.Items) != 1 || groupOf(pg.Items[0].Reactions, thumbs) == nil {
		t.Fatalf("update list: %+v", pg.Items)
	}
	var one tracker.ProjectUpdate
	e.must(200, e.do("GET", targets["update"], e.chen, nil)).json(t, &one)
	if groupOf(one.Reactions, thumbs) == nil {
		t.Fatalf("update get: %+v", one.Reactions)
	}

	// The event holds ids and the emoji, never text.
	if n := e.countRows(`SELECT count(*) FROM events WHERE type LIKE 'reaction.%' AND (payload::text LIKE '%words%' OR payload::text LIKE '%react to me%')`); n != 0 {
		t.Fatal("text leaked into a reaction event")
	}
	var payload string
	if err := e.pool.QueryRow(context.Background(),
		`SELECT payload::text FROM events WHERE type = 'reaction.added' AND entity_type = 'reaction' ORDER BY seq DESC LIMIT 1`).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"emoji"`, `"targetType"`, `"targetId"`, `"id"`} {
		if !strings.Contains(payload, want) {
			t.Fatalf("payload %s lacks %s", payload, want)
		}
	}
}

func TestReactions_Validation(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	base := O + "/issues/" + is.Identifier
	for name, emoji := range map[string]string{
		"empty": "", "text": "hi", "two emoji": thumbs + thumbs, "too long": strings.Repeat("\U0001F44D‍", 10) + "\U0001F44D",
		"control": thumbs + "\u0007", "symbol": "⌘",
	} {
		t.Run(name, func(t *testing.T) {
			expectCode(t, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": emoji}), 400, "validation_failed")
			expectCode(t, e.do("DELETE", reactionDelPath(base, emoji), e.chen, nil), 400, "validation_failed")
		})
	}
	expectCode(t, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs, "nope": 1}), 400, "bad_request")
	// Sequences the T41 rule accepts: a skin tone, a ZWJ sequence, a flag.
	for _, ok := range []string{"\U0001F44D\U0001F3FD", "\U0001F469‍\U0001F4BB", "\U0001F1EC\U0001F1E7"} {
		e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": ok}))
	}
	// A read-only token cannot react.
	n, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	expectCode(t, e.do("POST", reactionPath(base), n, map[string]any{"emoji": thumbs}), 403, "insufficient_scope")
	// A target that is not there.
	expectCode(t, e.do("POST", reactionPath(O+"/issues/ORB-999"), e.chen, map[string]any{"emoji": thumbs}), 404, "not_found")
	expectCode(t, e.do("POST", reactionPath(O+"/comments/"+uuid.NewString()), e.chen, map[string]any{"emoji": thumbs}), 404, "not_found")
}

func TestReactions_EmojiCap(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	base := O + "/issues/" + is.Identifier
	for i := 0; i < maxReactionEmojiForTest; i++ {
		e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": string(rune(0x1F600 + i))}))
	}
	expectCode(t, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": string(rune(0x1F600 + maxReactionEmojiForTest))}), 400, "validation_failed")
	// An emoji already there still takes another member.
	e.must(200, e.do("POST", reactionPath(base), e.claude, map[string]any{"emoji": string(rune(0x1F600))}))
	if n := e.countRows(`SELECT count(DISTINCT emoji) FROM reactions`); n != maxReactionEmojiForTest {
		t.Fatalf("distinct emoji %d", n)
	}
}

const maxReactionEmojiForTest = 20

// Two adds of different new emoji at 19 cannot both pass the cap of 20 (the
// target lock of decisions-T48 #4).
func TestReactions_EmojiCapUnderConcurrency(t *testing.T) {
	e := newEnv(t)
	for round := 0; round < 5; round++ {
		is := e.createIssue(e.chen, map[string]any{"title": "race"})
		base := O + "/issues/" + is.Identifier
		for i := 0; i < maxReactionEmojiForTest-1; i++ {
			e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": string(rune(0x1F600 + i))}))
		}
		var wg sync.WaitGroup
		codes := make([]int, 2)
		for i, tok := range []string{e.chen, e.claude} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				codes[i] = e.do("POST", reactionPath(base), tok, map[string]any{"emoji": string(rune(0x1F640 + i))}).status
			}()
		}
		wg.Wait()
		slices.Sort(codes)
		if codes[0] != 200 || codes[1] != 400 {
			t.Fatalf("round %d: statuses %v, want one 200 and one 400", round, codes)
		}
		if n := e.countRows(`SELECT count(DISTINCT emoji) FROM reactions WHERE issue_id = $1`, is.ID); n != maxReactionEmojiForTest {
			t.Fatalf("round %d: %d distinct emoji", round, n)
		}
	}
}

// The text, default and emoji forms of one symbol are one reaction.
func TestReactions_VariationSelectorsAreOneReaction(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	base := O + "/issues/" + is.Identifier
	var gs []tracker.ReactionGroup
	for i, form := range []string{"\u2764", "\u2764\uFE0F", "\u2764\uFE0E"} {
		tok := []string{e.chen, e.claude, e.chen}[i]
		e.must(200, e.do("POST", reactionPath(base), tok, map[string]any{"emoji": form})).json(t, &gs)
	}
	if len(gs) != 1 || gs[0].Emoji != "\u2764" || gs[0].Count != 2 {
		t.Fatalf("groups %+v", gs)
	}
	e.must(200, e.do("DELETE", reactionDelPath(base, "\u2764\uFE0F"), e.chen, nil)).json(t, &gs)
	if len(gs) != 1 || gs[0].Count != 1 || gs[0].Users[0].Username != "claude" {
		t.Fatalf("after remove %+v", gs)
	}
}

// A restricted member reads a visible target's reactions, also those of a
// member of a team they cannot see: users are org-wide (decisions-T48 #8).
func TestReactions_RestrictedMemberSeesHiddenTeamReactor(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	e.must(200, e.do("POST", f.orgPath("/issues/"+f.visible+"/reactions"), e.chen, map[string]any{"emoji": thumbs}))
	var got tracker.Issue
	e.must(200, e.do("GET", f.orgPath("/issues/"+f.visible), f.restricted, nil)).json(t, &got)
	g := groupOf(got.Reactions, thumbs)
	if g == nil || g.Count != 1 || g.Users[0].Username != "chen" {
		t.Fatalf("the restricted member reads %+v", got.Reactions)
	}
	// The member who sees only ORB reacts to the visible issue too.
	var gs []tracker.ReactionGroup
	e.must(200, e.do("POST", f.orgPath("/issues/"+f.visible+"/reactions"), f.restricted, map[string]any{"emoji": thumbs})).json(t, &gs)
	if g := groupOf(gs, thumbs); g == nil || g.Count != 2 {
		t.Fatalf("after the restricted member reacted: %+v", gs)
	}
}

func TestReactions_Idempotency(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	base := O + "/issues/" + is.Identifier
	e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs}, "Idempotency-Key", "r1"))
	e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs}, "Idempotency-Key", "r1"))
	if n := e.countRows(`SELECT count(*) FROM reactions`); n != 1 {
		t.Fatalf("rows %d", n)
	}
	if n := e.eventCount("reaction.added"); n != 1 {
		t.Fatalf("events %d", n)
	}
}

func TestReactions_CrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit secret"})
	var cm tracker.Comment
	e.must(201, e.do("POST", O+"/issues/"+is.Identifier+"/comments", tok, map[string]any{"body": "c"})).json(t, &cm)
	p := e.createProject(tok, map[string]any{"name": "orbit"})
	var pu tracker.ProjectUpdate
	e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", tok, map[string]any{"health": "on_track"})).json(t, &pu)

	A := "/api/v1/orgs/acme"
	var ap tracker.Project
	e.must(201, e.do("POST", A+"/projects", tok, map[string]any{"name": "acme"})).json(t, &ap)
	for _, base := range []string{
		A + "/issues/" + is.ID.String(),
		A + "/comments/" + cm.ID.String(),
		A + "/projects/" + p.ID.String() + "/updates/" + pu.ID.String(),
		A + "/projects/" + ap.ID.String() + "/updates/" + pu.ID.String(), // an update of another org under an own project
	} {
		expectCode(t, e.do("POST", reactionPath(base), tok, map[string]any{"emoji": thumbs}), 404, "not_found")
		expectCode(t, e.do("DELETE", reactionDelPath(base, thumbs), tok, nil), 404, "not_found")
	}
	if n := e.countRows(`SELECT count(*) FROM reactions`); n != 0 {
		t.Fatalf("a cross-org reaction was stored: %d", n)
	}
	// The row-level backstop: the composite FK refuses a target of another org.
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO reactions (org_id, user_id, emoji, issue_id) VALUES ($1, $2, $3, $4)`, acmeID, chen.ID, thumbs, is.ID); err == nil {
		t.Fatal("the database accepted a reaction on another org's issue")
	}
}

func TestReactions_Cascade(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "x"})
	var cm tracker.Comment
	e.must(201, e.do("POST", O+"/issues/"+is.Identifier+"/comments", e.chen, map[string]any{"body": "c"})).json(t, &cm)
	p := e.createProject(e.chen, map[string]any{"name": "P"})
	var pu tracker.ProjectUpdate
	e.must(201, e.do("POST", O+"/projects/"+p.ID.String()+"/updates", e.chen, map[string]any{"health": "on_track"})).json(t, &pu)
	for _, base := range []string{O + "/issues/" + is.Identifier, O + "/comments/" + cm.ID.String(), O + "/projects/" + p.ID.String() + "/updates/" + pu.ID.String()} {
		e.must(200, e.do("POST", reactionPath(base), e.chen, map[string]any{"emoji": thumbs}))
	}
	if n := e.countRows(`SELECT count(*) FROM reactions`); n != 3 {
		t.Fatalf("rows %d", n)
	}
	e.must(204, e.do("DELETE", O+"/comments/"+cm.ID.String(), e.chen, nil))
	e.must(204, e.do("DELETE", O+"/projects/"+p.ID.String(), e.chen, nil))
	e.must(204, e.do("DELETE", O+"/issues/"+is.Identifier, e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM reactions`); n != 0 {
		t.Fatalf("reactions outlived their targets: %d", n)
	}
}

// No reaction makes a notification, an email or a push row, also on the
// author's own issue (decisions-T48 #10).
func TestReactions_NoNotification(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.claude, map[string]any{"title": "agent work", "assignee": "chen"})
	var cm tracker.Comment
	e.must(201, e.do("POST", O+"/issues/"+is.Identifier+"/comments", e.claude, map[string]any{"body": "c"})).json(t, &cm)
	ctx := context.Background()
	c := notify.NewConsumer(e.pool, slog.Default())
	if _, err := c.RunOnce(ctx); err != nil { // drain the events above
		t.Fatal(err)
	}
	base := e.countRows(`SELECT count(*) FROM notifications`)
	outbox := e.countRows(`SELECT count(*) FROM notification_emails`)
	e.must(200, e.do("POST", reactionPath(O+"/issues/"+is.Identifier), e.chen, map[string]any{"emoji": thumbs}))
	e.must(200, e.do("POST", reactionPath(O+"/comments/"+cm.ID.String()), e.chen, map[string]any{"emoji": thumbs}))
	e.must(200, e.do("POST", reactionPath(O+"/issues/"+is.Identifier), e.claude, map[string]any{"emoji": thumbs}))
	e.must(200, e.do("DELETE", reactionDelPath(O+"/issues/"+is.Identifier, thumbs), e.chen, nil))
	res, err := c.RunOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if res.Events != 4 || res.Notifications != 0 || res.Emails != 0 || res.Pushes != 0 || res.Poison != 0 {
		t.Fatalf("the consumer read the reaction events and made something: %+v", res)
	}
	if e.countRows(`SELECT count(*) FROM notifications`) != base || e.countRows(`SELECT count(*) FROM notification_emails`) != outbox {
		t.Fatal("a reaction made a notification or an email")
	}
}

// A reaction event has the scope of its target: the hidden team's issue and
// comment are team HID, the project update follows its project.
func TestReactions_EventScope(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hid := f.hidden
	for _, c := range []struct{ path string }{
		{"/issues/" + hid["issue"]},
		{"/comments/" + hid["comment"]},
		{"/comments/" + hid["docComment"]},
		{"/projects/" + hid["project"] + "/updates/" + hid["update"]},
	} {
		e.must(200, e.do("POST", f.orgPath(c.path+"/reactions"), e.chen, map[string]any{"emoji": thumbs}))
		e.must(200, e.do("DELETE", f.orgPath(c.path+"/reactions?emoji="+url.QueryEscape(thumbs)), e.chen, nil))
	}
	seen := map[string]int{}
	for _, r := range f.eventRows() {
		if r.typ != events.ReactionAdded && r.typ != events.ReactionRemoved {
			continue
		}
		seen[r.typ]++
		if r.scope != events.ScopeKindAny || !slices.Contains(r.teams, f.hidID) {
			t.Errorf("event %d %s has scope %s %v, want any with the hidden team", r.seq, r.typ, r.scope, r.teams)
		}
		if r.visibleTo(f.orbID) {
			t.Errorf("event %d %s is visible to the restricted member", r.seq, r.typ)
		}
	}
	if seen[events.ReactionAdded] != 4 || seen[events.ReactionRemoved] != 4 {
		t.Fatalf("events %v", seen)
	}
	for _, read := range []func(string) []int64{f.feedSeqs, f.streamSeqs} {
		for _, s := range read(f.restricted) {
			var typ string
			if err := e.pool.QueryRow(context.Background(), `SELECT type FROM events WHERE org_id = $1 AND seq = $2`, e.orgID, s).Scan(&typ); err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(typ, "reaction.") {
				t.Fatalf("the restricted member read %s", typ)
			}
		}
	}
}
