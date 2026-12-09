package api

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-300 (decisions-T67): a token may list teams. It then sees the teams of
// its owner that it also lists, acts as a member, and never more.

// limitedToken inserts a team-limited PAT for userID that lists teamIDs. It
// has every scope on purpose: the service refuses admin with teams, but the
// role downgrade must hold even for a row that somehow has it.
func (f *teamFixture) limitedToken(t *testing.T, userID uuid.UUID, teamIDs ...uuid.UUID) string {
	t.Helper()
	e := f.e
	nt, err := auth.GenerateToken()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	row, err := e.q.InsertAPIToken(ctx, dbq.InsertAPITokenParams{
		UserID: userID, OrgID: &e.orgID, Kind: auth.KindPAT, Name: "limited", TokenHash: nt.Hash,
		Prefix: nt.Prefix, Scopes: []string{"read", "write", "admin"}, TeamLimited: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.InsertTokenTeams(ctx, dbq.InsertTokenTeamsParams{OrgID: e.orgID, TokenID: row.ID, TeamIds: teamIDs}); err != nil {
		t.Fatal(err)
	}
	return nt.Plaintext
}

// limitRestricted turns the fixture's restricted member into an all-teams
// member whose token lists team ORB only: f.restricted is then a limited
// token, so every Test B, C and D helper that uses it now runs the token's
// intersection and not the member's own rows.
func (f *teamFixture) limitRestricted(t *testing.T) {
	t.Helper()
	e := f.e
	testdb.MustExec(t, e.pool, `UPDATE org_members SET team_access = 'all' WHERE org_id = $1 AND user_id = $2`, e.orgID, f.restrictedID)
	testdb.MustExec(t, e.pool, `DELETE FROM team_members WHERE org_id = $1 AND user_id = $2`, e.orgID, f.restrictedID)
	f.restricted = f.limitedToken(t, f.restrictedID, f.orbID)
	f.limited = true
}

// TestTeamRules_LimitedToken is Test B with a limited token: every Enforced
// rule, and every Ref, answers a hidden object of team HID as a made-up one
// (404 or 400), and every admin route answers 403 forbidden (the token acts as
// a member), although the user behind the token sees every team.
func TestTeamRules_LimitedToken(t *testing.T) {
	f := newTeamFixture(t)
	f.limitRestricted(t)
	f.runRestrictedRules(t)
}

// TestTeamRules_LimitedToken_Admin: a token of an org ADMIN limited to ORB is
// no wider: the admin's own tokens see every team, this one sees ORB only, and
// the admin routes answer 403.
func TestTeamRules_LimitedToken_Admin(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var admin uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = 'chen'`).Scan(&admin); err != nil {
		t.Fatal(err)
	}
	tok := f.limitedToken(t, admin, f.orbID)
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+f.visible), tok, nil))
	if res := e.do("GET", f.orgPath("/issues/"+f.hidden["issue"]), tok, nil); res.status != http.StatusNotFound {
		t.Fatalf("hidden issue: %d %s", res.status, res.body)
	}
	if res := e.do("GET", f.orgPath("/tokens"), tok, nil); res.status != http.StatusForbidden || res.errCode(t) != "forbidden" {
		t.Fatalf("admin route: %d %s", res.status, res.body)
	}
	var teams page[tracker.Team]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/teams"), tok, nil)).json(t, &teams)
	if len(teams.Items) != 1 || teams.Items[0].Key != "ORB" {
		t.Fatalf("teams of the limited admin token: %+v", teams.Items)
	}
	// The member list hides emails and team access from it, as for any member.
	var users page[tracker.Member]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/users"), tok, nil)).json(t, &users)
	for _, u := range users.Items {
		if u.TeamAccess != nil || (u.Email != nil && u.Username != "chen") {
			t.Fatalf("member %s shows admin data to a limited token: %+v", u.Username, u)
		}
	}
	// GET /orgs names the default team (HID in the fixture) only when listed.
	res := e.must(http.StatusOK, e.do("GET", "/api/v1/orgs", tok, nil))
	if strings.Contains(string(res.body), "HID") {
		t.Fatalf("GET /orgs names a hidden default team: %s", res.body)
	}
}

// TestEventsFeed_LimitedToken is Test D with a limited token: its feed is the
// feed of a member restricted to ORB, for a limited all-teams member and for a
// limited org admin (no admin events), and its stream sends the visible
// issue and not the hidden one.
func TestEventsFeed_LimitedToken(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	f.makeEventKinds(t)
	want := f.feedSeqs(f.restricted)
	if len(want) == 0 {
		t.Fatal("the restricted member reads no event: the comparison proves nothing")
	}
	var admin, mona uuid.UUID
	for name, dst := range map[string]*uuid.UUID{"chen": &admin, "mona": &mona} {
		if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = $1`, name).Scan(dst); err != nil {
			t.Fatal(err)
		}
	}
	adminTok, memberTok := f.limitedToken(t, admin, f.orbID), f.limitedToken(t, mona, f.orbID)
	for who, tok := range map[string]string{"admin": adminTok, "member": memberTok} {
		if got := f.feedSeqs(tok); !slices.Equal(got, want) {
			t.Errorf("limited %s token feed = %v, want the feed of a member restricted to ORB %v", who, got, want)
		}
	}
	// The admin's own feed is longer: it holds the admin events and team HID's.
	if all := f.feedSeqs(e.chen); len(all) <= len(want) {
		t.Fatalf("the admin reads %d events, the limited one %d: the limit hides nothing", len(all), len(want))
	}

	s := f.openStream(t, adminTok)
	defer s.end()
	hidden := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "stream hidden"})
	visible := e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "stream visible"})
	for {
		ev, _, ok := s.next()
		if !ok {
			t.Fatal("the stream ended before the visible issue")
		}
		if strings.Contains(ev.data, hidden.ID.String()) {
			t.Fatalf("the limited stream sent the hidden issue: %+v", ev)
		}
		if ev.typ == events.IssueCreated && strings.Contains(ev.data, visible.ID.String()) {
			break
		}
	}
}

