package api

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/tracker"
)

// asSessionFor inserts an unpinned web session for a user (as a login does,
// with the scopes of an org admin or a member) and returns its secret as a
// cookie session.
func (e *env) asSessionFor(userID uuid.UUID) (string, uuid.UUID) {
	e.t.Helper()
	nt, err := auth.GenerateToken()
	if err != nil {
		e.t.Fatal(err)
	}
	exp := time.Now().Add(time.Hour)
	row, err := e.q.InsertAPIToken(context.Background(), dbq.InsertAPITokenParams{
		UserID: userID, Kind: auth.KindSession, Name: "web session", TokenHash: nt.Hash, Prefix: nt.Prefix,
		Scopes: []string{"read", "write", "admin"}, CreatedBy: &userID, ExpiresAt: &exp,
	})
	if err != nil {
		e.t.Fatal(err)
	}
	return e.asSession(nt.Plaintext), row.ID
}

// POST /orgs/{org}/leave (docs/internal/decisions-T88-profile-email-leave.md #15 to #20).

const leavePath = "/api/v1/orgs/orbit/leave"

// TestLeave_Member: a member of two orgs leaves one. The membership and its rows
// go, the org tokens end, the work stays with a null author, the account and the
// other org stay, no event is emitted.
func TestLeave_Member(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	dana := e.newHuman("dana", "dana@example.com", "member")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, dana.ID, "member")
	sess, _ := e.loginAs("dana@example.com")
	orbitPAT, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	acmePAT, _ := e.newToken(dana.ID, tokenOpts{pin: &acme})

	made := e.createIssue(sess, map[string]any{"title": "made by dana"})
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/issues/"+made.Identifier+"/comments", sess, map[string]any{"body": "dana comment"}))
	var acmeIssue tracker.Issue
	e.must(201, e.do("POST", "/api/v1/orgs/acme/issues", acmePAT, map[string]any{"title": "acme work", "team": "ACM"})).json(t, &acmeIssue)
	mustExec(t, e, `INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason) VALUES ($1, $2, $3, 'subscribed', 'manual')`, e.orgID, made.ID, dana.ID)
	eventsBefore := e.countRows(`SELECT count(*) FROM events`)

	r := e.must(204, e.do("POST", leavePath, sess, nil))
	if len(r.body) != 0 {
		t.Fatalf("body %q", r.body)
	}
	if n := e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id = $2`, dana.ID, e.orgID); n != 0 {
		t.Fatal("the membership is left")
	}
	if n := e.countRows(`SELECT count(*) FROM issue_subscriptions WHERE user_id = $1`, dana.ID); n != 0 {
		t.Fatal("the subscription is left")
	}
	if n := e.countRows(`SELECT count(*) FROM users WHERE id = $1`, dana.ID); n != 1 {
		t.Fatal("the account went")
	}
	if n := e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id = $2`, dana.ID, acme); n != 1 {
		t.Fatal("the other org's membership went")
	}
	e.must(401, e.do("GET", "/api/v1/orgs/orbit/issues", orbitPAT, nil)) // the org token is revoked
	e.must(200, e.do("GET", "/api/v1/orgs/acme/issues", acmePAT, nil))
	e.must(404, e.do("GET", "/api/v1/orgs/orbit/issues", sess, nil)) // the session grants nothing here
	e.must(200, e.do("GET", "/api/v1/me", sess, nil))                // and stays valid
	if got := e.issueFull(made.Identifier); got.Creator != nil {
		t.Fatalf("creator = %+v, want null", got.Creator)
	}
	if n := e.countRows(`SELECT count(*) FROM comments WHERE author_id IS NULL AND body = 'dana comment'`); n != 1 {
		t.Fatal("the comment is lost or has an author")
	}
	if n := e.countRows(`SELECT count(*) FROM events`); n != eventsBefore {
		t.Fatalf("events %d -> %d: leaving emits none", eventsBefore, n)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "audit: org left") || strings.Contains(logs, "dana@example.com") {
		t.Fatalf("audit line missing, or an email is in the log:\n%s", logs)
	}
	if n := e.countRows(`SELECT count(*) FROM audit_log WHERE org_id = $1 AND action = 'member.left' AND detail IS NULL AND actor_id = $2 AND subject_id = $2`, e.orgID, dana.ID); n != 1 {
		t.Fatalf("member.left audit rows = %d, want 1", n)
	}
	// A repeat is 404; an org the caller is not in is 404.
	e.must(404, e.do("POST", leavePath, sess, nil))
	e.must(404, e.do("POST", "/api/v1/orgs/nosuch/leave", sess, nil))
}

