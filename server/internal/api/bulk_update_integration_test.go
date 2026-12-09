package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-345: POST /issues/bulk-update.

func bulkBody(issues []string, changes map[string]any) map[string]any {
	return map[string]any{"issues": issues, "changes": changes}
}

func (e *env) bulk(token string, issues []string, changes map[string]any, headers ...string) (tracker.BatchUpdateResult, resp) {
	e.t.Helper()
	r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-update", token, bulkBody(issues, changes), headers...)
	var out tracker.BatchUpdateResult
	if r.status == http.StatusOK {
		r.json(e.t, &out)
	}
	return out, r
}

// A partial failure: the good issues are updated, the others say why, in request order.
func TestBulkUpdate_PartialFailure(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	b := e.createIssue(e.chen, map[string]any{"title": "b"})
	before := e.countEvents("issue.updated")

	res, r := e.bulk(e.chen, []string{a.Identifier, "ORB-999", b.ID.String()}, map[string]any{"priority": 2, "assignee": "me"})
	if r.status != http.StatusOK {
		t.Fatalf("status %d %s", r.status, r.body)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items %d", len(res.Items))
	}
	if it := res.Items[0]; it.Status != tracker.BatchUpdated || it.Issue == nil || it.Issue.Priority != 2 || it.Ref != a.Identifier {
		t.Errorf("item 0: %+v", it)
	}
	if it := res.Items[1]; it.Status != tracker.BatchFailed || it.Code != "not_found" || it.Issue != nil || it.Ref != "ORB-999" {
		t.Errorf("item 1: %+v", it)
	}
	if it := res.Items[2]; it.Status != tracker.BatchUpdated || it.Issue == nil || it.Issue.Assignee == nil {
		t.Errorf("item 2: %+v", it)
	}
	// One issue.updated event per changed issue, as the single PATCH writes.
	if n := e.countEvents("issue.updated") - before; n != 2 {
		t.Errorf("events: %d, want 2", n)
	}
	// The change is the one the single PATCH makes (read back).
	var got tracker.Issue
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+b.Identifier, e.chen, nil)).json(t, &got)
	if got.Priority != 2 || got.Version != b.Version+1 {
		t.Errorf("issue b: priority %d version %d", got.Priority, got.Version)
	}
	// An issue the change does not alter is "updated" and writes no event.
	before = e.countEvents("issue.updated")
	res, _ = e.bulk(e.chen, []string{a.Identifier}, map[string]any{"priority": 2})
	if res.Items[0].Status != tracker.BatchUpdated || e.countEvents("issue.updated") != before {
		t.Errorf("no-op: %+v, events %d", res.Items[0], e.countEvents("issue.updated")-before)
	}
}

// A bad value for one issue (a state of another team) fails that issue only.
func TestBulkUpdate_BadValueIsPerIssue(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	res, r := e.bulk(e.chen, []string{a.Identifier}, map[string]any{"state": "no-such-state"})
	if r.status != http.StatusOK || res.Items[0].Status != tracker.BatchFailed || res.Items[0].Code != "validation_failed" {
		t.Fatalf("%d %s", r.status, r.body)
	}
	// A state of another team: the code the single PATCH answers.
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/orbit/teams", e.chen, map[string]any{"key": "WEB", "name": "Web"}))
	var other string
	if err := e.pool.QueryRow(context.Background(), `SELECT s.id::text FROM workflow_states s JOIN teams t ON t.org_id = s.org_id AND t.id = s.team_id
		WHERE t.org_id = $1 AND t.key = 'WEB' ORDER BY s.position LIMIT 1`, e.orgID).Scan(&other); err != nil {
		t.Fatal(err)
	}
	single := e.do("PATCH", "/api/v1/orgs/orbit/issues/"+a.Identifier, e.chen, map[string]any{"state": other})
	res, _ = e.bulk(e.chen, []string{a.Identifier}, map[string]any{"state": other})
	if single.status == http.StatusOK || res.Items[0].Status != tracker.BatchFailed || res.Items[0].Code != single.errCode(t) {
		t.Errorf("other team's state: PATCH %d %s, bulk %+v", single.status, single.body, res.Items[0])
	}
	// priority null is refused for the whole request, as a bad field.
	if r := e.do("POST", "/api/v1/orgs/orbit/issues/bulk-update", e.chen, map[string]any{"issues": []string{a.Identifier}, "changes": map[string]any{"priority": nil}}); r.status != http.StatusBadRequest {
		t.Errorf("priority null: %d %s", r.status, r.body)
	}
}

func (e *env) bulkIssue(ref string) tracker.Issue {
	e.t.Helper()
	var is tracker.Issue
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/orbit/issues/"+ref+"?include=stateHistory", e.chen, nil)).json(e.t, &is)
	return is
}

