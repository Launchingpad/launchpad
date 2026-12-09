package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-265 (decisions-T104): an issue names a delegate, an agent that sees the
// issue's team, next to the assignee.

func (e *env) delegateOf(ident string) string {
	e.t.Helper()
	var is tracker.Issue
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+ident, e.chen, nil)).json(e.t, &is)
	if is.Delegate == nil {
		return ""
	}
	return is.Delegate.Username
}

func TestDelegate_SetClearFilterActivityEvent(t *testing.T) {
	e := newEnv(t)
	const base = "/api/v1/orgs/orbit/issues/"
	is := e.createIssue(e.chen, map[string]any{"title": "delegated", "assignee": "chen", "delegate": "claude"})
	if is.Assignee == nil || is.Assignee.Username != "chen" || is.Delegate == nil || is.Delegate.Username != "claude" {
		t.Fatalf("assignee %v delegate %v", is.Assignee, is.Delegate)
	}
	other := e.createIssue(e.chen, map[string]any{"title": "plain", "assignee": "chen"})
	if e.delegateOf(other.Identifier) != "" {
		t.Fatal("a new issue has no delegate")
	}
	ids := func(tok, q string) []string {
		t.Helper()
		var p page[tracker.Issue]
		e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues?"+q, tok, nil)).json(t, &p)
		out := identifiers(p.Items)
		slices.Sort(out)
		return out
	}
	eq := func(name string, got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) && !(len(got) == 0 && len(want) == 0) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	eq("delegate=claude", ids(e.chen, "delegate=claude"), is.Identifier)
	eq("delegate=none", ids(e.chen, "delegate=none"), other.Identifier)
	eq("delegate=nobody", ids(e.chen, "delegate=nobody"))
	eq("delegate=me, human", ids(e.chen, "delegate=me"))
	eq("delegate=me, agent", ids(e.claude, "delegate=me"), is.Identifier)
	// An agent's "my issues" holds its delegations; a person's holds assignments only.
	eq("assignee=me, agent", ids(e.claude, "assignee=me"), is.Identifier)
	eq("assignee=me, human", ids(e.chen, "assignee=me"), is.Identifier, other.Identifier)

	// Clear, then set again with "me" from the agent's own token; one activity row each.
	e.must(http.StatusOK, e.do("PATCH", base+is.Identifier, e.chen, map[string]any{"delegate": nil}))
	if e.delegateOf(is.Identifier) != "" {
		t.Fatal("delegate not cleared")
	}
	e.must(http.StatusOK, e.do("PATCH", base+is.Identifier, e.claude, map[string]any{"delegate": "me"}))
	if e.delegateOf(is.Identifier) != "claude" {
		t.Fatal("delegate me not set")
	}
	// The same value again records nothing.
	e.must(http.StatusOK, e.do("PATCH", base+is.Identifier, e.chen, map[string]any{"delegate": "claude"}))
	acts := e.activity(base + is.Identifier + "/activity").Items
	n := 0
	for _, a := range acts {
		if a.Kind == "delegate" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("%d delegate rows, want 2: %v", n, actKinds(acts))
	}
	// The event names ids and the changed field.
	evs := e.eventsOfType(e.chen, "issue.updated")
	last := evs[len(evs)-1]
	var pl map[string]any
	if err := json.Unmarshal(last.Payload, &pl); err != nil {
		t.Fatal(err)
	}
	if ch, _ := pl["changes"].([]any); len(ch) != 1 || ch[0] != "delegate" || pl["delegateId"] == nil || pl["fromDelegateId"] != nil {
		t.Fatalf("payload %v", pl)
	}
	if strings.Contains(string(last.Payload), "claude") {
		t.Fatalf("the payload holds a name: %s", last.Payload)
	}

	// A bulk update takes the delegate too.
	res, _ := e.bulk(e.chen, []string{other.Identifier}, map[string]any{"delegate": "claude"})
	if len(res.Items) != 1 || res.Items[0].Status != tracker.BatchUpdated || e.delegateOf(other.Identifier) != "claude" {
		t.Fatalf("bulk: %+v", res.Items)
	}
}

