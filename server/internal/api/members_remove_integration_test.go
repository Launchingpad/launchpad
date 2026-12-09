package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/httpx"
	"devops/internal/tracker"
)

// DELETE /orgs/{org}/users/{user} (docs/internal/decisions-T54-remove-member.md).

const usersPath = "/api/v1/orgs/orbit/users"

// TestRemoveMember_LastOrg: a human with rows in many tables, in one org, is
// removed; the account, tokens and per-member rows go, the work stays with a
// null author, and the email is free again.
func TestRemoveMember_LastOrg(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	dana := e.newHuman("dana", "dana@example.com", "member")
	tok, tokID := e.newToken(dana.ID, tokenOpts{pin: &e.orgID, scopes: []string{"read", "write"}})

	made := e.createIssue(tok, map[string]any{"title": "made by dana"})
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/issues/"+made.Identifier+"/comments", tok, map[string]any{"body": "dana comment"}))
	var proj tracker.Project
	e.must(201, e.do("POST", O+"/projects", e.chen, map[string]any{"name": "Led", "teams": []string{"ORB"}})).json(t, &proj)
	var doc tracker.Document
	e.must(201, e.do("POST", O+"/documents", tok, map[string]any{"title": "dana doc", "projectId": proj.ID})).json(t, &doc)
	assigned := e.createIssue(e.chen, map[string]any{"title": "for dana", "assignee": "dana"})
	mustExec(t, e, `UPDATE projects SET lead_id = $1 WHERE id = $2`, dana.ID, proj.ID)
	mustExec(t, e, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'subscribed', 'manual')`, e.orgID, assigned.ID, dana.ID)
	mustExec(t, e, `INSERT INTO notifications (org_id, recipient_id, actor_id, issue_id, kind, dedupe_key, inbox) VALUES ($1, $2, $3, $4, 'comment', 't54', true)`, e.orgID, e.user("chen").ID, dana.ID, assigned.ID)
	mustExec(t, e, `INSERT INTO issue_activity (org_id, issue_id, actor_id, kind) VALUES ($1, $2, $3, 'title')`, e.orgID, made.ID, dana.ID)
	mustExec(t, e, `INSERT INTO project_updates (org_id, project_id, author_id, health, body) VALUES ($1, $2, $3, 'on_track', 'x')`, e.orgID, proj.ID, dana.ID)
	eventsBefore := e.countRows(`SELECT count(*) FROM events`)

	// A member with write scope cannot remove; an agent token neither.
	e.must(403, e.do("DELETE", usersPath+"/dana", e.claude, nil))
	e.must(403, e.do("DELETE", usersPath+"/chen", tok, nil))
	r := e.must(204, e.do("DELETE", usersPath+"/"+dana.ID.String(), e.chen, nil))
	if len(r.body) != 0 {
		t.Fatalf("body %q", r.body)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "audit: member removed") || !strings.Contains(logs, dana.ID.String()) {
		t.Fatalf("audit line missing:\n%s", logs)
	}
	if strings.Contains(logs, tok) || strings.Contains(logs, "dana@example.com") {
		t.Fatal("a secret or an email is in the server log")
	}
	for _, q := range []string{
		`SELECT count(*) FROM users WHERE id = $1`,
		`SELECT count(*) FROM org_members WHERE user_id = $1`,
		`SELECT count(*) FROM api_tokens WHERE user_id = $1`,
		`SELECT count(*) FROM issue_subscriptions WHERE user_id = $1`,
	} {
		if n := e.countRows(q, dana.ID); n != 0 {
			t.Fatalf("%s: %d rows left", q, n)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM api_tokens WHERE id = $1`, tokID); n != 0 {
		t.Fatal("the token row is left")
	}
	e.must(401, e.do("GET", "/api/v1/me", tok, nil))
	if got := e.issueFull(made.Identifier); got.Creator != nil {
		t.Fatalf("creator = %+v, want null", got.Creator)
	}
	if got := e.issueFull(assigned.Identifier); got.Assignee != nil {
		t.Fatalf("assignee = %+v, want null", got.Assignee)
	}
	if n := e.countRows(`SELECT count(*) FROM comments WHERE author_id IS NULL AND body = 'dana comment'`); n != 1 {
		t.Fatalf("comment rows with a null author: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM documents WHERE id = $1 AND creator_id IS NULL`, doc.ID); n != 1 {
		t.Fatal("document lost or still has a creator")
	}
	if n := e.countRows(`SELECT count(*) FROM projects WHERE id = $1 AND lead_id IS NULL`, proj.ID); n != 1 {
		t.Fatal("project lead not null")
	}
	if n := e.countRows(`SELECT count(*) FROM project_updates WHERE author_id IS NULL`); n != 1 {
		t.Fatal("project update lost or still has an author")
	}
	if n := e.countRows(`SELECT count(*) FROM notifications WHERE dedupe_key = 't54' AND actor_id IS NULL`); n != 1 {
		t.Fatalf("notification rows with a null actor: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE actor_id = $1`, dana.ID); n != 0 {
		t.Fatalf("events still name the removed user: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM events`); n != eventsBefore {
		t.Fatalf("events %d -> %d: the removal emits none", eventsBefore, n)
	}
	// A repeat is 404; the email and username are free.
	e.must(404, e.do("DELETE", usersPath+"/dana", e.chen, nil))
	e.newHuman("dana", "dana@example.com", "member")
}

// TestRemoveMember_OtherOrg: a person in two orgs loses only this membership.
// The account stays; their orbit work is nulled, their acme work is not, only
// their orbit token is revoked.
func TestRemoveMember_OtherOrg(t *testing.T) {
	e := newEnv(t)
	dana := e.newHuman("dana", "dana@example.com", "member")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, dana.ID, "member")
	orbitTok, orbitID := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	acmeTok, acmeID := e.newToken(dana.ID, tokenOpts{pin: &acme})
	unpinned, unpinnedID := e.newToken(dana.ID, tokenOpts{})
	_, _, _ = orbitTok, acmeTok, unpinned

	made := e.createIssue(orbitTok, map[string]any{"title": "orbit work"})
	var acmeIssue tracker.Issue
	e.must(201, e.do("POST", "/api/v1/orgs/acme/issues", acmeTok, map[string]any{"title": "acme work", "team": "ACM"})).json(t, &acmeIssue)

	e.must(204, e.do("DELETE", usersPath+"/dana", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM users WHERE id = $1`, dana.ID); n != 1 {
		t.Fatal("the account was deleted")
	}
	if n := e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id = $2`, dana.ID, e.orgID); n != 0 {
		t.Fatal("still a member of orbit")
	}
	if n := e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id = $2`, dana.ID, acme); n != 1 {
		t.Fatal("the acme membership went")
	}
	revoked := func(id uuid.UUID) bool {
		return e.countRows(`SELECT count(*) FROM api_tokens WHERE id = $1 AND revoked_at IS NOT NULL`, id) == 1
	}
	if !revoked(orbitID) || revoked(acmeID) || revoked(unpinnedID) {
		t.Fatalf("token revoke: orbit=%v acme=%v unpinned=%v", revoked(orbitID), revoked(acmeID), revoked(unpinnedID))
	}
	e.must(401, e.do("GET", usersPath, orbitTok, nil))
	e.must(200, e.do("GET", "/api/v1/orgs/acme/users", acmeTok, nil))
	if got := e.issueFull(made.Identifier); got.Creator != nil {
		t.Fatalf("orbit creator = %+v, want null", got.Creator)
	}
	if n := e.countRows(`SELECT count(*) FROM issues WHERE id = $1 AND creator_id = $2`, acmeIssue.ID, dana.ID); n != 1 {
		t.Fatal("the acme issue lost its creator")
	}
}

// TestRemoveMember_Refusals: 404 for an agent, an unknown name and another
// org's user; 409 for the caller, a platform admin and the last admin.
func TestRemoveMember_Refusals(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acme := e.newOrg("acme", "ACM")
	stranger := e.newUser("stranger")
	e.addMember(acme, stranger.ID, "member")
	users := e.countRows(`SELECT count(*) FROM users`)

	e.must(404, e.do("DELETE", usersPath+"/claude", e.chen, nil)).errCode(t) // an agent
	e.must(404, e.do("DELETE", usersPath+"/nobody", e.chen, nil))
	e.must(404, e.do("DELETE", usersPath+"/stranger", e.chen, nil))
	e.must(404, e.do("DELETE", usersPath+"/"+stranger.ID.String(), e.chen, nil))
	e.must(409, e.do("DELETE", usersPath+"/chen", e.chen, nil)) // itself

	pa := e.newHuman("pa", "pa@example.com", "admin")
	mustExec(t, e, `UPDATE users SET is_platform_admin = true WHERE id = $1`, pa.ID)
	e.must(409, e.do("DELETE", usersPath+"/pa", e.chen, nil))

	// The caller is checked again under the lock: a caller that is no longer
	// a member is 404, one that is no longer an admin is 403. (The last-admin
	// guard is defence in depth: the caller is an admin and is not the target.)
	mustExec(t, e, `UPDATE org_members SET role = 'member' WHERE org_id = $1 AND user_id = $2`, e.orgID, pa.ID)
	svc := tracker.New(e.pool)
	org := &auth.Org{ID: e.orgID, Slug: "orbit"}
	status := func(actor uuid.UUID) int {
		_, err := svc.RemoveMember(context.Background(), org, actor, "pat", chen.ID.String())
		var he *httpx.Error
		if !errors.As(err, &he) {
			t.Fatalf("err = %v", err)
		}
		return he.Status
	}
	if got := status(uuid.New()); got != http.StatusNotFound {
		t.Fatalf("non-member caller: %d", got)
	}
	if got := status(pa.ID); got != http.StatusForbidden {
		t.Fatalf("member-role caller: %d", got)
	}
	if n := e.countRows(`SELECT count(*) FROM users`); n != users+1 {
		t.Fatalf("users %d -> %d after refused removals", users, n)
	}
	// Two admins: one may remove the other.
	other := e.newHuman("second", "second@example.com", "admin")
	e.must(204, e.do("DELETE", usersPath+"/"+other.ID.String(), e.chen, nil))
}

// TestRemoveMember_UnpinnedTokenAndLog: after the removal an unpinned token of
// the user gets 404 on the removed org, and the audit line holds no email.
func TestRemoveMember_UnpinnedTokenAndLog(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	dana := e.newHuman("dana", "dana-private@example.com", "member")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, dana.ID, "member")
	unpinned, _ := e.newToken(dana.ID, tokenOpts{})
	e.must(200, e.do("GET", usersPath, unpinned, nil))
	e.must(204, e.do("DELETE", usersPath+"/dana", e.chen, nil))
	e.must(404, e.do("GET", usersPath, unpinned, nil))
	e.must(200, e.do("GET", "/api/v1/orgs/acme/users", unpinned, nil))
	logs := e.logs.String()
	if !strings.Contains(logs, "audit: member removed") || strings.Contains(logs, "dana-private@example.com") {
		t.Fatalf("audit line missing or holds the email:\n%s", logs)
	}
}

// TestRemoveMember_TwoOrgsSerialise: two removals of one user from two orgs,
// run in two transactions that overlap, never leave a ghost account (a user
// with no membership). The first holds its locks while the second starts.
func TestRemoveMember_TwoOrgsSerialise(t *testing.T) {
	e := newEnv(t)
	dana := e.newHuman("dana", "dana@example.com", "member")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, dana.ID, "member")
	adminAcme := e.newUser("acme-admin")
	e.addMember(acme, adminAcme.ID, "admin")
	svc := tracker.New(e.pool)
	ctx := context.Background()
	errs := make(chan error, 2)
	// Take the row lock the removal takes, in a transaction of our own, so
	// that both removals queue behind it and then run together.
	tx, err := e.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, dana.ID); err != nil {
		t.Fatal(err)
	}
	go func() {
		_, err := svc.RemoveMember(ctx, &auth.Org{ID: e.orgID, Slug: "orbit"}, e.user("chen").ID, "pat", "dana")
		errs <- err
	}()
	go func() {
		_, err := svc.RemoveMember(ctx, &auth.Org{ID: acme, Slug: "acme"}, adminAcme.ID, "pat", "dana")
		errs <- err
	}()
	time.Sleep(300 * time.Millisecond)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM users WHERE id = $1`, dana.ID); n != 0 {
		t.Fatalf("ghost account: the user row is left with %d memberships",
			e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1`, dana.ID))
	}
}