// TestLeave_Refusals: last admin, only org, last platform admin (409); a PAT and
// an agent (403); cross-org (404).
func TestLeave_Refusals(t *testing.T) {
	e := newEnv(t)
	acme := e.newOrg("acme", "ACM")

	// An admin who is the last admin of orbit, with another org: 409.
	chen := e.user("chen")
	e.addMember(acme, chen.ID, "member")
	chenSess, _ := e.asSessionFor(chen.ID)
	e.must(409, e.do("POST", leavePath, chenSess, nil))
	// With a second admin, the first may leave.
	erin := e.newHuman("erin", "erin@example.com", "admin")
	_ = erin
	e.must(204, e.do("POST", leavePath, chenSess, nil))

	// A person whose only org it is: 409, nothing deleted.
	dana := e.newHuman("dana", "dana@example.com", "member")
	danaSess, _ := e.asSessionFor(dana.ID)
	e.must(409, e.do("POST", leavePath, danaSess, nil))
	if e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1`, dana.ID) != 1 {
		t.Fatal("the only membership went")
	}

	// A PAT (even admin scope) and an agent are 403.
	pat, _ := e.newToken(dana.ID, tokenOpts{})
	e.must(403, e.do("POST", leavePath, pat, nil))
	e.must(403, e.do("POST", leavePath, e.claude, nil))
	e.must(401, e.do("POST", leavePath, "", nil))

	// A person of another org only: orbit is 404.
	gus := e.newUser("gus")
	e.addMember(acme, gus.ID, "member")
	gusSess, _ := e.asSessionFor(gus.ID)
	e.must(404, e.do("POST", leavePath, gusSess, nil))
	if e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1`, gus.ID) != 1 {
		t.Fatal("another org's membership changed")
	}
}

// TestLeave_PlatformAdmin: the last active platform admin is refused; with another
// one (made here, so the test does not rely on the fixture) the person may leave.
func TestLeave_PlatformAdmin(t *testing.T) {
	e := newEnv(t)
	acme := e.newOrg("acme", "ACM")
	mustExec(t, e, `UPDATE users SET is_platform_admin = false`)
	pa := e.newHuman("paula", "paula@example.com", "member")
	e.addMember(acme, pa.ID, "member")
	mustExec(t, e, `UPDATE users SET is_platform_admin = true WHERE id = $1`, pa.ID)
	sess, _ := e.asSessionFor(pa.ID)
	if n := e.countRows(`SELECT count(*) FROM users WHERE is_platform_admin AND NOT is_agent AND deactivated_at IS NULL`); n != 1 {
		t.Fatalf("active platform admins = %d, want 1", n)
	}
	e.must(409, e.do("POST", leavePath, sess, nil))
	other := e.newHuman("otto", "otto@example.com", "member")
	mustExec(t, e, `UPDATE users SET is_platform_admin = true WHERE id = $1`, other.ID)
	e.must(204, e.do("POST", leavePath, sess, nil))
	if e.countRows(`SELECT count(*) FROM users WHERE id = $1 AND is_platform_admin`, pa.ID) != 1 {
		t.Fatal("the platform admin role or account went")
	}
}

// TestLeave_NoticeAndOnlyOrgText: a fixed-text notice goes to the member's address
// after leaving (and not on a refusal); the only-org refusal says to ask an admin.
func TestLeave_NoticeAndOnlyOrgText(t *testing.T) {
	e := newEnv(t)
	acme := e.newOrg("acme", "ACM")
	dana := e.newHuman("dana", "dana@example.com", "member")
	danaSess, _ := e.asSessionFor(dana.ID)
	r := e.must(409, e.do("POST", leavePath, danaSess, nil))
	if !strings.Contains(string(r.body), "ask an admin to remove you") {
		t.Fatalf("only-org text: %s", r.body)
	}
	if len(e.ecMailsTo("dana@example.com")) != 0 {
		t.Fatal("a refusal sent a notice")
	}
	e.addMember(acme, dana.ID, "member")
	e.must(204, e.do("POST", leavePath, danaSess, nil))
	ms := e.ecMailsTo("dana@example.com")
	if len(ms) != 1 || !strings.Contains(ms[0].text, "orbit") || strings.Contains(ms[0].text, "dana") {
		t.Fatalf("notice = %+v", ms)
	}
}