// TestEventsStream_LimitedTokenFollowsOwner: the stream of a limited token
// re-reads its owner's access: the owner loses ORB (the only team both list),
// the stream sends one access event and no more ORB events.
func TestEventsStream_LimitedTokenFollowsOwner(t *testing.T) {
	f := newTeamFixtureWith(t, envOpts{ssePoll: time.Hour})
	e := f.e
	// rita keeps her 'selected' access (ORB) and her token lists ORB and HID.
	tok := f.limitedToken(t, f.restrictedID, f.orbID, f.hidID)
	s := f.openStream(t, tok)
	defer s.end()
	testdb.MustExec(t, e.pool, `DELETE FROM team_members WHERE org_id = $1 AND user_id = $2 AND team_id = $3`, e.orgID, f.restrictedID, f.orbID)
	gone := e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "orb after loss"})
	hid := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "hid after loss"})
	ev, _, ok := s.next()
	if !ok || ev.typ != "access" {
		t.Fatalf("after the owner lost ORB: %+v ok=%v, want an access event", ev, ok)
	}
	// Now the owner sees no team at all (HID was never hers): the limit cannot add it.
	e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "marker"})
	testdb.MustExec(t, e.pool, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.orgID, f.restrictedID)
	e.createIssue(e.chen, map[string]any{"team": testdb.TeamKey, "title": "after the membership went"})
	for {
		ev, _, ok := s.next()
		if !ok {
			break
		}
		if strings.Contains(ev.data, gone.ID.String()) || strings.Contains(ev.data, hid.ID.String()) {
			t.Fatalf("the stream sent a team the owner no longer sees: %+v", ev)
		}
	}
}

