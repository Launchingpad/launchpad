package api

import (
	"context"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/audit"
)

// The audit log (LAUN-321, docs/internal/decisions-T89-audit-log.md).

const auditPath = "/api/v1/orgs/orbit/audit-log"

func (e *env) auditList(token, query string) page[audit.Item] {
	e.t.Helper()
	var p page[audit.Item]
	e.must(200, e.do("GET", auditPath+query, token, nil)).json(e.t, &p)
	return p
}

func auditActions(items []audit.Item) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.Action
	}
	return out
}

func hasAction(items []audit.Item, a string) bool {
	for _, it := range items {
		if it.Action == a {
			return true
		}
	}
	return false
}

func TestAudit_RecordsAndReads(t *testing.T) {
	e := newEnv(t)
	// A token made and revoked, an agent made and deleted, a login, a team.
	var tok struct {
		Secret string `json:"secret"`
		Token  struct {
			ID uuid.UUID `json:"id"`
		} `json:"token"`
	}
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/tokens", e.chen, map[string]any{"name": "ci", "scopes": []string{"read"}})).json(t, &tok)
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/tokens/"+tok.Token.ID.String(), e.chen, nil))
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/tokens/"+tok.Token.ID.String(), e.chen, nil)) // a repeat writes nothing
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot", "name": "Bot"}))
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/agents/bot", e.chen, nil))
	web, _ := e.loginAs(chenEmail)
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": "AUD", "name": "Audit team"}))

	body := e.must(200, e.do("GET", auditPath, e.chen, nil)).body
	var p page[audit.Item]
	e.must(200, e.do("GET", auditPath, e.chen, nil)).json(t, &p)
	for _, want := range []string{"token.created", "token.revoked", "agent.created", "agent.deleted", "login.succeeded", "team.created"} {
		if !hasAction(p.Items, want) {
			t.Errorf("no %s in %v", want, auditActions(p.Items))
		}
	}
	n := 0
	for _, it := range p.Items {
		if it.Action == "token.revoked" {
			n++
		}
		if it.Action == "token.created" && (it.ActorUsername == nil || *it.ActorUsername != "chen" || it.Via != "pat" ||
			it.SubjectType == nil || *it.SubjectType != "token" || it.SubjectID == nil || *it.SubjectID != tok.Token.ID) {
			t.Errorf("token.created row %+v", it)
		}
		if it.Action == "team.created" && it.Via != "feed" {
			t.Errorf("a feed row is via feed: %+v", it)
		}
	}
	if n != 1 {
		t.Errorf("a repeated revoke wrote %d rows, want 1", n)
	}
	// Never a secret, a name or a value.
	for _, bad := range []string{tok.Secret, web, "Audit team", "ci"} {
		if bad != "" && strings.Contains(string(body), `"`+bad+`"`) {
			t.Errorf("the answer holds %q", bad)
		}
	}
	if strings.Contains(string(body), tok.Secret) {
		t.Error("the answer holds a token secret")
	}
	// The table has no address or User-Agent column; every text column is a fixed word.
	var cols int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.columns
		WHERE table_name = 'audit_log' AND (column_name ~* 'ip|agent|addr|ua$' OR column_name = 'user_agent')`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != 0 {
		t.Errorf("audit_log has %d address or User-Agent columns", cols)
	}
}

func TestAudit_Access(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	dana, _ := e.newToken(e.user("dana").ID, tokenOpts{pin: &e.orgID, scopes: []string{"read", "write"}})
	danaAdminScope, _ := e.newToken(e.user("dana").ID, tokenOpts{pin: &e.orgID})
	e.must(401, e.do("GET", auditPath, "", nil))
	e.must(403, e.do("GET", auditPath, dana, nil))
	e.must(403, e.do("GET", auditPath, e.claude, nil))
	e.must(403, e.do("PUT", auditPath+"/settings", dana, map[string]any{"retentionDays": 90}))
	_ = danaAdminScope

	// Cross-org: an admin of another org reads nothing of orbit (404), and a
	// bad token of another org's admin sees only that org's rows.
	other := e.newOrg("other", "OTH")
	eve := e.newHuman("eve", "eve@example.com", "member")
	e.addMember(other, eve.ID, "admin")
	eveTok, _ := e.newToken(eve.ID, tokenOpts{pin: &other})
	e.must(404, e.do("GET", auditPath, eveTok, nil))
	e.must(404, e.do("GET", auditPath+"/settings", eveTok, nil))
	e.must(404, e.do("PUT", auditPath+"/settings", eveTok, map[string]any{"retentionDays": 90}))
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot", "name": "Bot"}))
	var mine page[audit.Item]
	e.must(200, e.do("GET", "/api/v1/orgs/other/audit-log", eveTok, nil)).json(t, &mine)
	if hasAction(mine.Items, "agent.created") {
		t.Fatalf("another org's row leaked: %v", auditActions(mine.Items))
	}
}

func TestAudit_FiltersAndPaging(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	for i := 0; i < 5; i++ {
		e.must(201, e.do("POST", "/api/v1/orgs/orbit/tokens", e.chen, map[string]any{"name": "t", "scopes": []string{"read"}}))
	}
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot", "name": "Bot"}))
	e.must(400, e.do("GET", auditPath+"?action=nope", e.chen, nil))
	e.must(400, e.do("GET", auditPath+"?actor=x", e.chen, nil))
	e.must(400, e.do("GET", auditPath+"?limit=0", e.chen, nil))
	e.must(400, e.do("GET", auditPath+"?limit=201", e.chen, nil))
	e.must(400, e.do("GET", auditPath+"?from=yesterday", e.chen, nil))
	e.must(400, e.do("GET", auditPath+"?cursor=zz", e.chen, nil))

	if got := e.auditList(e.chen, "?action=token.created"); len(got.Items) != 5 {
		t.Fatalf("token.created = %d rows, want 5", len(got.Items))
	}
	if got := e.auditList(e.chen, "?actor="+chen.ID.String()+"&action=agent.created"); len(got.Items) != 1 {
		t.Fatalf("by actor = %d rows", len(got.Items))
	}
	if got := e.auditList(e.chen, "?actor="+uuid.NewString()); len(got.Items) != 0 {
		t.Fatalf("an unknown actor = %d rows", len(got.Items))
	}
	future := url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339))
	if got := e.auditList(e.chen, "?from="+future); len(got.Items) != 0 {
		t.Fatalf("from the future = %d rows", len(got.Items))
	}
	if got := e.auditList(e.chen, "?to="+future); len(got.Items) < 6 {
		t.Fatalf("to the future = %d rows", len(got.Items))
	}
	// Paging: pages of 2 walk every row once, newest first.
	all := e.auditList(e.chen, "?limit=200").Items
	var walked []audit.Item
	cursor := ""
	for i := 0; i < 50; i++ {
		q := "?limit=2"
		if cursor != "" {
			q += "&cursor=" + url.QueryEscape(cursor)
		}
		p := e.auditList(e.chen, q)
		walked = append(walked, p.Items...)
		if p.NextCursor == nil {
			break
		}
		cursor = *p.NextCursor
	}
	if len(walked) != len(all) {
		t.Fatalf("walked %d rows, want %d", len(walked), len(all))
	}
	seen := map[string]bool{}
	for i, it := range walked {
		if seen[it.ID] || it.ID != all[i].ID {
			t.Fatalf("row %d is %s, want %s (or a repeat)", i, it.ID, all[i].ID)
		}
		seen[it.ID] = true
	}
}

func TestAudit_AppendOnly(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot", "name": "Bot"}))
	ctx := context.Background()
	for _, stmt := range []string{`UPDATE audit_log SET action = 'x.y'`, `DELETE FROM audit_log`, `TRUNCATE audit_log`} {
		if _, err := e.pool.Exec(ctx, stmt); err == nil {
			t.Errorf("%s was allowed", stmt)
		}
	}
	// Free text cannot be stored.
	if _, err := e.pool.Exec(ctx, `INSERT INTO audit_log (org_id, action, via, detail) VALUES ($1, 'x.y', 'pat', 'a person@example.com')`, e.orgID); err == nil {
		t.Error("a free text detail was stored")
	}
	// There is no route that changes a row.
	for _, m := range []string{"POST", "PUT", "PATCH", "DELETE"} {
		if st := e.do(m, auditPath, e.chen, map[string]any{}).status; st != 405 && st != 404 {
			t.Errorf("%s /audit-log = %d", m, st)
		}
	}
}

func TestAudit_RetentionAndPrune(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clock := now
	var svc *audit.Service
	e := newEnvWith(t, envOpts{configure: func(e *env, s *Server) {
		svc = audit.New(e.pool, nil, func() time.Time { return clock })
		s.Audit = svc
	}})
	ctx := context.Background()
	if got := e.auditSettings(e.chen); got.RetentionDays != 365 || got.PendingDays != nil || got.PendingEffectiveAt != nil {
		t.Fatalf("default retention %+v", got)
	}
	e.must(400, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 29}))
	e.must(400, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 3651}))
	e.must(400, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{}))

	// An old row, 40 days old.
	old := now.AddDate(0, 0, -40)
	if _, err := e.pool.Exec(ctx, `INSERT INTO audit_log (org_id, action, via, created_at) VALUES ($1, 'token.created', 'pat', $2)`, e.orgID, old); err != nil {
		t.Fatal(err)
	}

	// A LOWER value waits 7 days: the old value stays in force, the old row stays.
	var st audit.Settings
	e.must(200, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 30})).json(t, &st)
	if st.RetentionDays != 365 || st.PendingDays == nil || *st.PendingDays != 30 || st.PendingEffectiveAt == nil ||
		!st.PendingEffectiveAt.Equal(now.Add(7*24*time.Hour)) {
		t.Fatalf("lowered: %+v", st)
	}
	if got := e.auditSettings(e.chen); got.RetentionDays != 365 || got.PendingDays == nil {
		t.Fatalf("read after lowering %+v", got)
	}
	if !hasOld(e.auditList(e.chen, "?limit=200").Items, old) {
		t.Fatal("a pending lowering hid a row")
	}
	if n, err := svc.Prune(ctx, now); err != nil || n != 0 {
		t.Fatalf("prune before the time = %d, %v", n, err)
	}
	clock = now.Add(7*24*time.Hour - time.Minute)
	if n, err := svc.Prune(ctx, clock); err != nil || n != 0 {
		t.Fatalf("prune a minute early = %d, %v", n, err)
	}
	// After the delay the value is in force; the read hides, the job deletes.
	clock = now.Add(7*24*time.Hour + time.Minute)
	if got := e.auditSettings(e.chen); got.RetentionDays != 30 || got.PendingDays != nil {
		t.Fatalf("read after the delay %+v", got)
	}
	if hasOld(e.auditList(e.chen, "?limit=200").Items, old) {
		t.Fatal("a row past the retention is shown")
	}
	n, err := svc.Prune(ctx, clock)
	if err != nil || n != 1 {
		t.Fatalf("prune = %d, %v", n, err)
	}
	var left int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE created_at = $1`, old).Scan(&left); err != nil || left != 0 {
		t.Fatalf("old rows left %d, %v", left, err)
	}
	// The trigger is shut again after the job.
	if _, err := e.pool.Exec(ctx, `DELETE FROM audit_log`); err == nil {
		t.Error("the delete guard stayed open")
	}

	// A HIGHER value applies at once and clears nothing pending (none here).
	e.must(200, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 90})).json(t, &st)
	if st.RetentionDays != 90 || st.PendingDays != nil {
		t.Fatalf("raised: %+v", st)
	}
	// Lower, then back up to the value in force: the pending change is cancelled.
	e.must(200, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 30}))
	e.must(200, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 90})).json(t, &st)
	if st.RetentionDays != 90 || st.PendingDays != nil {
		t.Fatalf("cancelled: %+v", st)
	}
	// The same value with nothing pending writes no row.
	var before, after int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'audit.retention_changed'`).Scan(&before)
	e.must(200, e.do("PUT", auditPath+"/settings", e.chen, map[string]any{"retentionDays": 90}))
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'audit.retention_changed'`).Scan(&after)
	if before != after {
		t.Fatalf("an unchanged PUT wrote a row (%d to %d)", before, after)
	}
	// The details are fixed bucket words, never the number.
	rows, err := e.pool.Query(ctx, `SELECT detail FROM audit_log WHERE action = 'audit.retention_changed' ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	var details []string
	for rows.Next() {
		var d string
		if err := rows.Scan(&d); err != nil {
			t.Fatal(err)
		}
		details = append(details, d)
	}
	rows.Close()
	want := []string{"lowered_d365_to_d30", "raised_d30_to_d90", "lowered_d90_to_d30", "kept_d90_to_d90"}
	if strings.Join(details, ",") != strings.Join(want, ",") {
		t.Fatalf("details %v, want %v", details, want)
	}
}

func hasOld(items []audit.Item, at time.Time) bool {
	for _, it := range items {
		if it.At.Equal(at) {
			return true
		}
	}
	return false
}

func (e *env) auditSettings(token string) audit.Settings {
	e.t.Helper()
	var st audit.Settings
	e.must(200, e.do("GET", auditPath+"/settings", token, nil)).json(e.t, &st)
	return st
}

func TestAudit_PlatformLog(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	chen := e.user("chen")
	if _, err := e.pool.Exec(ctx, `UPDATE users SET is_platform_admin = true WHERE id = $1`, chen.ID); err != nil {
		t.Fatal(err)
	}
	e.newHuman("dana", "dana@example.com", "member")
	admin, _ := e.newToken(chen.ID, tokenOpts{})
	e.must(201, e.do("POST", "/api/v1/platform/admins", admin, map[string]any{"user": "dana"}))
	var p page[audit.Item]
	e.must(200, e.do("GET", "/api/v1/platform/audit-log", admin, nil)).json(t, &p)
	if !hasAction(p.Items, "platform_admin.added") {
		t.Fatalf("platform log %v", auditActions(p.Items))
	}
	// An install-level row is not in the org log.
	if hasAction(e.auditList(e.chen, "").Items, "platform_admin.added") {
		t.Error("an install-level row is in the org log")
	}
	// Only a platform admin reads it.
	e.must(403, e.do("GET", "/api/v1/platform/audit-log", e.claude, nil))
	if _, err := e.pool.Exec(ctx, `INSERT INTO backup_change_log (kind, destination_name, detail) VALUES ('destination_added', 'Secret Name', '{"k":"v"}')`); err != nil {
		t.Fatal(err)
	}
	r := e.must(200, e.do("GET", "/api/v1/platform/audit-log?action=backup.destination_added", admin, nil))
	if strings.Contains(string(r.body), "Secret Name") || !strings.Contains(string(r.body), "backup.destination_added") {
		t.Errorf("backup row: %s", r.body)
	}
}

// The four most sensitive actions write their audit row in the action's
// transaction (decisions-T89 #6): when the row cannot be written, the action
// does not happen.
func TestAudit_SensitiveActionsAreAtomic(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// A token to revoke and a session to revoke, before the audit table refuses rows.
	var tok struct {
		Token struct {
			ID uuid.UUID `json:"id"`
		} `json:"token"`
	}
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/tokens", e.chen, map[string]any{"name": "a", "scopes": []string{"read"}})).json(t, &tok)
	dana := e.newHuman("dana", "dana@example.com", "member")
	web, _ := e.loginAs(chenEmail)
	other, _ := e.nativeLogin(chenEmail)
	otherID := e.sessionID(other)
	if _, err := e.pool.Exec(ctx, `ALTER TABLE audit_log ADD CONSTRAINT audit_refuse CHECK (action = 'x.y') NOT VALID`); err != nil {
		t.Fatal(err)
	}
	var tokens int
	e.must(500, e.do("POST", "/api/v1/orgs/orbit/tokens", e.chen, map[string]any{"name": "b", "scopes": []string{"read"}}))
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM api_tokens WHERE name = 'b'`).Scan(&tokens)
	if tokens != 0 {
		t.Error("a token was made without its audit row")
	}
	e.must(500, e.do("DELETE", "/api/v1/orgs/orbit/tokens/"+tok.Token.ID.String(), e.chen, nil))
	var revoked *time.Time
	_ = e.pool.QueryRow(ctx, `SELECT revoked_at FROM api_tokens WHERE id = $1`, tok.Token.ID).Scan(&revoked)
	if revoked != nil {
		t.Error("a token was revoked without its audit row")
	}
	e.must(500, e.do("DELETE", "/api/v1/orgs/orbit/users/dana", e.chen, nil))
	var members int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM org_members WHERE user_id = $1`, dana.ID).Scan(&members)
	if members != 1 {
		t.Error("a member was removed without its audit row")
	}
	e.must(500, e.do("DELETE", sessionsPath+"/"+otherID.String(), web, nil))
	revoked = nil
	_ = e.pool.QueryRow(ctx, `SELECT revoked_at FROM api_tokens WHERE id = $1`, otherID).Scan(&revoked)
	if revoked != nil {
		t.Error("a session was revoked without its audit row")
	}
}

func TestAudit_SensitiveRowsAndRepeats(t *testing.T) {
	e := newEnv(t)
	e.newHuman("dana", "dana@example.com", "member")
	web, _ := e.loginAs(chenEmail)
	other, _ := e.nativeLogin(chenEmail)
	e.must(204, e.do("DELETE", sessionsPath+"/"+e.sessionID(other).String(), web, nil))
	e.must(204, e.do("DELETE", sessionsPath+"/"+e.sessionID(other).String(), web, nil)) // a repeat writes nothing
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/users/dana", e.chen, nil))
	items := e.auditList(e.chen, "?limit=200").Items
	count := map[string]int{}
	for _, it := range items {
		count[it.Action]++
		if it.Action == "session.revoked" && (it.Detail == nil || *it.Detail != "other" || it.Via != "session") {
			t.Errorf("session.revoked row %+v", it)
		}
		if it.Action == "member.removed" && (it.Detail == nil || *it.Detail != "account_deleted" || it.Via != "pat" || it.SubjectID == nil) {
			t.Errorf("member.removed row %+v", it)
		}
	}
	if count["session.revoked"] != 1 || count["member.removed"] != 1 {
		t.Fatalf("rows %v", count)
	}
}

// A repeated revoke of an invite, and a repeated approve or reject of a
// sign-up, write no second row; an accepted invite names the joining user.
func TestAudit_InviteAndSignupRepeats(t *testing.T) {
	e := newEnv(t)
	e.smail.ready.Store(false)
	ci := e.createInvite("x@example.com", "")
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/invites/"+ci.Invite.ID.String(), e.chen, nil))
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/invites/"+ci.Invite.ID.String(), e.chen, nil))
	if got := e.auditList(e.chen, "?action=invite.revoked"); len(got.Items) != 1 {
		t.Fatalf("invite.revoked rows %d, want 1", len(got.Items))
	}
	// Accept for an existing user: the actor is that user.
	other := e.newOrg("other", "OTH")
	u := e.newUser("outsider")
	if _, err := e.pool.Exec(context.Background(), `UPDATE users SET email = 'outsider@example.com' WHERE id = $1`, u.ID); err != nil {
		t.Fatal(err)
	}
	e.addMember(other, u.ID, "admin")
	ci2 := e.createInvite("outsider@example.com", "")
	e.must(200, e.do("POST", "/api/v1/invites/accept", "", map[string]any{"token": ci2.Secret}))
	got := e.auditList(e.chen, "?action=invite.accepted")
	if len(got.Items) != 1 || got.Items[0].ActorID == nil || *got.Items[0].ActorID != u.ID {
		t.Fatalf("invite.accepted %+v", got.Items)
	}
}

func TestAudit_ActorByUsernameAndRemovedActor(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "bot", "name": "Bot"}))
	if got := e.auditList(e.chen, "?actor=Chen&action=agent.created"); len(got.Items) != 1 {
		t.Fatalf("by username = %d rows", len(got.Items))
	}
	e.must(400, e.do("GET", auditPath+"?actor=nobody-here", e.chen, nil))
	// A member who made a feed event is removed: the event keeps its row, and
	// the actor is gone (events.actor_id is cleared, T54 #5).
	dana := e.newHuman("dana", "dana@example.com", "admin")
	danaTok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	e.must(201, e.do("POST", "/api/v1/orgs/orbit/teams", danaTok, map[string]any{"key": "DNA", "name": "Dana team"}))
	e.must(204, e.do("DELETE", "/api/v1/orgs/orbit/users/dana", e.chen, nil))
	got := e.auditList(e.chen, "?action=team.created&limit=200")
	found := false
	for _, it := range got.Items {
		if it.ActorID == nil && it.Via == "feed" {
			found = true
		}
	}
	if !found {
		t.Fatalf("no feed row with a removed actor: %+v", got.Items)
	}
}

// An org delete (the deploy smoke cleanup) works with audit rows present; a
// plain delete of the rows is still refused.
func TestAudit_OrgDeleteCascades(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other := e.newOrg("other", "OTH")
	if _, err := e.pool.Exec(ctx, `INSERT INTO audit_log (org_id, action, via) VALUES ($1, 'token.created', 'pat')`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO audit_settings (org_id, retention_days) VALUES ($1, 90)`, other); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM audit_log WHERE org_id = $1`, other); err == nil {
		t.Fatal("a direct delete was allowed")
	}
	if _, err := e.pool.Exec(ctx, `DELETE FROM orgs WHERE id = $1`, other); err != nil {
		t.Fatalf("an org delete with audit rows: %v", err)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE org_id = $1`, other).Scan(&n)
	if n != 0 {
		t.Fatalf("%d audit rows left", n)
	}
}

