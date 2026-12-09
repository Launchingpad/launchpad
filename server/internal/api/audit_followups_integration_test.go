package api

import (
	"context"
	"encoding/csv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/audit"
)

// LAUN-373 (docs/internal/decisions-T126-audit-followups.md).

func (e *env) auditCount(action string) int {
	e.t.Helper()
	return e.countRows(`SELECT count(*) FROM audit_log WHERE action = '` + action + `'`)
}

// The actions moved into their transactions (decisions-T126 #1) do not happen
// when the row cannot be written.
func TestAudit_MovedActionsAreAtomic(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.setSignupMode("approval")
	e.ask("u@example.com", "uu") // an unconfirmed request to purge
	e.newHuman("dana", "dana@example.com", "member")
	e.newHuman("pat", "pat@example.com", "member")
	other, _ := e.nativeLogin(chenEmail)
	_ = other
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot1", "name": "Bot"}))
	chen := e.user("chen")
	if _, err := e.pool.Exec(ctx, `UPDATE users SET is_platform_admin = true WHERE id = $1`, chen.ID); err != nil {
		t.Fatal(err)
	}
	admin, _ := e.newToken(chen.ID, tokenOpts{})
	if _, err := e.pool.Exec(ctx, `ALTER TABLE audit_log ADD CONSTRAINT audit_refuse CHECK (action = 'x.y') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	e.must(500, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot2", "name": "Bot"}))
	if n := e.countRows(`SELECT count(*) FROM users WHERE username = 'bot2'`); n != 0 {
		t.Error("an agent was made without its audit row")
	}
	e.must(500, e.do("DELETE", "/api/v1/orgs/orbit/agents/bot1", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM users WHERE username = 'bot1'`); n != 1 {
		t.Error("an agent was deleted without its audit row")
	}
	e.must(500, e.do("POST", "/api/v1/orgs/orbit/invites", e.chen, map[string]any{"email": "x@example.com"}))
	if n := e.countRows(`SELECT count(*) FROM org_invites WHERE email = 'x@example.com'`); n != 0 {
		t.Error("an invite was made without its audit row")
	}
	web, _ := e.loginAs(chenEmail)
	e.must(500, e.do("POST", sessionsPath+"/revoke-others", web, nil))
	var live int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE kind = 'native' AND user_id = $1 AND revoked_at IS NULL`, chen.ID).Scan(&live)
	if live == 0 {
		t.Error("other sessions were revoked without their audit row")
	}
	e.must(500, e.do("DELETE", "/api/v1/orgs/orbit/signups/unconfirmed", e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM signup_requests WHERE email = 'u@example.com'`); n != 1 {
		t.Error("a purge happened without its audit row")
	}
	e.must(500, e.do("POST", "/api/v1/platform/admins", admin, map[string]any{"user": "dana"}))
	if n := e.countRows(`SELECT count(*) FROM users WHERE username = 'dana' AND is_platform_admin`); n != 0 {
		t.Error("a platform admin was added without its audit row")
	}
}