// Each change kind succeeds through the batch.
func TestBulkUpdate_ChangesApply(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a", "state": "Todo"})
	b := e.createIssue(e.chen, map[string]any{"title": "b", "state": "Todo", "assignee": "chen"})
	ids := []string{a.Identifier, b.Identifier}

	// A Done-kind state: history row, completedAt, one event per issue.
	before := e.countEvents("issue.updated")
	res, r := e.bulk(e.chen, ids, map[string]any{"state": "Done"})
	if r.status != http.StatusOK {
		t.Fatalf("%d %s", r.status, r.body)
	}
	for i, it := range res.Items {
		if it.Status != tracker.BatchUpdated || it.Issue.State.Name != "Done" || it.Issue.CompletedAt == nil {
			t.Errorf("done item %d: %+v", i, it)
		}
		full := e.bulkIssue(ids[i])
		if n := len(full.StateHistory); n < 2 || full.StateHistory[len(full.StateHistory)-1].ToStateName != "Done" {
			t.Errorf("state history of %s: %+v", ids[i], full.StateHistory)
		}
	}
	if n := e.countEvents("issue.updated") - before; n != 2 {
		t.Errorf("state events: %d, want 2", n)
	}

	// labels (replace), then addLabels and removeLabels.
	l1 := e.mkLabel(e.chen, map[string]any{"name": "one"})
	l2 := e.mkLabel(e.chen, map[string]any{"name": "two"})
	res, _ = e.bulk(e.chen, ids, map[string]any{"labels": []string{l1.ID.String()}})
	for i, it := range res.Items {
		if it.Status != tracker.BatchUpdated || len(it.Issue.Labels) != 1 || it.Issue.Labels[0].Name != "one" {
			t.Errorf("labels item %d: %+v", i, it)
		}
	}
	res, _ = e.bulk(e.chen, ids, map[string]any{"addLabels": []string{"two"}, "removeLabels": []string{"one"}})
	for i, it := range res.Items {
		if it.Status != tracker.BatchUpdated || len(it.Issue.Labels) != 1 || it.Issue.Labels[0].ID != l2.ID {
			t.Errorf("add/remove item %d: %+v", i, it)
		}
	}

	// cycleId.
	var cycle uuid.UUID
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		SELECT $1, id, 1, now(), now() + interval '7 days' FROM teams WHERE org_id = $1 AND key = 'ORB' RETURNING id`, e.orgID).Scan(&cycle); err != nil {
		t.Fatal(err)
	}
	res, _ = e.bulk(e.chen, ids, map[string]any{"cycleId": cycle})
	for i, it := range res.Items {
		if it.Status != tracker.BatchUpdated || it.Issue.CycleID == nil || *it.Issue.CycleID != cycle {
			t.Errorf("cycle item %d: %+v", i, it)
		}
	}

	// assignee null unassigns (b had one).
	res, _ = e.bulk(e.chen, ids, map[string]any{"assignee": nil})
	for i, it := range res.Items {
		if it.Status != tracker.BatchUpdated || it.Issue.Assignee != nil {
			t.Errorf("unassign item %d: %+v", i, it)
		}
	}
}

// The same issue twice (by id and by identifier) is accepted: one change, one
// version bump, one event.
func TestBulkUpdate_Duplicates(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	before := e.countEvents("issue.updated")
	res, r := e.bulk(e.chen, []string{a.ID.String(), a.ID.String(), a.Identifier}, map[string]any{"priority": 2})
	if r.status != http.StatusOK || len(res.Items) != 3 {
		t.Fatalf("%d %s", r.status, r.body)
	}
	for i, it := range res.Items {
		if it.Status != tracker.BatchUpdated {
			t.Errorf("item %d: %+v", i, it)
		}
	}
	if got := e.bulkIssue(a.Identifier); got.Version != a.Version+1 {
		t.Errorf("version %d, want %d", got.Version, a.Version+1)
	}
	if n := e.countEvents("issue.updated") - before; n != 1 {
		t.Errorf("events: %d, want 1", n)
	}
}

// An agent token gets the answer the single PATCH gives: it may update, and
// its own change is recorded the same way.
func TestBulkUpdate_AgentToken(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	b := e.createIssue(e.chen, map[string]any{"title": "b"})
	single := e.do("PATCH", "/api/v1/orgs/orbit/issues/"+a.Identifier, e.claude, map[string]any{"priority": 2})
	res, r := e.bulk(e.claude, []string{b.Identifier}, map[string]any{"priority": 2})
	if single.status != http.StatusOK || r.status != http.StatusOK || res.Items[0].Status != tracker.BatchUpdated || res.Items[0].Issue.Priority != 2 {
		t.Fatalf("PATCH %d %s; bulk %d %s", single.status, single.body, r.status, r.body)
	}
}

func TestBulkUpdate_Validation(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	many := make([]string, tracker.MaxBatchIssues+1)
	for i := range many {
		many[i] = a.Identifier
	}
	ok := map[string]any{"priority": 1}
	for name, c := range map[string]struct {
		issues  []string
		changes map[string]any
	}{
		"no issues":     {nil, ok},
		"too many":      {many, ok},
		"empty ref":     {[]string{""}, ok},
		"no change":     {[]string{a.Identifier}, map[string]any{}},
		"both labels":   {[]string{a.Identifier}, map[string]any{"labels": []string{}, "addLabels": []string{"x"}}},
		"unknown field": {[]string{a.Identifier}, map[string]any{"title": "x"}},
	} {
		_, r := e.bulk(e.chen, c.issues, c.changes)
		if r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", name, r.status, r.body)
		}
	}
	// The cap itself is allowed.
	_, r := e.bulk(e.chen, many[:tracker.MaxBatchIssues], ok)
	if r.status != http.StatusOK {
		t.Errorf("at the cap: %d %s", r.status, r.body)
	}
}

// A read-only token is refused, and an anonymous call.
func TestBulkUpdate_Scope(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	if _, r := e.bulk(ro, []string{a.Identifier}, map[string]any{"priority": 1}); r.status != http.StatusForbidden {
		t.Errorf("read token: %d %s", r.status, r.body)
	}
	if _, r := e.bulk("", []string{a.Identifier}, map[string]any{"priority": 1}); r.status != http.StatusUnauthorized {
		t.Errorf("anonymous: %d", r.status)
	}
}

// A member who cannot see team HID: its issue fails as not_found, the visible
// one in the same request is updated, and the hidden issue is untouched.
func TestBulkUpdate_HiddenTeam(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	hid := f.hidden["issue"]
	snap := f.issueRow(hid)
	before := snap()
	res := e.do("POST", f.orgPath("/issues/bulk-update"), f.restricted,
		bulkBody([]string{hid, f.visible}, map[string]any{"priority": 3}))
	if res.status != http.StatusOK {
		t.Fatalf("%d %s", res.status, res.body)
	}
	var out tracker.BatchUpdateResult
	res.json(t, &out)
	if out.Items[0].Status != tracker.BatchFailed || out.Items[0].Code != "not_found" {
		t.Errorf("hidden: %+v", out.Items[0])
	}
	if out.Items[1].Status != tracker.BatchUpdated {
		t.Errorf("visible: %+v", out.Items[1])
	}
	if snap() != before {
		t.Error("the hidden issue changed")
	}
	// The all-teams member updates both.
	res = e.do("POST", f.orgPath("/issues/bulk-update"), f.member,
		bulkBody([]string{hid, f.visible}, map[string]any{"priority": 4}))
	res.json(t, &out)
	if res.status != http.StatusOK || out.Items[0].Status != tracker.BatchUpdated || out.Items[1].Status != tracker.BatchUpdated {
		t.Errorf("member: %d %s", res.status, res.body)
	}
	// Another org's issue, by id, in this org's route is a per-issue 404 and
	// stays as it was; another org's admin cannot reach the route at all.
	var foreign tracker.Issue
	e.must(http.StatusCreated, e.do("POST", "/api/v1/orgs/elsewhere/issues", f.outsider, map[string]any{"team": "ELS", "title": "foreign"})).json(t, &foreign)
	res = e.do("POST", f.orgPath("/issues/bulk-update"), e.chen, bulkBody([]string{foreign.ID.String(), foreign.Identifier}, map[string]any{"priority": 1}))
	res.json(t, &out)
	if res.status != http.StatusOK || out.Items[0].Code != "not_found" || out.Items[1].Code != "not_found" {
		t.Errorf("cross-org refs: %d %s", res.status, res.body)
	}
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/elsewhere/issues/"+foreign.Identifier, f.outsider, nil)).json(t, &foreign)
	if foreign.Priority == 1 {
		t.Error("the other org's issue changed")
	}
	if r := e.do("POST", f.orgPath("/issues/bulk-update"), f.outsider, bulkBody([]string{hid}, map[string]any{"priority": 1})); r.status != http.StatusNotFound {
		t.Errorf("outsider: %d %s", r.status, r.body)
	}
}

// The same Idempotency-Key replays the stored answer and writes nothing twice.
func TestBulkUpdate_Idempotent(t *testing.T) {
	e := newEnv(t)
	a := e.createIssue(e.chen, map[string]any{"title": "a"})
	res1, r1 := e.bulk(e.chen, []string{a.Identifier}, map[string]any{"priority": 2}, "Idempotency-Key", "bulk-1")
	before := e.countEvents("issue.updated")
	// Change it back by hand, then replay: the stored answer comes back and
	// the issue is not touched again.
	e.must(http.StatusOK, e.do("PATCH", "/api/v1/orgs/orbit/issues/"+a.Identifier, e.chen, map[string]any{"priority": 4}))
	before++
	res2, r2 := e.bulk(e.chen, []string{a.Identifier}, map[string]any{"priority": 2}, "Idempotency-Key", "bulk-1")
	if r1.status != http.StatusOK || r2.status != http.StatusOK || fmt.Sprint(res1.Items[0].Issue.Version) != fmt.Sprint(res2.Items[0].Issue.Version) {
		t.Errorf("replay differs: %s vs %s", r1.body, r2.body)
	}
	if e.countEvents("issue.updated") != before {
		t.Error("the replay wrote an event")
	}
	// The same key with another body is refused.
	if _, r := e.bulk(e.chen, []string{a.Identifier}, map[string]any{"priority": 3}, "Idempotency-Key", "bulk-1"); r.status != http.StatusConflict || r.errCode(t) != "idempotency_key_reused" {
		t.Errorf("key reuse: %d %s", r.status, r.body)
	}
}
