package api

import (
	"strings"
	"testing"

	"devops/internal/tracker"
)

// PUT /orgs/{org}/users/{user}/role (docs/internal/decisions-T54-remove-member.md #12).

func TestSetMemberRole(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	dana := e.newHuman("dana", "dana-private@example.com", "member")
	dtok, _ := e.newToken(dana.ID, tokenOpts{pin: &e.orgID})
	mustExec(t, e, `UPDATE org_members SET team_access = 'selected' WHERE org_id = $1 AND user_id = $2`, e.orgID, dana.ID)
	mustExec(t, e, `INSERT INTO team_members (org_id, user_id, team_id) SELECT $1, $2, id FROM teams WHERE org_id = $1`, e.orgID, dana.ID)
	path := usersPath + "/dana/role"

	// Refusals: a member (even with an admin-scope token) and an agent are 403; bad body 400.
	e.must(403, e.do("PUT", path, dtok, map[string]any{"role": "admin"}))
	e.must(403, e.do("PUT", path, e.claude, map[string]any{"role": "admin"}))
	e.must(400, e.do("PUT", path, e.chen, map[string]any{"role": "owner"}))
	e.must(400, e.do("PUT", path, e.chen, map[string]any{}))

	// Promote: access goes to all, team rows go, one audit row, no event.
	events := e.countRows(`SELECT count(*) FROM events`)
	var res tracker.MemberRoleResult
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"role": "admin"})).json(t, &res)
	if !res.Changed || res.Role != "admin" || res.TeamAccess != "all" || res.UserID != dana.ID {
		t.Fatalf("promote: %+v", res)
	}
	if n := e.countRows(`SELECT count(*) FROM team_members WHERE user_id = $1`, dana.ID); n != 0 {
		t.Fatalf("team rows left: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM org_members WHERE user_id = $1 AND role = 'admin' AND team_access = 'all'`, dana.ID); n != 1 {
		t.Fatal("role or access not stored")
	}
	if n := e.countRows(`SELECT count(*) FROM audit_log WHERE action = 'member.role_changed' AND subject_id = $1 AND detail = 'admin' AND actor_id = $2`, dana.ID, e.user("chen").ID); n != 1 {
		t.Fatalf("audit rows: %d", n)
	}
	if n := e.countRows(`SELECT count(*) FROM events`); n != events {
		t.Fatal("an event was emitted")
	}
	// Her admin-scope token now works (live role).
	e.must(200, e.do("GET", "/api/v1/orgs/orbit/users", dtok, nil))

	// A repeat changes nothing and writes no second audit row.
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"role": "admin"})).json(t, &res)
	if res.Changed {
		t.Fatal("repeat reported a change")
	}
	if n := e.countRows(`SELECT count(*) FROM audit_log WHERE action = 'member.role_changed'`); n != 1 {
		t.Fatalf("audit rows after repeat: %d", n)
	}

	// Demote: her admin-scope token is refused at once.
	e.must(200, e.do("PUT", path, e.chen, map[string]any{"role": "member"})).json(t, &res)
	if !res.Changed || res.Role != "member" || res.TeamAccess != "all" {
		t.Fatalf("demote: %+v", res)
	}
	e.must(403, e.do("PUT", path, dtok, map[string]any{"role": "admin"}))
	if n := e.countRows(`SELECT count(*) FROM audit_log WHERE action = 'member.role_changed'`); n != 2 {
		t.Fatalf("audit rows: %d", n)
	}
	logs := e.logs.String()
	if strings.Contains(logs, "dana-private@example.com") || strings.Contains(logs, dtok) {
		t.Fatal("a secret or an email is in the log")
	}
}

func TestSetMemberRole_Refusals(t *testing.T) {
	e := newEnv(t)
	acme := e.newOrg("acme", "ACM")
	stranger := e.newUser("stranger")
	e.addMember(acme, stranger.ID, "member")
	body := map[string]any{"role": "admin"}

	// Unknown, agent and another org's user are 404.
	e.must(404, e.do("PUT", usersPath+"/nobody/role", e.chen, body)).errCode(t)
	e.must(404, e.do("PUT", usersPath+"/claude/role", e.chen, body))
	e.must(404, e.do("PUT", usersPath+"/stranger/role", e.chen, body))
	e.must(404, e.do("PUT", usersPath+"/"+stranger.ID.String()+"/role", e.chen, body))

	// The last admin cannot be demoted, by themself either.
	e.must(409, e.do("PUT", usersPath+"/chen/role", e.chen, map[string]any{"role": "member"}))

	// A platform admin cannot be demoted, even with a second admin around.
	pa := e.newHuman("pa", "pa@example.com", "admin")
	mustExec(t, e, `UPDATE users SET is_platform_admin = true WHERE id = $1`, pa.ID)
	e.must(409, e.do("PUT", usersPath+"/pa/role", e.chen, map[string]any{"role": "member"}))

	// With two admins, an admin may demote themself.
	mustExec(t, e, `UPDATE users SET is_platform_admin = false WHERE id = $1`, pa.ID)
	e.must(200, e.do("PUT", usersPath+"/chen/role", e.chen, map[string]any{"role": "member"}))
	e.must(403, e.do("PUT", usersPath+"/chen/role", e.chen, body))
}