func TestDelegate_Refusals(t *testing.T) {
	a := newAccessEnv(t)
	e := a.env
	const base = "/api/v1/orgs/orbit/issues/"
	bad := func(name string, body map[string]any) {
		t.Helper()
		if r := e.do("PATCH", base+a.orbIss.Identifier, e.chen, body); r.status != http.StatusBadRequest || !strings.Contains(string(r.body), "validation_failed") {
			t.Errorf("%s: %d %s, want 400 validation_failed", name, r.status, r.body)
		}
		if got := e.delegateOf(a.orbIss.Identifier); got != "" {
			t.Errorf("%s: delegate is %q", name, got)
		}
	}
	// One text for every refusal, so a caller cannot tell a person, an unknown name or an agent of
	// another team from each other (T104 #2).
	refusal := func(body map[string]any) string {
		t.Helper()
		r := e.do("PATCH", base+a.orbIss.Identifier, e.chen, body)
		var er struct{ Error string }
		_ = json.Unmarshal(r.body, &er)
		return strings.NewReplacer("rita", "X", "nobody", "X", "orb-bot", "X").Replace(er.Error)
	}
	bad("a person", map[string]any{"delegate": "rita"})
	bad("an unknown user", map[string]any{"delegate": "nobody"})
	bad("me as a human", map[string]any{"delegate": "me"})

	// Another org's agent is 400 (a body reference), as an unknown name.
	org2 := e.newOrg("other", "OTH")
	ag := e.newUser("outsider")
	testdb.MustExec(t, e.pool, `UPDATE users SET is_agent = true WHERE id = $1`, ag.ID)
	e.addMember(org2, ag.ID, "member")
	bad("another org's agent", map[string]any{"delegate": "outsider"})
	if r := e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "ORB", "title": "x", "delegate": "outsider"}); r.status != http.StatusBadRequest {
		t.Errorf("create with another org's agent: %d", r.status)
	}
	// The other org's token sees nothing of this org's issue (cross-org 404).
	tok, _ := e.newToken(ag.ID, tokenOpts{pin: &org2})
	if r := e.do("PATCH", base+a.orbIss.Identifier, tok, map[string]any{"delegate": nil}); r.status != http.StatusNotFound && r.status != http.StatusForbidden {
		t.Errorf("cross-org PATCH: %d", r.status)
	}

	// An agent that does not see the issue's team is refused; one that does is accepted.
	var m tracker.Member
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen,
		map[string]any{"username": "orb-bot", "name": "Orb Bot", "teamAccess": "selected", "teams": []string{testdb.TeamKey}})).json(t, &m)
	if r := e.do("PATCH", base+a.hidIssue.Identifier, e.chen, map[string]any{"delegate": "orb-bot"}); r.status != http.StatusBadRequest {
		t.Errorf("an agent without the team: %d %s", r.status, r.body)
	}
	if r := e.do("POST", "/api/v1/orgs/orbit/issues", e.chen, map[string]any{"team": "HID", "title": "x", "delegate": "orb-bot"}); r.status != http.StatusBadRequest {
		t.Errorf("create for an agent without the team: %d", r.status)
	}
	if r := e.do("PATCH", base+a.hidIssue.Identifier, e.chen, map[string]any{"delegate": "orb-bot"}); r.status != http.StatusBadRequest {
		t.Errorf("hidden-team agent: %d", r.status)
	}
	hiddenText := func() string {
		r := e.do("PATCH", base+a.hidIssue.Identifier, e.chen, map[string]any{"delegate": "orb-bot"})
		var er struct{ Error string }
		_ = json.Unmarshal(r.body, &er)
		return strings.ReplaceAll(er.Error, "orb-bot", "X")
	}
	if u, h := refusal(map[string]any{"delegate": "nobody"}), hiddenText(); u != h || u == "" {
		t.Errorf("an unknown name and an agent without the team differ: %q vs %q", u, h)
	}
	e.must(http.StatusOK, e.do("PATCH", base+a.orbIss.Identifier, e.chen, map[string]any{"delegate": "orb-bot"}))

	// A member who cannot see the hidden team gets 404 for its issue, as for any write (T20).
	if r := e.do("PATCH", base+a.hidIssue.Identifier, a.ritaTok, map[string]any{"delegate": "claude"}); r.status != http.StatusOK {
		// rita is an all-teams member here: restrict her first.
		t.Fatalf("setup: %d", r.status)
	}
	a.set("rita", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}})
	if r := e.do("PATCH", base+a.hidIssue.Identifier, a.ritaTok, map[string]any{"delegate": nil}); r.status != http.StatusNotFound {
		t.Errorf("hidden issue: %d, want 404", r.status)
	}
	if r := e.do("GET", "/api/v1/orgs/orbit/issues?delegate=claude", a.ritaTok, nil); r.status != http.StatusOK || strings.Contains(string(r.body), a.hidIssue.Identifier) {
		t.Errorf("the delegate filter shows the hidden issue: %d %s", r.status, r.body)
	}
}

// Losing a team clears the agent's delegations in it (T104 #6), with activity and an event.
func TestDelegate_ClearedWhenAgentLosesTeam(t *testing.T) {
	a := newAccessEnv(t)
	e := a.env
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+a.hidIssue.Identifier, e.chen, map[string]any{"delegate": "claude"}))
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+a.orbIss.Identifier, e.chen, map[string]any{"delegate": "claude"}))
	a.set("claude", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}})
	if got := e.delegateOf(a.hidIssue.Identifier); got != "" {
		t.Errorf("hidden issue delegate %q, want none", got)
	}
	if got := e.delegateOf(a.orbIss.Identifier); got != "claude" {
		t.Errorf("visible issue delegate %q, want claude", got)
	}
	acts := e.activity("/api/v1/orgs/orbit/issues/" + a.hidIssue.Identifier + "/activity").Items
	if actKinds(acts)["delegate"] != 2 { // set, then cleared by the access change
		t.Errorf("activity %v", actKinds(acts))
	}
	last := acts[len(acts)-1]
	if last.Kind != "delegate" || last.Source != "system" || last.To != nil && string(last.To) != "null" {
		t.Errorf("last activity %+v", last)
	}
}

