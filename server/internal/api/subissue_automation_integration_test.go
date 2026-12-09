package api

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-259 (decisions-T74-subissue-automation.md): the two per-team switches
// that close a parent with its sub-issues and the sub-issues with their
// parent.

func (e *env) saSwitch(team string, parent, children bool) {
	e.t.Helper()
	e.must(http.StatusOK, e.do("PATCH", O+"/teams/"+team, e.chen,
		map[string]any{"autoCloseParent": parent, "autoCloseChildren": children}))
}

func (e *env) saMove(token, ident, state string) {
	e.t.Helper()
	e.must(http.StatusOK, e.do("PATCH", O+"/issues/"+ident, token, map[string]any{"state": state}))
}

func (e *env) saState(ident string) string { return e.issueFull(ident).State.Name }

func (e *env) saSub(parent tracker.Issue, title string) tracker.Issue {
	e.t.Helper()
	return e.createIssue(e.chen, map[string]any{"title": title, "parent": parent.Identifier})
}

// systemMoves counts the history rows the automation wrote for an issue.
func (e *env) systemMoves(id uuid.UUID) int {
	return e.count(`SELECT count(*) FROM issue_state_changes WHERE issue_id = $1 AND source = 'system' AND actor_id IS NULL`, id)
}

func TestSubIssueAutomation_Settings(t *testing.T) {
	e := newEnv(t)
	var tm tracker.Team
	e.must(http.StatusOK, e.do("GET", O+"/teams/ORB", e.chen, nil)).json(t, &tm)
	if tm.AutoCloseParent || tm.AutoCloseChildren {
		t.Fatalf("defaults must be off: %+v", tm)
	}
	// Admin scope only; null is refused.
	expectCode(t, e.do("PATCH", O+"/teams/ORB", e.claude, map[string]any{"autoCloseParent": true}), 403, "insufficient_scope")
	expectCode(t, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoCloseParent": nil}), 400, "validation_failed")
	before := e.eventCount("team.updated")
	e.must(http.StatusOK, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoCloseParent": true})).json(t, &tm)
	if !tm.AutoCloseParent || tm.AutoCloseChildren {
		t.Fatalf("team %+v", tm)
	}
	if e.eventCount("team.updated") != before+1 ||
		e.count(`SELECT count(*) FROM events WHERE type = 'team.updated' AND payload->'changes' ? 'autoCloseParent'`) != 1 {
		t.Fatal("want one team.updated naming autoCloseParent")
	}
	// The same value: no event.
	e.must(http.StatusOK, e.do("PATCH", O+"/teams/ORB", e.chen, map[string]any{"autoCloseParent": true}))
	if e.eventCount("team.updated") != before+1 {
		t.Fatal("event for a no-op")
	}
}

func TestSubIssueAutomation_CrossOrg(t *testing.T) {
	e := newEnv(t)
	e.newOrg("acme", "ACM")
	r := e.do("PATCH", "/api/v1/orgs/acme/teams/ACM", e.chen, map[string]any{"autoCloseParent": true})
	if r.status != http.StatusNotFound && r.status != http.StatusForbidden {
		t.Fatalf("status %d: %s", r.status, r.body)
	}
	if e.count(`SELECT count(*) FROM teams WHERE key = 'ACM' AND auto_close_parent`) != 0 {
		t.Fatal("another org's team changed")
	}
}

func TestSubIssueAutomation_CloseParent(t *testing.T) {
	e := newEnv(t)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	a, b := e.saSub(p, "a"), e.saSub(p, "b")

	// Off by default: nothing moves.
	e.saMove(e.chen, a.Identifier, "Done")
	e.saMove(e.chen, b.Identifier, "Done")
	if got := e.saState(p.Identifier); got == "Done" {
		t.Fatalf("switch off, parent %q", got)
	}
	e.saMove(e.chen, a.Identifier, "Todo")
	e.saMove(e.chen, b.Identifier, "Todo")

	e.saSwitch("ORB", true, false)
	e.saMove(e.chen, a.Identifier, "Done")
	if got := e.saState(p.Identifier); got == "Done" {
		t.Fatalf("one sub-issue still open, parent %q", got)
	}
	before := e.issueFull(p.Identifier).Version
	e.saMove(e.chen, b.Identifier, "Done")
	got := e.issueFull(p.Identifier)
	if got.State.Name != "Done" || got.CompletedAt == nil || got.Version != before+1 {
		t.Fatalf("parent %q completedAt %v version %d (was %d)", got.State.Name, got.CompletedAt, got.Version, before)
	}
	last := got.StateHistory[len(got.StateHistory)-1]
	if last.Source != "system" || last.Actor != nil {
		t.Fatalf("history %+v, want system with no actor", last)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND entity_id = $1
		AND actor_id IS NULL AND payload->>'source' = 'system' AND payload->>'automation' = 'closeParent'`, p.ID); n != 1 {
		t.Fatalf("automation events = %d, want 1", n)
	}
	// A reopened sub-issue does not reopen the parent, and a second Done does not move it again.
	e.saMove(e.chen, b.Identifier, "Todo")
	e.saMove(e.chen, b.Identifier, "Done")
	if e.systemMoves(p.ID) != 1 {
		t.Fatalf("system moves = %d, want 1 (parent already done)", e.systemMoves(p.ID))
	}

	// All canceled: nothing was done, the parent stays. One done and one canceled: it closes.
	q := e.createIssue(e.chen, map[string]any{"title": "parent 2"})
	c, d := e.saSub(q, "c"), e.saSub(q, "d")
	e.saMove(e.chen, c.Identifier, "Canceled")
	e.saMove(e.chen, d.Identifier, "Canceled")
	if got := e.saState(q.Identifier); got == "Done" || got == "Canceled" {
		t.Fatalf("all canceled, parent %q", got)
	}
	e.saMove(e.chen, d.Identifier, "Todo")
	e.saMove(e.chen, d.Identifier, "Done")
	if got := e.saState(q.Identifier); got != "Done" {
		t.Fatalf("one done one canceled, parent %q", got)
	}
}

func TestSubIssueAutomation_CloseChildren(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", false, true)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	a, b := e.saSub(p, "a"), e.saSub(p, "b")
	g := e.saSub(a, "grandchild")
	e.saMove(e.chen, b.Identifier, "Canceled")

	e.saMove(e.chen, p.Identifier, "Done")
	for _, x := range []tracker.Issue{a, g} {
		if got := e.issueFull(x.Identifier); got.State.Name != "Done" || e.systemMoves(x.ID) != 1 {
			t.Fatalf("%s: %q, system moves %d", x.Identifier, got.State.Name, e.systemMoves(x.ID))
		}
	}
	if got := e.saState(b.Identifier); got != "Canceled" || e.systemMoves(b.ID) != 0 {
		t.Fatalf("a closed sub-issue moved: %q", got)
	}
	// The parent has only its own move: nothing came back up.
	if e.systemMoves(p.ID) != 0 || e.issueFull(p.Identifier).Version != 2 {
		t.Fatalf("parent re-triggered: system %d version %d", e.systemMoves(p.ID), e.issueFull(p.Identifier).Version)
	}

	// A canceled parent cancels its open sub-issues.
	q := e.createIssue(e.chen, map[string]any{"title": "parent 2"})
	c := e.saSub(q, "c")
	e.saMove(e.chen, q.Identifier, "Canceled")
	if got := e.saState(c.Identifier); got != "Canceled" {
		t.Fatalf("sub-issue of a canceled parent: %q", got)
	}
}

// Both switches on: a chain closes upward once, a parent closes downward once,
// and nothing moves twice.
func TestSubIssueAutomation_NoLoops(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", true, true)
	root := e.createIssue(e.chen, map[string]any{"title": "root"})
	mid := e.saSub(root, "mid")
	leaf := e.saSub(mid, "leaf")
	other := e.saSub(root, "other")

	e.saMove(e.chen, leaf.Identifier, "Done") // up: mid done; root has an open sub-issue
	if e.saState(mid.Identifier) != "Done" || e.saState(root.Identifier) == "Done" {
		t.Fatalf("mid %q root %q", e.saState(mid.Identifier), e.saState(root.Identifier))
	}
	e.saMove(e.chen, other.Identifier, "Done") // up: root done
	if e.saState(root.Identifier) != "Done" {
		t.Fatalf("root %q", e.saState(root.Identifier))
	}
	for _, x := range []tracker.Issue{mid, root} {
		if e.systemMoves(x.ID) != 1 {
			t.Fatalf("%s system moves %d, want 1", x.Identifier, e.systemMoves(x.ID))
		}
	}
	for _, x := range []tracker.Issue{leaf, other} {
		if e.systemMoves(x.ID) != 0 {
			t.Fatalf("%s moved by the system", x.Identifier)
		}
	}

	// Down with both on: the sub-issues close, none of them closes the parent a second time.
	r2 := e.createIssue(e.chen, map[string]any{"title": "root 2"})
	k1, k2 := e.saSub(r2, "k1"), e.saSub(r2, "k2")
	e.saMove(e.chen, r2.Identifier, "Done")
	if e.saState(k1.Identifier) != "Done" || e.saState(k2.Identifier) != "Done" || e.systemMoves(r2.ID) != 0 {
		t.Fatal("down cascade wrong")
	}
	if e.issueFull(r2.Identifier).Version != 2 {
		t.Fatalf("parent version %d, want 2", e.issueFull(r2.Identifier).Version)
	}
}

func TestSubIssueAutomation_Caps(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", false, true)
	root := e.createIssue(e.chen, map[string]any{"title": "root"})
	chain := []tracker.Issue{root}
	for i := 1; i <= tracker.MaxCascadeDepth+2; i++ {
		chain = append(chain, e.saSub(chain[i-1], fmt.Sprintf("level %d", i)))
	}
	e.saMove(e.chen, root.Identifier, "Done")
	for i, x := range chain {
		want := "Done"
		if i > tracker.MaxCascadeDepth {
			want = "Backlog"
		}
		if got := e.saState(x.Identifier); i > 0 && got != want {
			t.Fatalf("level %d: %q, want %q", i, got, want)
		}
	}
	// The events of a capped cascade say so; those of a whole one do not.
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND payload->>'automation' = 'closeChildren' AND payload->>'capped' = 'true'`); n != tracker.MaxCascadeDepth {
		t.Fatalf("capped events = %d, want %d", n, tracker.MaxCascadeDepth)
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND payload->>'automationActor' = $1`, e.chenID().String()); n != tracker.MaxCascadeDepth {
		t.Fatalf("automationActor events = %d, want %d", n, tracker.MaxCascadeDepth)
	}
}

func (e *env) chenID() uuid.UUID { return e.user("chen").ID }

// The move cap is exactly MaxCascadeMoves.
func TestSubIssueAutomation_MoveCap(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", false, true)
	root := e.createIssue(e.chen, map[string]any{"title": "root"})
	extra := 5
	for i := 0; i < tracker.MaxCascadeMoves+extra; i++ {
		e.saSub(root, fmt.Sprintf("kid %d", i))
	}
	e.saMove(e.chen, root.Identifier, "Done")
	if n := e.count(`SELECT count(*) FROM issue_state_changes WHERE source = 'system'`); n != tracker.MaxCascadeMoves {
		t.Fatalf("system moves = %d, want %d", n, tracker.MaxCascadeMoves)
	}
	if n := e.count(`SELECT count(*) FROM issues WHERE parent_id = $1 AND completed_at IS NULL`, root.ID); n != extra {
		t.Fatalf("open sub-issues = %d, want %d", n, extra)
	}
}

// The last two sub-issues are closed at once: the parent closes exactly once.
func TestSubIssueAutomation_Race(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", true, false)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	a, b := e.saSub(p, "a"), e.saSub(p, "b")
	var wg sync.WaitGroup
	statuses := make([]int, 2)
	for i, x := range []tracker.Issue{a, b} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = e.do("PATCH", O+"/issues/"+x.Identifier, e.chen, map[string]any{"state": "Done"}).status
		}()
	}
	wg.Wait()
	if statuses[0] != http.StatusOK || statuses[1] != http.StatusOK {
		t.Fatalf("statuses %v", statuses)
	}
	if e.saState(p.Identifier) != "Done" || e.systemMoves(p.ID) != 1 {
		t.Fatalf("parent %q, system moves %d, want Done and 1", e.saState(p.Identifier), e.systemMoves(p.ID))
	}
}

// An archived sub-issue neither blocks the parent nor is moved with it.
func TestSubIssueAutomation_Archived(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", true, true)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	a, old := e.saSub(p, "a"), e.saSub(p, "archived")
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET archived_at = now() WHERE id = $1`, old.ID); err != nil {
		t.Fatal(err)
	}
	e.saMove(e.chen, a.Identifier, "Done")
	if e.saState(p.Identifier) != "Done" {
		t.Fatalf("an archived open sub-issue blocked the parent: %q", e.saState(p.Identifier))
	}
	q := e.createIssue(e.chen, map[string]any{"title": "parent 2"})
	o2 := e.saSub(q, "archived 2")
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET archived_at = now() WHERE id = $1`, o2.ID); err != nil {
		t.Fatal(err)
	}
	e.saMove(e.chen, q.Identifier, "Done")
	if e.systemMoves(o2.ID) != 0 || e.saState(old.Identifier) == "Done" {
		t.Fatal("an archived sub-issue was moved")
	}
}

// A sub-issue of another team does not count: the same-team parent closes.
func TestSubIssueAutomation_OtherTeamChild(t *testing.T) {
	e := newEnv(t)
	e.mkTeam("OTH")
	e.saSwitch("ORB", true, false)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	v := e.saSub(p, "same team")
	foreign := e.createIssue(e.chen, map[string]any{"title": "other team", "team": "OTH", "parent": p.Identifier})
	e.saMove(e.chen, v.Identifier, "Done")
	if e.saState(p.Identifier) != "Done" {
		t.Fatalf("parent %q, want Done (the other team's open sub-issue is not counted)", e.saState(p.Identifier))
	}
	if e.systemMoves(foreign.ID) != 0 {
		t.Fatal("the other team's sub-issue moved")
	}
}

// A team with no (live) state of the needed kind moves nothing and fails nothing.
func TestSubIssueAutomation_NoStateOfKind(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", false, true)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	c := e.saSub(p, "child")
	// A state cannot be chosen once archived, so a trigger archives the
	// team's canceled states in the same transaction as the parent's move:
	// the cascade then finds no live state of that kind.
	if _, err := e.pool.Exec(context.Background(), `
		CREATE FUNCTION test_archive_canceled() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			UPDATE workflow_states SET archived_at = now() WHERE team_id = NEW.team_id AND type = 'canceled' AND id <> NEW.state_id;
			UPDATE workflow_states SET archived_at = now() WHERE id = NEW.state_id;
			RETURN NEW;
		END $$;
		CREATE TRIGGER test_archive_canceled AFTER UPDATE OF state_id ON issues
			FOR EACH ROW WHEN (NEW.canceled_at IS NOT NULL AND OLD.state_id <> NEW.state_id)
			EXECUTE FUNCTION test_archive_canceled()`); err != nil {
		t.Fatal(err)
	}
	e.saMove(e.chen, p.Identifier, "Canceled")
	if got := e.saState(c.Identifier); got != "Backlog" || e.systemMoves(c.ID) != 0 {
		t.Fatalf("child %q, system moves %d", got, e.systemMoves(c.ID))
	}
}

// The bulk update goes through the same write: the parent closes once.
func TestSubIssueAutomation_BulkUpdate(t *testing.T) {
	e := newEnv(t)
	e.saSwitch("ORB", true, false)
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	a, b := e.saSub(p, "a"), e.saSub(p, "b")
	e.must(http.StatusOK, e.do("POST", O+"/issues/bulk-update", e.chen,
		map[string]any{"issues": []string{a.Identifier, b.Identifier}, "changes": map[string]any{"state": "Done"}}))
	if e.saState(p.Identifier) != "Done" || e.systemMoves(p.ID) != 1 {
		t.Fatalf("parent %q, system moves %d", e.saState(p.Identifier), e.systemMoves(p.ID))
	}
}

// A sub-issue or parent of another team never takes part and is never
// revealed: a restricted member who cannot see team HID closes an ORB parent
// although its HID sub-issue is open, and an ORB parent's HID sub-issue stays.
func TestSubIssueAutomation_HiddenTeam(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	e.saSwitch("ORB", true, true)
	hidState := func(ident string) string {
		var is tracker.Issue
		e.must(http.StatusOK, e.do("GET", O+"/issues/"+ident, e.chen, nil)).json(t, &is)
		return is.State.Name
	}
	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	vis := e.saSub(p, "visible child")
	hid := e.createIssue(e.chen, map[string]any{"title": "hidden child", "team": "HID", "parent": p.Identifier})

	// Down: the restricted member closes the parent; the hidden sub-issue stays.
	// (A parent of one team with a child of another is allowed by the API.)
	e.saMove(f.restricted, p.Identifier, "Done")
	if got := e.saState(vis.Identifier); got != "Done" {
		t.Fatalf("visible child %q", got)
	}
	if got := hidState(hid.Identifier); got == "Done" || e.systemMoves(hid.ID) != 0 {
		t.Fatalf("hidden child moved: %q", got)
	}

	// Up: the hidden child does not count against the parent either.
	q := e.createIssue(e.chen, map[string]any{"title": "parent 2"})
	v2 := e.saSub(q, "visible child 2")
	e.createIssue(e.chen, map[string]any{"title": "hidden open child", "team": "HID", "parent": q.Identifier})
	e.saMove(f.restricted, v2.Identifier, "Done")
	if got := e.saState(q.Identifier); got != "Done" {
		t.Fatalf("parent %q: a hidden open child must not be read", got)
	}

	// A parent of another team is left alone, whatever its switches say.
	e.saSwitch("HID", true, true)
	hp := e.createIssue(e.chen, map[string]any{"title": "hidden parent", "team": "HID"})
	oc := e.createIssue(e.chen, map[string]any{"title": "orb child of hidden", "parent": hp.Identifier})
	e.saMove(f.restricted, oc.Identifier, "Done")
	if got := hidState(hp.Identifier); got == "Done" || e.systemMoves(hp.ID) != 0 {
		t.Fatalf("a parent of another team moved: %q", got)
	}
}

// A move made by a git event (T44 rules) runs the automation too.
func TestSubIssueAutomation_GitMove(t *testing.T) {
	e := newEnv(t)
	e.glSetup("orbit", e.chen)
	st := e.gwStates("orbit", "ORB")
	e.gwPut(gwRule("merged", idp(st["Done"])))
	e.saSwitch("ORB", true, false)

	p := e.createIssue(e.chen, map[string]any{"title": "parent"})
	c := e.saSub(p, "child")
	e.setState(c.Identifier, "In Review")
	e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_open.json", naming(c.Identifier, ""))), http.StatusOK)
	e.hookResult(e.hook("orbit", glSecret, uuid.NewString(), glFixture(t, "mr_merge.json", naming(c.Identifier, ""))), http.StatusOK)
	if got := e.saState(c.Identifier); got != "Done" {
		t.Fatalf("child %q", got)
	}
	got := e.issueFull(p.Identifier)
	if got.State.Name != "Done" || e.systemMoves(p.ID) != 1 {
		t.Fatalf("parent %q, system moves %d", got.State.Name, e.systemMoves(p.ID))
	}
	if n := e.count(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND entity_id = $1 AND payload->>'automation' = 'closeParent'`, p.ID); n != 1 {
		t.Fatalf("parent events %d", n)
	}
}