// The moved rows exist with the right words, a repeat writes none, and the
// purge row holds a size word, never the count.
func TestAudit_MovedRowsAndRepeats(t *testing.T) {
	e := newEnv(t)
	e.setSignupMode("approval")
	e.newHuman("dana", "dana@example.com", "member")
	chen := e.user("chen")
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET is_platform_admin = true WHERE id = $1`, chen.ID); err != nil {
		t.Fatal(err)
	}
	admin, _ := e.newToken(chen.ID, tokenOpts{})
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot1", "name": "Bot"}))
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/agents/bot1", e.chen, nil))
	e.must(404, e.do("DELETE", "/api/v1/orgs/orbit/agents/bot1", e.chen, nil))
	e.must(201, e.do("POST", "/api/v1/platform/admins", admin, map[string]any{"user": "dana"}))
	e.must(200, e.do("POST", "/api/v1/platform/admins", admin, map[string]any{"user": "dana"})) // a repeat
	e.must(204, e.do("DELETE", "/api/v1/platform/admins/"+e.user("dana").ID.String(), admin, nil))
	e.must(404, e.do("DELETE", "/api/v1/platform/admins/"+e.user("dana").ID.String(), admin, nil))
	web, _ := e.loginAs(chenEmail)
	e.nativeLogin(chenEmail)
	e.must(200, e.do("POST", sessionsPath+"/revoke-others", web, nil))
	e.must(200, e.do("POST", sessionsPath+"/revoke-others", web, nil)) // nothing left to revoke: no row
	for a, want := range map[string]int{"agent.created": 1, "agent.deleted": 1, "platform_admin.added": 1,
		"platform_admin.removed": 1, "session.revoked_others": 1} {
		if got := e.auditCount(a); got != want {
			t.Errorf("%s rows %d, want %d", a, got, want)
		}
	}
	// The purge: no row for an empty purge, one row with a size word for a real one.
	e.must(200, e.do("DELETE", "/api/v1/orgs/orbit/signups/unconfirmed", e.chen, nil))
	if n := e.auditCount("signup.purged"); n != 0 {
		t.Fatalf("an empty purge wrote %d rows", n)
	}
	e.ask("u@example.com", "uu")
	e.must(200, e.do("DELETE", "/api/v1/orgs/orbit/signups/unconfirmed", e.chen, nil))
	got := e.auditList(e.chen, "?action=signup.purged").Items
	if len(got) != 1 || got[0].Detail == nil || *got[0].Detail != audit.DetailFew || got[0].ActorID == nil {
		t.Fatalf("signup.purged %+v", got)
	}
}

// A repeated approve or reject of a sign-up writes one row (LAUN-373 #8).
func TestAudit_SignupApproveRejectRepeats(t *testing.T) {
	e := newEnv(t)
	e.setSignupMode("approval")
	e.smail.ready.Store(false)
	e.ask("a@example.com", "aa")
	e.ask("b@example.com", "bb")
	a, b := e.signupID("a@example.com"), e.signupID("b@example.com")
	e.must(200, e.approve(a))
	e.must(200, e.approve(a))
	rej := "/api/v1/orgs/orbit/signups/" + b + "/reject"
	e.must(200, e.do("POST", rej, e.chen, map[string]any{"block": false}))
	e.must(200, e.do("POST", rej, e.chen, map[string]any{"block": false}))
	if n := e.auditCount("signup.approved"); n != 1 {
		t.Errorf("signup.approved rows %d, want 1", n)
	}
	if n := e.auditCount("signup.rejected"); n != 1 {
		t.Errorf("signup.rejected rows %d, want 1", n)
	}
	// Adding the block to a rejected request IS a change: a second row.
	e.must(200, e.do("POST", rej, e.chen, map[string]any{"block": true}))
	if n := e.auditCount("signup.rejected"); n != 2 {
		t.Errorf("signup.rejected rows %d after the block, want 2", n)
	}
}

// The CSV export (decisions-T126 #5).
func TestAudit_ExportCSV(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot1", "name": "Bot"}))
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/agents/bot1", e.chen, nil))
	r := e.must(200, e.do("GET", auditPath+"/export", e.chen, nil))
	body := string(r.body)
	lines := strings.Split(strings.TrimSpace(body), "\n")
	if lines[0] != "time,action,actor_id,actor_username,via,subject_type,subject_id,detail" {
		t.Fatalf("header %q", lines[0])
	}
	if !strings.Contains(body, "agent.created") || !strings.Contains(body, "agent.deleted") {
		t.Errorf("rows missing: %s", body)
	}
	if ct := r.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("content type %q", ct)
	}
	if cd := r.header.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment") {
		t.Errorf("content disposition %q", cd)
	}
	if r.header.Get("Cache-Control") != "private, no-store" {
		t.Errorf("cache control %q", r.header.Get("Cache-Control"))
	}
	for _, bad := range []string{"@example.com", "odt_"} {
		if strings.Contains(body, bad) {
			t.Errorf("the export holds %q", bad)
		}
	}
	// The filters of the list apply.
	only := string(e.must(200, e.do("GET", auditPath+"/export?action=agent.deleted", e.chen, nil)).body)
	if strings.Contains(only, "agent.created") || !strings.Contains(only, "agent.deleted") {
		t.Errorf("filtered export: %s", only)
	}
	e.must(400, e.do("GET", auditPath+"/export?action=nope", e.chen, nil))
	// Admin scope, humans only; another org is 404.
	e.must(403, e.do("GET", auditPath+"/export", e.claude, nil))
	dana, _ := e.newToken(e.user("dana").ID, tokenOpts{})
	e.must(403, e.do("GET", auditPath+"/export", dana, nil))
	e.must(401, e.do("GET", auditPath+"/export", "", nil))
	e.newOrg("other", "OTH")
	e.must(404, e.do("GET", "/api/v1/orgs/other/audit-log/export", e.chen, nil))
}

func (e *env) refuseAuditRows() {
	e.t.Helper()
	if _, err := e.pool.Exec(context.Background(), `ALTER TABLE audit_log ADD CONSTRAINT audit_refuse CHECK (action = 'x.y') NOT VALID`); err != nil {
		e.t.Fatal(err)
	}
}

// Approve, reject, invite accept: the sign-up and invite rows are written in
// the action's transaction (decisions-T126 #1).
func TestAudit_SignupAndInviteRowsAreAtomic(t *testing.T) {
	e := newEnv(t)
	e.setSignupMode("approval")
	e.smail.ready.Store(false)
	e.ask("a@example.com", "aa")
	e.ask("b@example.com", "bb")
	a, b := e.signupID("a@example.com"), e.signupID("b@example.com")
	ci := e.createInvite("new@example.com", "")
	e.refuseAuditRows()
	e.must(500, e.approve(a))
	if n := e.countRows(`SELECT count(*) FROM signup_requests WHERE id = '` + a + `' AND status = 'pending'`); n != 1 {
		t.Error("a sign-up was approved without its audit row")
	}
	if n := e.countRows(`SELECT count(*) FROM users WHERE username = 'aa'`); n != 0 {
		t.Error("an approval made a user without its audit row")
	}
	e.must(500, e.do("POST", "/api/v1/orgs/orbit/signups/"+b+"/reject", e.chen, map[string]any{"block": false}))
	if n := e.countRows(`SELECT count(*) FROM signup_requests WHERE id = '` + b + `' AND status = 'pending'`); n != 1 {
		t.Error("a sign-up was rejected without its audit row")
	}
	e.must(500, e.do("DELETE", "/api/v1/orgs/orbit/invites/"+ci.Invite.ID.String(), e.chen, nil))
	if n := e.countRows(`SELECT count(*) FROM org_invites WHERE id = '` + ci.Invite.ID.String() + `' AND revoked_at IS NULL`); n != 1 {
		t.Error("an invite was revoked without its audit row")
	}
	e.must(500, e.do("POST", "/api/v1/invites/accept", "", map[string]any{"token": ci.Secret, "username": "newbie", "name": "New Bie"}))
	if n := e.countRows(`SELECT count(*) FROM org_invites WHERE id = '` + ci.Invite.ID.String() + `' AND accepted_at IS NULL`); n != 1 {
		t.Error("an invite was accepted without its audit row")
	}
	if n := e.countRows(`SELECT count(*) FROM users WHERE username = 'newbie'`); n != 0 {
		t.Error("an accept made a user without its audit row")
	}
}

// First-run setup: the login row is in the setup transaction.
func TestAudit_SetupRowIsAtomic(t *testing.T) {
	e := newEnvWith(t, envOpts{empty: true})
	tok := e.mintLink()
	e.refuseAuditRows()
	e.must(500, e.do("POST", "/api/v1/setup", "", setupBody(tok)))
	if !e.setupRequired() {
		t.Fatal("setup completed without its audit row")
	}
	if n := e.countRows(`SELECT count(*) FROM users`); n != 0 {
		t.Fatalf("setup left %d users", n)
	}
}

// The CSV export: the 10000 cap, the truncated header, quoting and formula cells.
func TestAudit_ExportCSVCapAndQuoting(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	var org uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM orgs WHERE slug = 'orbit'`).Scan(&org); err != nil {
		t.Fatal(err)
	}
	fill := func(n int) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, `INSERT INTO audit_log (org_id, action, via, created_at)
			SELECT $1, 'token.created', 'pat', now() - (g || ' seconds')::interval FROM generate_series(1, $2) g`, org, n); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(r resp) int {
		t.Helper()
		recs, err := csv.NewReader(strings.NewReader(string(r.body))).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		return len(recs) - 1
	}
	fill(audit.ExportMax)
	r := e.must(200, e.do("GET", auditPath+"/export?action=token.created", e.chen, nil))
	if rows(r) != audit.ExportMax || r.header.Get("X-Audit-Truncated") != "" {
		t.Fatalf("exactly the cap: %d rows, truncated header %q", rows(r), r.header.Get("X-Audit-Truncated"))
	}
	fill(1)
	r = e.must(200, e.do("GET", auditPath+"/export?action=token.created", e.chen, nil))
	if rows(r) != audit.ExportMax || r.header.Get("X-Audit-Truncated") != "true" {
		t.Fatalf("over the cap: %d rows, truncated header %q", rows(r), r.header.Get("X-Audit-Truncated"))
	}
	// Quoting: a comma, a quote and a newline in a cell, and formula starts. The
	// format rule of usernames would stop such a value, so the test drops it: the
	// writer must be safe whatever a column holds.
	if _, err := e.pool.Exec(ctx, `ALTER TABLE users DROP CONSTRAINT users_username_format`); err != nil {
		t.Fatal(err)
	}
	chen := e.user("chen")
	for _, tc := range []struct{ name, want string }{
		{"a,b", "a,b"}, {`say "hi"`, `say "hi"`}, {"line1\nline2", "line1\nline2"},
		{"=SUM(A1)", "'=SUM(A1)"}, {"+1", "'+1"}, {"-1", "'-1"}, {"@cmd", "'@cmd"},
	} {
		if _, err := e.pool.Exec(ctx, `UPDATE users SET username = $1 WHERE id = $2`, tc.name, chen.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO audit_log (org_id, action, actor_id, via, created_at) VALUES ($1, 'agent.created', $2, 'pat', now() + interval '1 hour')`, org, chen.ID); err != nil {
			t.Fatal(err)
		}
		r := e.must(200, e.do("GET", auditPath+"/export?action=agent.created", e.chen, nil))
		recs, err := csv.NewReader(strings.NewReader(string(r.body))).ReadAll()
		if err != nil {
			t.Fatalf("%q: %v", tc.name, err)
		}
		if got := recs[1][3]; got != tc.want {
			t.Errorf("username %q exported as %q, want %q", tc.name, got, tc.want)
		}
	}
}

// The filter "backup." alone is every backup change (decisions-T126 #3).
func TestAudit_PlatformBackupPrefixFilter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	chen := e.user("chen")
	if _, err := e.pool.Exec(ctx, `UPDATE users SET is_platform_admin = true WHERE id = $1`, chen.ID); err != nil {
		t.Fatal(err)
	}
	admin, _ := e.newToken(chen.ID, tokenOpts{})
	for _, k := range []string{"destination_added", "destination_config_changed"} {
		if _, err := e.pool.Exec(ctx, `INSERT INTO backup_change_log (kind, destination_name, detail) VALUES ($1, 'N', '{}')`, k); err != nil {
			t.Fatal(err)
		}
	}
	var p page[audit.Item]
	e.must(200, e.do("GET", "/api/v1/platform/audit-log?action=backup.", admin, nil)).json(t, &p)
	if len(p.Items) != 2 {
		t.Fatalf("backup. filter gave %v", auditActions(p.Items))
	}
	for _, it := range p.Items {
		if !strings.HasPrefix(it.Action, "backup.") {
			t.Errorf("row %s", it.Action)
		}
	}
}

// LAUN-399 (decisions-T126 #7): `user.email_changed` and `member.left` are written
// in the action's transaction, ids and fixed words only.

// A change of the login email writes one row for each org of the person, once, in
// the apply transaction. No row holds an address. A failed row rolls the apply back.
func TestAudit_EmailChangeRowIsAtomicAndOnePerOrg(t *testing.T) {
	e := newEnv(t)
	dana := e.newHuman("dana", "dana@example.com", "member")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, dana.ID, "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code, token := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
	e.must(200, e.ecDecide(token, "approve")) // approval alone applies nothing, writes nothing
	if n := e.auditCount(audit.UserEmailChanged); n != 0 {
		t.Fatalf("rows before the apply = %d", n)
	}
	e.refuseAuditRows()
	e.must(500, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	if got := e.ecEmailOf("dana"); got != "dana@example.com" {
		t.Fatalf("the address changed without its audit row: %s", got)
	}
	if n := e.countRows(`SELECT count(*) FROM email_changes WHERE user_id = $1 AND closed_at IS NULL`, dana.ID); n != 1 {
		t.Fatal("the change closed without its audit row")
	}
	if _, err := e.pool.Exec(context.Background(), `ALTER TABLE audit_log DROP CONSTRAINT audit_refuse`); err != nil {
		t.Fatal(err)
	}
	e.must(200, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	if n := e.auditCount(audit.UserEmailChanged); n != 2 {
		t.Fatalf("rows = %d, want 2 (one for each org)", n)
	}
	for _, org := range []uuid.UUID{e.orgID, acme} {
		if n := e.countRows(`SELECT count(*) FROM audit_log WHERE org_id = $1 AND action = 'user.email_changed' AND actor_id = $2 AND subject_type = 'user' AND subject_id = $2 AND detail = 'changed' AND via = 'session'`, org, dana.ID); n != 1 {
			t.Fatalf("org %s: rows = %d, want 1", org, n)
		}
	}
	if n := e.countRows(`SELECT count(*) FROM audit_log WHERE action = 'user.email_changed' AND (detail ILIKE '%@%' OR coalesce(subject_type,'') ILIKE '%@%')`); n != 0 {
		t.Fatal("an address is in an audit row")
	}
	// The org admin reads the row in the list and in the CSV; no address anywhere.
	items := e.auditList(e.chen, "?action=user.email_changed").Items
	if len(items) != 1 || items[0].SubjectID == nil || *items[0].SubjectID != dana.ID {
		t.Fatalf("list = %+v", items)
	}
	r := e.must(200, e.do("GET", "/api/v1/orgs/orbit/audit-log/export?action=user.email_changed", e.chen, nil))
	if !strings.Contains(string(r.body), "user.email_changed") || strings.Contains(string(r.body), "example.com") {
		t.Fatalf("export: %s", r.body)
	}
	// A replay of the dead link writes nothing more.
	e.must(401, e.ecDecide(token, "approve"))
	if n := e.auditCount(audit.UserEmailChanged); n != 2 {
		t.Fatalf("rows after a replay = %d", n)
	}
}

// The apply from the old-address link (the last step) also writes its rows, with
// via `system` (the link is no login credential).
func TestAudit_EmailChangeRowFromOldAddressLink(t *testing.T) {
	e := newEnv(t)
	dana := e.newHuman("dana", "dana@example.com", "member")
	cur, _ := e.loginAs("dana@example.com")
	e.must(202, e.ecRequest(cur, "dana.new@example.com"))
	code, token := e.ecCode("dana.new@example.com"), e.ecToken("dana@example.com")
	e.must(200, e.do("POST", ecConfirm, cur, map[string]any{"code": code}))
	e.refuseAuditRows()
	e.must(500, e.ecDecide(token, "approve"))
	if got := e.ecEmailOf("dana"); got != "dana@example.com" {
		t.Fatalf("the address changed without its audit row: %s", got)
	}
	if _, err := e.pool.Exec(context.Background(), `ALTER TABLE audit_log DROP CONSTRAINT audit_refuse`); err != nil {
		t.Fatal(err)
	}
	e.must(200, e.ecDecide(token, "approve"))
	if n := e.countRows(`SELECT count(*) FROM audit_log WHERE org_id = $1 AND action = 'user.email_changed' AND actor_id = $2 AND via = 'system'`, e.orgID, dana.ID); n != 1 {
		t.Fatalf("rows = %d, want 1", n)
	}
}

// Leaving an org writes one `member.left` row in its transaction; a failed row
// keeps the membership.
func TestAudit_LeaveRowIsAtomic(t *testing.T) {
	e := newEnv(t)
	dana := e.newHuman("dana", "dana@example.com", "member")
	acme := e.newOrg("acme", "ACM")
	e.addMember(acme, dana.ID, "member")
	sess, _ := e.loginAs("dana@example.com")
	e.refuseAuditRows()
	e.must(500, e.do("POST", "/api/v1/orgs/orbit/leave", sess, nil))
	if n := e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1 AND org_id = $2`, dana.ID, e.orgID); n != 1 {
		t.Fatal("the member left without the audit row")
	}
	if _, err := e.pool.Exec(context.Background(), `ALTER TABLE audit_log DROP CONSTRAINT audit_refuse`); err != nil {
		t.Fatal(err)
	}
	e.must(204, e.do("POST", "/api/v1/orgs/orbit/leave", sess, nil))
	if n := e.auditCount(audit.MemberLeft); n != 1 {
		t.Fatalf("member.left rows = %d, want 1", n)
	}
	if n := e.auditCount(audit.MemberRemoved); n != 0 {
		t.Fatalf("member.removed rows = %d, want 0 for a leave", n)
	}
	items := e.auditList(e.chen, "?action=member.left").Items
	if len(items) != 1 || items[0].Detail != nil {
		t.Fatalf("list = %+v", items)
	}
}