// Deleting an agent clears its delegations (the foreign key), and the issue stays.
func TestDelegate_AgentDeleteClears(t *testing.T) {
	e := newEnv(t)
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/agents", e.chen, map[string]any{"username": "temp-bot", "name": "Temp"}))
	is := e.createIssue(e.chen, map[string]any{"title": "d", "delegate": "temp-bot"})
	e.must(http.StatusNoContent, e.do("DELETE", "/api/v1/orgs/orbit/agents/temp-bot", e.chen, nil))
	if got := e.delegateOf(is.Identifier); got != "" {
		t.Fatalf("delegate %q after the agent was deleted", got)
	}
}

// A dry run of the team access setter rolls back the delegate cleanup with the rest (T104 #6).
func TestDelegate_DryRunKeepsTheDelegation(t *testing.T) {
	a := newAccessEnv(t)
	e := a.env
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+a.hidIssue.Identifier, e.chen, map[string]any{"delegate": "claude"}))
	e.must(http.StatusOK, a.put(e.chen, "claude", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}}, "?dryRun=true"))
	if got := e.delegateOf(a.hidIssue.Identifier); got != "claude" {
		t.Fatalf("a dry run changed the delegate: %q", got)
	}
	if n := actKinds(e.activity("/api/v1/orgs/orbit/issues/" + a.hidIssue.Identifier + "/activity").Items)["delegate"]; n != 1 {
		t.Fatalf("a dry run left %d delegate rows, want 1", n)
	}
}

// The git workflow move rewrites the issue and keeps its delegate (T104 #7).
func TestDelegate_GitWorkflowMoveKeepsIt(t *testing.T) {
	e := newEnv(t)
	e.glSetup("orbit", e.chen)
	st := e.gwStates("orbit", "ORB")
	e.gwPut(gwRule("closed", idp(st["Canceled"])))
	named := e.createIssue(e.chen, map[string]any{"title": "named", "delegate": "claude"})
	e.setState(named.Identifier, "In Progress")
	e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_open.json", naming(named.Identifier, ""))), http.StatusOK)
	e.setState(named.Identifier, "In Progress")
	out := e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_close.json", naming(named.Identifier, ""))), http.StatusOK)
	if len(out.Moved) != 1 {
		t.Fatalf("close moved %v, want the issue", out.Moved)
	}
	if got := e.delegateOf(named.Identifier); got != "claude" {
		t.Fatalf("the git move dropped the delegate: %q", got)
	}
}

// LAUN-389 (T104 #17): a team move keeps the delegate only while it sees the
// target team.
func TestDelegate_MoveClearsWhenTargetTeamHidden(t *testing.T) {
	a := newAccessEnv(t)
	e := a.env
	a.set("claude", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}})
	blind := a.orbIss.Identifier
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+blind, e.chen, map[string]any{"delegate": "claude"}))
	res, r := e.moveIssue(e.chen, blind, map[string]any{"team": "HID"})
	e.must(http.StatusOK, r)
	if res.Issue.Delegate != nil {
		t.Errorf("delegate %v after a move to a team it cannot see", res.Issue.Delegate)
	}
	acts := e.activity("/api/v1/orgs/orbit/issues/" + res.Issue.Identifier + "/activity").Items
	if actKinds(acts)["delegate"] != 2 { // set, then cleared by the move
		t.Errorf("activity %v", actKinds(acts))
	}
	// A delegate that sees both teams keeps the delegation across a move.
	a.set("claude", map[string]any{"teamAccess": "all"})
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+res.Issue.Identifier, e.chen, map[string]any{"delegate": "claude"}))
	res, r = e.moveIssue(e.chen, res.Issue.Identifier, map[string]any{"team": testdb.TeamKey})
	e.must(http.StatusOK, r)
	if res.Issue.Delegate == nil || res.Issue.Delegate.Username != "claude" {
		t.Errorf("delegate %v, want claude kept", res.Issue.Delegate)
	}
	// And a move to a team in a selected agent's list keeps it too.
	a.set("claude", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey}})
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+res.Issue.Identifier, e.chen, map[string]any{"delegate": "claude"}))
	e.mvTeam("WEB")
	a.set("claude", map[string]any{"teamAccess": "selected", "teams": []string{testdb.TeamKey, "WEB"}})
	res, r = e.moveIssue(e.chen, res.Issue.Identifier, map[string]any{"team": "WEB"})
	e.must(http.StatusOK, r)
	if res.Issue.Delegate == nil {
		t.Errorf("a selected agent with the target team in its list lost the delegate")
	}
}