// TestTokenTeams_API: POST /tokens takes teams, GET /tokens shows them, the
// refusals are 400, the limit does not grow with the owner, and a deleted team
// never widens a token.
func TestTokenTeams_API(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	post := func(body map[string]any) resp { return e.do("POST", f.orgPath("/tokens"), e.chen, body) }
	var made tracker.CreatedToken
	e.must(http.StatusCreated, post(map[string]any{"name": "one team", "scopes": []string{"read", "write"}, "teams": []string{"orb"}})).json(t, &made)
	if !slices.Equal(made.Token.Teams, []string{"ORB"}) || made.Secret == "" {
		t.Fatalf("created: %+v", made.Token)
	}
	var plain tracker.CreatedToken
	e.must(http.StatusCreated, post(map[string]any{"name": "no limit", "scopes": []string{"read"}})).json(t, &plain)
	if plain.Token.Teams != nil {
		t.Fatalf("a token with no teams shows %v, want null", plain.Token.Teams)
	}
	var list page[tracker.Token]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/tokens"), e.chen, nil)).json(t, &list)
	seen := map[string][]string{}
	for _, tk := range list.Items {
		seen[tk.Name] = tk.Teams
	}
	if !slices.Equal(seen["one team"], []string{"ORB"}) || seen["no limit"] != nil {
		t.Fatalf("list teams: %v", seen)
	}
	// The secret is in the 201 only.
	if strings.Contains(string(e.do("GET", f.orgPath("/tokens"), e.chen, nil).body), made.Secret) {
		t.Fatal("the token list holds a secret")
	}

	// Refusals: each a 400 and no row.
	for name, body := range map[string]map[string]any{
		"empty list":       {"name": "x", "scopes": []string{"read"}, "teams": []string{}},
		"unknown team":     {"name": "x", "scopes": []string{"read"}, "teams": []string{"NOPE"}},
		"another org team": {"name": "x", "scopes": []string{"read"}, "teams": []string{"ELS"}},
		"admin scope":      {"name": "x", "scopes": []string{"read", "admin"}, "teams": []string{"ORB"}},
		"too many":         {"name": "x", "scopes": []string{"read"}, "teams": make([]string, 51)},
	} {
		if res := post(body); res.status != http.StatusBadRequest || res.errCode(t) != "validation_failed" {
			t.Errorf("%s: %d %s, want 400 validation_failed", name, res.status, res.body)
		}
	}
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM api_tokens WHERE name = 'x'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("refused tokens left %d rows (%v)", n, err)
	}

	// The limited token reads ORB and gets 404 for HID; org-level reads work.
	tok := made.Secret
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues/"+f.visible), tok, nil))
	hidden := e.do("GET", f.orgPath("/issues/"+f.hidden["issue"]), tok, nil)
	madeUp := e.do("GET", f.orgPath("/issues/ORB-999"), tok, nil)
	if hidden.status != http.StatusNotFound || madeUp.status != http.StatusNotFound {
		t.Fatalf("hidden %d, made-up %d, want 404 both", hidden.status, madeUp.status)
	}
	e.must(http.StatusOK, e.do("GET", f.orgPath("/labels"), tok, nil))
	e.must(http.StatusOK, e.do("GET", f.orgPath("/users"), tok, nil))
	// A write into the hidden team is refused as for a member without it.
	if res := e.do("POST", f.orgPath("/issues"), tok, map[string]any{"team": "HID", "title": "nope"}); res.status != http.StatusBadRequest && res.status != http.StatusNotFound {
		t.Fatalf("create in a hidden team: %d %s", res.status, res.body)
	}
	// It cannot mint a wider token: it has no admin scope.
	if res := e.do("POST", f.orgPath("/tokens"), tok, map[string]any{"name": "wider", "scopes": []string{"read"}}); res.status != http.StatusForbidden {
		t.Fatalf("a limited token minted a token: %d %s", res.status, res.body)
	}

	// An agent who sees ORB only, and a token for it that lists ORB and HID: the
	// intersection is ORB; when the agent gains HID the token reaches it; when
	// the agent loses it again the token does too.
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/agents"), e.chen,
		map[string]any{"username": "bot", "name": "Bot", "teamAccess": "selected", "teams": []string{"ORB"}}))
	var botTok tracker.CreatedToken
	e.must(http.StatusCreated, post(map[string]any{"name": "bot", "user": "bot", "scopes": []string{"read"}, "expiresInDays": 30,
		"teams": []string{"ORB", "HID"}})).json(t, &botTok)
	status := func() int {
		return e.do("GET", f.orgPath("/issues/"+f.hidden["issue"]), botTok.Secret, nil).status
	}
	if got := status(); got != http.StatusNotFound {
		t.Fatalf("agent token on HID before the agent has it: %d", got)
	}
	var botID uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = 'bot'`).Scan(&botID); err != nil {
		t.Fatal(err)
	}
	testdb.PutInTeams(t, e.pool, e.orgID, botID, f.hidID)
	if got := status(); got != http.StatusOK {
		t.Fatalf("agent token on HID after the agent gained it: %d", got)
	}
	testdb.MustExec(t, e.pool, `DELETE FROM team_members WHERE org_id = $1 AND user_id = $2 AND team_id = $3`, e.orgID, botID, f.hidID)
	if got := status(); got != http.StatusNotFound {
		t.Fatalf("agent token on HID after the agent lost it: %d", got)
	}

	// A deleted team never widens: the token keeps its flag, loses the row and
	// sees no team.
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/teams"), e.chen, map[string]any{"key": "TMP", "name": "Temp"}))
	var tmp tracker.CreatedToken
	e.must(http.StatusCreated, post(map[string]any{"name": "tmp", "scopes": []string{"read"}, "teams": []string{"TMP"}})).json(t, &tmp)
	e.must(http.StatusNoContent, e.do("DELETE", f.orgPath("/teams/TMP"), e.chen, nil))
	var ts page[tracker.Team]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/teams"), tmp.Secret, nil)).json(t, &ts)
	if len(ts.Items) != 0 {
		t.Fatalf("a token whose only team was deleted sees %+v", ts.Items)
	}
	if res := e.do("GET", f.orgPath("/issues/"+f.visible), tmp.Secret, nil); res.status != http.StatusNotFound {
		t.Fatalf("a token whose only team was deleted reads an issue: %d", res.status)
	}
	e.must(http.StatusOK, e.do("GET", f.orgPath("/tokens"), e.chen, nil)).json(t, &list)
	for _, tk := range list.Items {
		if tk.Name == "tmp" && (tk.Teams == nil || len(tk.Teams) != 0) {
			t.Fatalf("the list shows %#v for a limited token with no team left, want []", tk.Teams)
		}
	}

	// Another org's admin cannot see or use any of it.
	if res := e.do("GET", f.orgPath("/tokens"), f.outsider, nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-org token list: %d", res.status)
	}
	if res := e.do("POST", f.orgPath("/tokens"), f.outsider, map[string]any{"name": "x", "scopes": []string{"read"}, "teams": []string{"ORB"}}); res.status != http.StatusNotFound {
		t.Fatalf("cross-org mint with teams: %d", res.status)
	}
	if res := e.do("GET", f.orgPath("/issues/"+f.visible), f.outsider, nil); res.status != http.StatusNotFound {
		t.Fatalf("cross-org read: %d", res.status)
	}
}

// TestTokenTeams_Database: a session or native token, or one with no org pin,
// cannot be team-limited (the CHECK), a team row of another org is refused (the
// composite keys), and the rows go with the token or the team.
func TestTokenTeams_Database(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	ctx := context.Background()
	for _, kind := range []string{auth.KindSession, auth.KindNative} {
		nt, _ := auth.GenerateToken()
		if _, err := e.q.InsertAPIToken(ctx, dbq.InsertAPITokenParams{UserID: f.restrictedID, OrgID: &e.orgID, Kind: kind, Name: "s",
			TokenHash: nt.Hash, Prefix: nt.Prefix, Scopes: []string{"read"}, TeamLimited: true}); err == nil {
			t.Errorf("a %s token with team_limited was stored", kind)
		}
	}
	nt, _ := auth.GenerateToken()
	if _, err := e.q.InsertAPIToken(ctx, dbq.InsertAPITokenParams{UserID: f.restrictedID, Kind: auth.KindPAT, Name: "p",
		TokenHash: nt.Hash, Prefix: nt.Prefix, Scopes: []string{"read"}, TeamLimited: true}); err == nil {
		t.Error("an unpinned token with team_limited was stored")
	}
	tok := f.limitedToken(t, f.restrictedID, f.orbID)
	other := e.newOrg("elsewhere2", "EL2")
	var otherTeam uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM teams WHERE org_id = $1`, other).Scan(&otherTeam); err != nil {
		t.Fatal(err)
	}
	var tokenID uuid.UUID
	if err := e.pool.QueryRow(ctx, `SELECT id FROM api_tokens WHERE token_hash = $1`, auth.HashToken(tok)).Scan(&tokenID); err != nil {
		t.Fatal(err)
	}
	if err := e.q.InsertTokenTeams(ctx, dbq.InsertTokenTeamsParams{OrgID: e.orgID, TokenID: tokenID, TeamIds: []uuid.UUID{otherTeam}}); err == nil {
		t.Error("a token of org A was limited to a team of org B")
	}
	if err := e.q.InsertTokenTeams(ctx, dbq.InsertTokenTeamsParams{OrgID: other, TokenID: tokenID, TeamIds: []uuid.UUID{otherTeam}}); err == nil {
		t.Error("a token of org A got a row filed under org B")
	}
	testdb.MustExec(t, e.pool, `DELETE FROM api_tokens WHERE id = $1`, tokenID)
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM token_teams WHERE token_id = $1`, tokenID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("token_teams rows after the token went: %d %v", n, err)
	}
}

// TestTokenTeams_RefusesDelivery: a team-limited token, even with every scope,
// cannot set or read the owner's delivery and notification settings: delivery
// follows the owner's access, so it would carry hidden teams out (T67 #10). No
// row is written.
func TestTokenTeams_RefusesDelivery(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	f.limitRestricted(t)
	ctx := context.Background()
	count := func(table string) int {
		var n int
		if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE user_id = $1", f.restrictedID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count("personal_webhooks")
	res := e.do("POST", f.orgPath("/me/webhooks"), f.restricted, map[string]any{
		"name": "evil", "kind": "custom", "url": "https://example.com/hook", "events": []string{"issue.created"}})
	if res.status != http.StatusForbidden || res.errCode(t) != "forbidden" {
		t.Fatalf("POST /me/webhooks: %d %s", res.status, res.body)
	}
	if count("personal_webhooks") != before {
		t.Fatal("a refused webhook left a row")
	}
	for _, c := range [][2]string{
		{"GET", "/me/webhooks"}, {"GET", "/me/push-devices"}, {"PUT", "/me/push-devices/d1"},
		{"GET", "/me/notification-settings"}, {"PUT", "/me/notification-settings"},
		{"PUT", "/me/teams/ORB/follow"}, {"GET", "/notifications"}, {"GET", "/notifications/stream"},
		{"PUT", "/issues/" + f.visible + "/subscription"}, {"GET", "/api/v1/me/preferences"}, {"GET", "/api/v1/me/sessions"},
		{"POST", "/api/v1/me/sessions/revoke-others"}, {"DELETE", "/api/v1/me/sessions/x"},
		// Routes develop added behind refuseAgents / refuseAgentsWith (merge check).
		{"GET", "/views"}, {"POST", "/views"}, {"GET", "/me/views"}, {"GET", "/export"},
		{"GET", "/me/reviews"}, {"GET", "/me/git-accounts"},
	} {
		path := f.orgPath(c[1])
		if strings.HasPrefix(c[1], "/api/") {
			path = c[1]
		}
		if r := e.do(c[0], path, f.restricted, map[string]any{}); r.status != http.StatusForbidden {
			t.Errorf("%s %s: %d %s, want 403", c[0], c[1], r.status, r.body)
		}
	}
	// A wider token of the same user still reaches them.
	wide, _ := e.newToken(f.restrictedID, tokenOpts{})
	e.must(http.StatusOK, e.do("GET", f.orgPath("/me/notification-settings"), wide, nil))
}

// TestTokenTeams_IdempotencyNamespace: keys are stored per user, but a
// team-limited token has its own namespace, so it never replays the stored
// answer of a wider token of the same user.
func TestTokenTeams_IdempotencyNamespace(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var mona uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM users WHERE username = 'mona'`).Scan(&mona); err != nil {
		t.Fatal(err)
	}
	wide, _ := e.newToken(mona, tokenOpts{})
	limited := f.limitedToken(t, mona, f.orbID)
	body := map[string]any{"team": "HID", "title": "idem probe"}
	key := "same-key-1"
	first := e.do("POST", f.orgPath("/issues"), wide, body, "Idempotency-Key", key)
	if first.status != http.StatusCreated {
		t.Fatalf("wide create: %d %s", first.status, first.body)
	}
	// The limited token sends the same method, path, body and key: it must not get the stored 201.
	second := e.do("POST", f.orgPath("/issues"), limited, body, "Idempotency-Key", key)
	if second.status == http.StatusCreated || strings.Contains(string(second.body), "idem probe") {
		t.Fatalf("a limited token replayed a wider token's answer: %d %s", second.status, second.body)
	}
	// Its own key still replays for itself.
	body2 := map[string]any{"team": "ORB", "title": "own replay"}
	a := e.do("POST", f.orgPath("/issues"), limited, body2, "Idempotency-Key", "k2")
	b := e.do("POST", f.orgPath("/issues"), limited, body2, "Idempotency-Key", "k2")
	if a.status != http.StatusCreated || b.status != http.StatusCreated || string(a.body) != string(b.body) {
		t.Fatalf("own replay: %d %s / %d %s", a.status, a.body, b.status, b.body)
	}
}