// A page boundary inside a timestamp tie across the audit table and the feed
// neither skips nor repeats a row.
func TestAudit_PagingAcrossTie(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	for i := 0; i < 3; i++ {
		if _, err := e.pool.Exec(ctx, `INSERT INTO audit_log (org_id, action, via, created_at) VALUES ($1, 'token.created', 'pat', $2)`, e.orgID, at); err != nil {
			t.Fatal(err)
		}
		if _, err := e.pool.Exec(ctx, `INSERT INTO events (org_id, seq, type, entity_type, entity_id, scope, created_at)
			VALUES ($1, $2, 'team.updated', 'team', $3, 'org', $4)`, e.orgID, 9000+i, uuid.New(), at); err != nil {
			t.Fatal(err)
		}
	}
	for _, limit := range []int{1, 2, 4} {
		var walked []string
		cursor := ""
		for i := 0; i < 50; i++ {
			q := "?limit=" + strconv.Itoa(limit)
			if cursor != "" {
				q += "&cursor=" + url.QueryEscape(cursor)
			}
			p := e.auditList(e.chen, q)
			for _, it := range p.Items {
				if !it.At.Equal(at) {
					continue
				}
				walked = append(walked, it.ID)
			}
			if p.NextCursor == nil {
				break
			}
			cursor = *p.NextCursor
		}
		seen := map[string]bool{}
		for _, id := range walked {
			if seen[id] {
				t.Fatalf("limit %d repeated %s", limit, id)
			}
			seen[id] = true
		}
		if len(walked) != 6 {
			t.Fatalf("limit %d walked %d tied rows, want 6: %v", limit, len(walked), walked)
		}
	}
}
