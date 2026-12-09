package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/dbq"
	"devops/internal/testdb"
	"devops/internal/tracker"
)

// LAUN-288 (decisions-T81): the typed issue filter over GET /issues?filter= and POST /issues/search.
func TestIssueFilter(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	rita := f.restricted

	mk := func(title string, extra map[string]any) tracker.Issue {
		body := map[string]any{"title": "flt " + title, "team": testdb.TeamKey}
		for k, v := range extra {
			body[k] = v
		}
		return e.createIssue(e.chen, body)
	}
	a := mk("a", map[string]any{"assignee": "chen", "priority": 1, "labels": []string{"Bug"}, "estimate": 3})
	b := mk("b", map[string]any{"assignee": "claude", "priority": 2, "labels": []string{"Bug", "Feature"}, "dueDate": "2026-11-10"})
	c := mk("c", map[string]any{"priority": 3, "dueDate": "2026-12-20", "estimate": 8})
	d := mk("d", nil)
	// b blocks c; d duplicates a.
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+b.Identifier+"/relations"), e.chen, map[string]any{"type": "blocks", "issue": c.Identifier}))
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+d.Identifier+"/relations"), e.chen, map[string]any{"type": "duplicateOf", "issue": a.Identifier}))
	integ := uuid.Must(uuid.NewV7())
	testdb.MustExec(t, e.pool, `INSERT INTO git_integrations (id, org_id, base_url, webhook_secret_hash, enabled, provider, mode)
		VALUES ($1, $2, 'https://github.example.com', $3, true, 'github', 'webhook_only')`, integ, e.orgID, make([]byte, 32))
	testdb.MustExec(t, e.pool, `INSERT INTO mr_links (org_id, issue_id, integration_id, repo_key, number, url, title, state)
		VALUES ($1, $2, $3, 'r', 1, 'https://example.com/pr', 'pr', 'opened')`, e.orgID, a.ID, integ)

	rule := func(field, op string, value any) map[string]any {
		m := map[string]any{"field": field, "op": op}
		if value != nil {
			m["value"] = value
		}
		return m
	}
	only := func(n any) map[string]any { return map[string]any{"and": []any{rule("query", "contains", "flt "), n}} }
	ids := func(tok string, filter any) []string {
		t.Helper()
		var p page[tracker.Issue]
		raw, _ := json.Marshal(filter)
		e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?limit=200&filter="+url.QueryEscape(string(raw))), tok, nil)).json(t, &p)
		out := []string{}
		for _, is := range p.Items {
			out = append(out, strings.TrimPrefix(is.Title, "flt "))
		}
		slices.Sort(out)
		// The POST body gives the same answer.
		var q page[tracker.Issue]
		e.must(http.StatusOK, e.do("POST", f.orgPath("/issues/search"), tok, map[string]any{"filter": filter, "limit": 200})).json(t, &q)
		if len(q.Items) != len(p.Items) {
			t.Errorf("POST search gave %d items, GET gave %d (%s)", len(q.Items), len(p.Items), raw)
		}
		return out
	}
	check := func(name string, n any, want ...string) {
		t.Helper()
		got := ids(e.chen, only(n))
		slices.Sort(want)
		if want == nil {
			want = []string{}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}

	check("assignee in", rule("assignee", "in", []string{"chen", "claude"}), "a", "b")
	check("assignee in me,none", rule("assignee", "in", []string{"me", "none"}), "a", "c", "d")
	check("assignee nin (unassigned stay)", rule("assignee", "nin", []string{"chen"}), "b", "c", "d")
	check("priority in", rule("priority", "in", []int{1, 3}), "a", "c")
	check("priority nin", rule("priority", "nin", []int{1, 3}), "b", "d")
	check("or", map[string]any{"or": []any{rule("priority", "in", []int{1}), rule("assignee", "in", []string{"claude"})}}, "a", "b")
	check("nested and/or", map[string]any{"and": []any{
		map[string]any{"or": []any{rule("priority", "in", []int{1}), rule("priority", "in", []int{2})}},
		rule("assignee", "nin", []string{"chen"})}}, "b")
	check("not", map[string]any{"not": rule("priority", "in", []int{1})}, "b", "c", "d")
	check("label any", rule("label", "any", []string{"bug", "feature"}), "a", "b")
	check("label all", rule("label", "all", []string{"Bug", "Feature"}), "b")
	check("label none", rule("label", "none", []string{"Bug"}), "c", "d")
	check("estimate gt", rule("estimate", "gt", 3), "c")
	check("estimate in none", rule("estimate", "in", []string{"none"}), "b", "d")
	check("dueDate month", rule("dueDate", "month", "2026-11"), "b")
	check("dueDate quarter", rule("dueDate", "quarter", "2026-Q4"), "b", "c")
	check("dueDate before", rule("dueDate", "before", "2026-12-01"), "b")
	check("dueDate after", rule("dueDate", "after", "2026-12-20"), "c")
	check("dueDate unset", rule("dueDate", "unset", nil), "a", "d")
	check("createdAt lastDays", rule("createdAt", "lastDays", 1), "a", "b", "c", "d")
	check("createdAt before long ago", rule("createdAt", "before", "2001-01-01"))
	check("blocked", rule("blocked", "is", true), "c")
	check("blocking", rule("blocking", "is", true), "b")
	check("duplicate", rule("duplicate", "is", true), "a", "d")
	check("hasChangeRequest", rule("hasChangeRequest", "is", true), "a")
	// LAUN-361: attachment kinds and the recorded cycle join time.
	testdb.MustExec(t, e.pool, `INSERT INTO attachments (org_id, issue_id, kind, url) VALUES ($1, $2, 'link', 'https://example.com/x')`, e.orgID, b.ID)
	testdb.MustExec(t, e.pool, `INSERT INTO attachments (org_id, issue_id, kind, object_key, filename, content_type, size_bytes)
		VALUES ($1, $2, 'file', 'k', 'f.txt', 'text/plain', 1)`, e.orgID, c.ID)
	check("hasLink", rule("hasLink", "is", true), "b")
	check("hasLink false", rule("hasLink", "is", false), "a", "c", "d")
	check("hasFile", rule("hasFile", "is", true), "c")
	var cyID uuid.UUID
	if err := e.pool.QueryRow(t.Context(), `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at)
		SELECT $1, team_id, 1, now() - interval '1 day', now() + interval '6 days' FROM issues WHERE id = $2 RETURNING id`, e.orgID, a.ID).Scan(&cyID); err != nil {
		t.Fatal(err)
	}
	testdb.MustExec(t, e.pool, `UPDATE issues SET cycle_id = $2 WHERE id = $1`, a.ID, cyID)
	check("addedToCycleAt set", rule("addedToCycleAt", "set", nil), "a")
	check("addedToCycleAt lastDays", rule("addedToCycleAt", "lastDays", 1), "a")
	check("addedToCycleAt before", rule("addedToCycleAt", "before", "2001-01-01"))
	testdb.MustExec(t, e.pool, `UPDATE issues SET title = title || '' WHERE id = $1`, a.ID)
	var at1, at2 *string
	_ = e.pool.QueryRow(t.Context(), `SELECT cycle_added_at::text FROM issues WHERE id = $1`, a.ID).Scan(&at1)
	testdb.MustExec(t, e.pool, `UPDATE issues SET cycle_id = NULL WHERE id = $1`, a.ID)
	_ = e.pool.QueryRow(t.Context(), `SELECT cycle_added_at::text FROM issues WHERE id = $1`, a.ID).Scan(&at2)
	if at1 == nil || at2 != nil {
		t.Fatalf("cycle_added_at kept on an unrelated update and cleared with the cycle: %v %v", at1, at2)
	}
	check("addedToCycleAt unset", rule("addedToCycleAt", "unset", nil), "a", "b", "c", "d")
	check("stateType in", rule("stateType", "in", []string{"backlog", "unstarted", "triage"}), "a", "b", "c", "d")
	check("createdBy", rule("createdBy", "in", []string{"chen"}), "a", "b", "c", "d")
	check("subscriber", rule("subscriber", "in", []string{"me"}))
	check("project none", rule("project", "in", []string{"none"}), "a", "b", "c", "d")
	check("cycle none", rule("cycle", "in", []string{"none"}), "a", "b", "c", "d")
	check("team in", rule("team", "in", []string{"orb"}), "a", "b", "c", "d")
	check("team nin", rule("team", "nin", []string{"ORB"}))
	check("milestone none", rule("milestone", "in", []string{"none"}), "a", "b", "c", "d")

	// The flat parameters still work and combine with the filter as AND.
	var p page[tracker.Issue]
	raw, _ := json.Marshal(rule("priority", "in", []int{1, 2}))
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?query=flt&assignee=claude&filter="+url.QueryEscape(string(raw))), e.chen, nil)).json(t, &p)
	if got := identifiers(p.Items); len(got) != 1 || got[0] != b.Identifier {
		t.Errorf("flat + filter: %v", got)
	}

	// Paging: the cursor keeps the filter.
	raw, _ = json.Marshal(only(rule("priority", "nin", []int{9 - 5}))) // priority 4: nobody
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?limit=2&filter="+url.QueryEscape(string(raw))), e.chen, nil)).json(t, &p)
	if len(p.Items) != 2 || p.NextCursor == nil {
		t.Fatalf("page 1: %d items, cursor %v", len(p.Items), p.NextCursor)
	}
	var p2 page[tracker.Issue]
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?limit=2&cursor="+url.QueryEscape(*p.NextCursor)+"&filter="+url.QueryEscape(string(raw))), e.chen, nil)).json(t, &p2)
	if len(p2.Items) != 2 || p2.NextCursor != nil {
		t.Errorf("page 2: %d items, cursor %v", len(p2.Items), p2.NextCursor)
	}

	// Hidden team (T20): rita never sees team HID, whatever the filter says; a hidden id is an unknown one.
	hid := f.hidden["issue"]
	for name, n := range map[string]any{
		"team nin":      rule("team", "nin", []string{"ORB"}),
		"assignee hank": rule("assignee", "in", []string{f.hiddenAssignee}),
		"or everything": map[string]any{"or": []any{rule("priority", "nin", []int{4}), rule("assignee", "in", []string{f.hiddenAssignee})}},
		"label hidden":  rule("label", "any", []string{"hidden-label"}),
		"not orb":       map[string]any{"not": rule("team", "in", []string{"ORB"})},
	} {
		if got := ids(rita, n); slices.Contains(got, hid) || strings.Contains(strings.Join(got, ","), "hidden") {
			t.Errorf("%s: a hidden row shows: %v", name, got)
		}
		var rp page[tracker.Issue]
		rawn, _ := json.Marshal(n)
		e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?limit=200&filter="+url.QueryEscape(string(rawn))), rita, nil)).json(t, &rp)
		for _, is := range rp.Items {
			if is.Team.Key == "HID" {
				t.Errorf("%s: rita sees %s", name, is.Identifier)
			}
		}
	}
	e.must(http.StatusOK, e.do("GET", f.orgPath("/issues?filter="+url.QueryEscape(string(mustJSON(t, rule("team", "in", []string{f.hidden["team"]}))))), rita, nil))

	// Cross-org: another org's cycle is an unknown reference (400); another org's team id matches nothing.
	ctx := t.Context()
	org2, err := e.q.InsertOrg(ctx, dbq.InsertOrgParams{Slug: "other", Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	team2, err := tracker.CreateTeamTx(ctx, e.q, org2.ID, "OTH", "Other team", "")
	if err != nil {
		t.Fatal(err)
	}
	var cy uuid.UUID
	if err := e.pool.QueryRow(ctx, `INSERT INTO cycles (org_id, team_id, number, starts_at, ends_at) VALUES ($1, $2, 1, now(), now() + interval '7 days') RETURNING id`,
		org2.ID, team2.ID).Scan(&cy); err != nil {
		t.Fatal(err)
	}
	e.must(http.StatusBadRequest, e.do("GET", f.orgPath("/issues?filter="+url.QueryEscape(string(mustJSON(t, rule("cycle", "in", []string{cy.String()}))))), e.chen, nil))
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/issues/search"), e.chen, map[string]any{"filter": rule("cycle", "in", []string{cy.String()})}))
	// LAUN-413: the POST body filter gives the same answers: another org's team and cycle name nothing.
	var xq page[tracker.Issue]
	e.must(http.StatusOK, e.do("POST", f.orgPath("/issues/search"), e.chen, map[string]any{"filter": rule("team", "in", []string{team2.ID.String()}), "limit": 200})).json(t, &xq)
	if len(xq.Items) != 0 {
		t.Errorf("POST search: another org's team matched %d issues", len(xq.Items))
	}
	if got := ids(e.chen, only(rule("team", "in", []string{team2.ID.String()}))); len(got) != 0 {
		t.Errorf("another org's team matched: %v", got)
	}

	// LAUN-288 review round: literal % and _, a positive subscriber, and the SQL of each reference field.
	mk("pct 50%_off", nil)
	mk("pct 50xxoff", nil)
	if got := ids(e.chen, rule("query", "contains", "%_off")); !slices.Equal(got, []string{"pct 50%_off"}) {
		t.Errorf("literal %%_: %v", got)
	}

	e.must(http.StatusOK, e.do("PUT", f.orgPath("/issues/"+a.Identifier+"/subscription"), e.chen, map[string]any{"subscribed": true}))
	check("subscriber in me (stored row)", rule("subscriber", "in", []string{"me"}), "a")
	check("subscriber nin me", rule("subscriber", "nin", []string{"me"}), "b", "c", "d", "pct 50%_off", "pct 50xxoff")
	e.createIssue(e.chen, map[string]any{"title": "flt kid", "team": testdb.TeamKey, "parent": a.Identifier})
	check("parent in", rule("parent", "in", []string{a.Identifier}), "kid")
	check("parent in id", rule("parent", "in", []string{a.ID.String()}), "kid")
	check("state in", rule("state", "in", []string{"nothing-named-this"}))
	check("state nin", rule("state", "nin", []string{"nothing-named-this"}), "a", "b", "c", "d", "kid", "pct 50%_off", "pct 50xxoff")
	check("product in unknown", rule("product", "in", []string{"no-such-product"}))
	check("product nin unknown", rule("product", "nin", []string{"no-such-product"}), "a", "b", "c", "d", "kid", "pct 50%_off", "pct 50xxoff")
	check("cycle in number", rule("cycle", "in", []string{"1"}))
	check("project in name", rule("project", "in", []string{"Hidden plan"}))
	if got := ids(e.chen, rule("project", "in", []string{"Hidden plan"})); !slices.Contains(got, "orb child") {
		t.Errorf("project in (admin): %v", got)
	}
	if got := ids(e.chen, rule("milestone", "in", []string{f.hidden["milestone"]})); !slices.Contains(got, "orb child") {
		t.Errorf("milestone in (admin): %v", got)
	}
	if got := ids(rita, rule("milestone", "in", []string{f.hidden["milestone"]})); len(got) != 0 {
		t.Errorf("milestone in (hidden): %v", got)
	}
	if got := ids(rita, rule("project", "in", []string{"Hidden plan"})); len(got) != 0 {
		t.Errorf("project in (hidden): %v", got)
	}

	// A blocker, a duplicate and a blocked issue in a hidden team leak nothing to the restricted member.
	hid1 := f.hidden["issue"]
	vis := e.createIssue(e.chen, map[string]any{"title": "flt vis", "team": testdb.TeamKey})
	dup := e.createIssue(e.chen, map[string]any{"title": "flt dup", "team": testdb.TeamKey})
	blk := e.createIssue(e.chen, map[string]any{"title": "flt blk", "team": testdb.TeamKey})
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+hid1+"/relations"), e.chen, map[string]any{"type": "blocks", "issue": vis.Identifier}))
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+hid1+"/relations"), e.chen, map[string]any{"type": "duplicateOf", "issue": dup.Identifier}))
	e.must(http.StatusCreated, e.do("POST", f.orgPath("/issues/"+blk.Identifier+"/relations"), e.chen, map[string]any{"type": "blocks", "issue": hid1}))
	has := func(tok, field string, want bool, title string) bool {
		return slices.Contains(ids(tok, only(rule(field, "is", want))), title)
	}
	for _, c := range []struct {
		field, title string
	}{{"blocked", "vis"}, {"duplicate", "dup"}, {"blocking", "blk"}} {
		if !has(e.chen, c.field, true, c.title) {
			t.Errorf("%s: an admin sees the hidden edge", c.field)
		}
		if has(rita, c.field, true, c.title) || !has(rita, c.field, false, c.title) {
			t.Errorf("%s: the hidden edge counts for the restricted member", c.field)
		}
	}

	// Bad filters are 400.
	deep := rule("priority", "in", []int{1})
	for i := 0; i < 5; i++ {
		deep = map[string]any{"and": []any{deep}}
	}
	many := make([]any, 21)
	for i := range many {
		many[i] = rule("priority", "in", []int{1})
	}
	for name, bad := range map[string]any{
		"unknown field":  rule("nope", "in", []string{"x"}),
		"bad operator":   rule("priority", "before", "2026-01-01"),
		"empty group":    map[string]any{"or": []any{}},
		"two shapes":     map[string]any{"and": []any{rule("priority", "in", []int{1})}, "field": "priority"},
		"too deep":       deep,
		"too many":       map[string]any{"or": many},
		"bad priority":   rule("priority", "in", []int{7}),
		"bad month":      rule("createdAt", "month", "2026-13"),
		"bad quarter":    rule("createdAt", "quarter", "2026-Q5"),
		"me only":        rule("subscriber", "in", []string{"chen"}),
		"bad milestone":  rule("milestone", "in", []string{"a name"}),
		"unknown key":    map[string]any{"field": "priority", "op": "in", "value": []int{1}, "extra": 1},
		"unknown parent": rule("parent", "in", []string{"HID-999"}),
	} {
		raw, _ := json.Marshal(bad)
		e.must(http.StatusBadRequest, e.do("GET", f.orgPath("/issues?filter="+url.QueryEscape(string(raw))), e.chen, nil))
		_ = name
	}
	e.must(http.StatusBadRequest, e.do("GET", f.orgPath("/issues?filter=%7Bnot-json"), e.chen, nil))
	e.must(http.StatusBadRequest, e.do("GET", f.orgPath("/issues?filter="+url.QueryEscape(`{"field":"query","op":"contains","value":"`+strings.Repeat("x", 17000)+`"}`)), e.chen, nil))
	// An agent may read through the filter.
	e.must(http.StatusOK, e.do("POST", f.orgPath("/issues/search"), e.claude, map[string]any{"filter": rule("priority", "in", []int{1})}))
	// A search body with an unknown member is 400.
	e.must(http.StatusBadRequest, e.do("POST", f.orgPath("/issues/search"), e.chen, map[string]any{"filtr": 1}))
}
