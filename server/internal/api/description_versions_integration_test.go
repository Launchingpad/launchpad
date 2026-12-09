package api

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"devops/internal/tracker"
)

// LAUN-262 (decisions-T75-description-history.md).

type dvList struct {
	Items []tracker.DescriptionVersion `json:"items"`
}

func (e *env) dvList(token, ident string) []tracker.DescriptionVersion {
	e.t.Helper()
	var l dvList
	e.must(200, e.do("GET", O+"/issues/"+ident+"/description-versions", token, nil)).json(e.t, &l)
	return l.Items
}

func (e *env) dvPatch(token, ident, text string) {
	e.t.Helper()
	e.must(200, e.do("PATCH", O+"/issues/"+ident, token, map[string]any{"description": text}))
}

func TestDescriptionVersions_RecordFoldRestore(t *testing.T) {
	var clock atomic.Pointer[time.Time]
	start := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clock.Store(&start)
	e := newEnvWith(t, envOpts{now: func() time.Time { return *clock.Load() }})
	advance := func(d time.Duration) { n := clock.Load().Add(d); clock.Store(&n) }

	is := e.createIssue(e.chen, map[string]any{"title": "history", "description": "v1 secret text"})
	if vs := e.dvList(e.chen, is.Identifier); len(vs) != 1 || vs[0].Author == nil || vs[0].Author.Username != "chen" || vs[0].Description != nil {
		t.Fatalf("a created issue has one version, no text in the list: %+v", vs)
	}
	// Same author within 3 minutes: folded into the newest row.
	advance(time.Minute)
	e.dvPatch(e.chen, is.Identifier, "v2 text")
	if vs := e.dvList(e.chen, is.Identifier); len(vs) != 1 {
		t.Fatalf("a quick edit by the same author folds: %d", len(vs))
	}
	// Another author: a new row, at once.
	e.dvPatch(e.claude, is.Identifier, "v3 text")
	// The same author after the window: a new row.
	advance(4 * time.Minute)
	e.dvPatch(e.claude, is.Identifier, "v4 text")
	vs := e.dvList(e.chen, is.Identifier)
	if len(vs) != 3 {
		t.Fatalf("want 3 versions, got %d", len(vs))
	}
	var got tracker.DescriptionVersion
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier+"/description-versions/"+vs[2].ID.String(), e.chen, nil)).json(t, &got)
	if got.Description == nil || *got.Description != "v2 text" {
		t.Fatalf("oldest version holds the folded text: %+v", got)
	}

	// A restore is a normal update and adds a NEW version (never folds).
	var is2 tracker.Issue
	e.must(200, e.do("POST", O+"/issues/"+is.Identifier+"/description-versions/"+vs[2].ID.String()+"/restore", e.claude, nil)).json(t, &is2)
	if is2.Description != "v2 text" || is2.Version <= is.Version {
		t.Fatalf("restore: %q v%d", is2.Description, is2.Version)
	}
	vs = e.dvList(e.chen, is.Identifier)
	if len(vs) != 4 || vs[0].ID == got.ID {
		t.Fatalf("restore adds a version: %d", len(vs))
	}
	// Restoring the live text changes nothing.
	e.must(200, e.do("POST", O+"/issues/"+is.Identifier+"/description-versions/"+vs[0].ID.String()+"/restore", e.claude, nil))
	if n := len(e.dvList(e.chen, is.Identifier)); n != 4 {
		t.Fatalf("a no-op restore added a version: %d", n)
	}

	// Events and activity carry ids only, never the text.
	if n := e.countRows(`SELECT count(*) FROM events WHERE payload::text ~ 'v[1-4] (secret )?text'`); n != 0 {
		t.Fatalf("description text leaked into %d events", n)
	}
	if n := e.countRows(`SELECT count(*) FROM events WHERE type = 'issue.updated' AND payload->'changes' ? 'description'`); n < 4 {
		t.Fatalf("description edits emit issue.updated with changes: %d", n)
	}
	// An unknown version, and a malformed one, are 404.
	expectCode(t, e.do("GET", O+"/issues/"+is.Identifier+"/description-versions/not-a-uuid", e.chen, nil), 404, "not_found")
	expectCode(t, e.do("POST", O+"/issues/"+is.Identifier+"/description-versions/"+is.ID.String()+"/restore", e.chen, nil), 404, "not_found")

	// A version of another issue is not reachable through this one.
	other := e.createIssue(e.chen, map[string]any{"title": "other", "description": "other text"})
	ov := e.dvList(e.chen, other.Identifier)[0]
	expectCode(t, e.do("GET", O+"/issues/"+is.Identifier+"/description-versions/"+ov.ID.String(), e.chen, nil), 404, "not_found")

	// Read scope reads; a restore needs write scope.
	ro, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read"}})
	e.dvList(ro, is.Identifier)
	expectCode(t, e.do("POST", O+"/issues/"+is.Identifier+"/description-versions/"+vs[3].ID.String()+"/restore", ro, nil), 403, "insufficient_scope")
}

func TestDescriptionVersions_ImportedIssueKeepsPriorText(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "imported"})
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET description = 'imported body' WHERE id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	if n := len(e.dvList(e.chen, is.Identifier)); n != 0 {
		t.Fatalf("no history yet: %d", n)
	}
	e.dvPatch(e.chen, is.Identifier, "edited body")
	vs := e.dvList(e.chen, is.Identifier)
	if len(vs) != 2 || vs[1].Author != nil {
		t.Fatalf("the replaced text is kept first, author unknown: %+v", vs)
	}
}

func TestDescriptionVersions_PruneCountAndSize(t *testing.T) {
	var clock atomic.Pointer[time.Time]
	start := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clock.Store(&start)
	e := newEnvWith(t, envOpts{now: func() time.Time { return *clock.Load() }})
	is := e.createIssue(e.chen, map[string]any{"title": "prune", "description": "first"})
	// Seed 60 older rows straight into the table, then one real edit prunes.
	if _, err := e.pool.Exec(context.Background(), `
INSERT INTO issue_description_versions (org_id, issue_id, description, created_at)
SELECT $1, $2, 'old ' || g, $3::timestamptz - (g || ' hours')::interval FROM generate_series(1, 60) g`,
		e.orgID, is.ID, start); err != nil {
		t.Fatal(err)
	}
	n := start.Add(time.Hour)
	clock.Store(&n)
	e.dvPatch(e.chen, is.Identifier, "newest")
	vs := e.dvList(e.chen, is.Identifier)
	if len(vs) != maxVersionsForTest {
		t.Fatalf("count cap: %d", len(vs))
	}
	var top tracker.DescriptionVersion
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier+"/description-versions/"+vs[0].ID.String(), e.chen, nil)).json(t, &top)
	if top.Description == nil || *top.Description != "newest" {
		t.Fatalf("the newest version survives: %+v", top)
	}

	// Size cap: big versions are dropped from the oldest end; the newest stays.
	big := strings.Repeat("x", 150_000)
	for i := 0; i < 20; i++ {
		m := n.Add(time.Duration(i+1) * time.Hour)
		clock.Store(&m)
		e.dvPatch(e.chen, is.Identifier, big+string(rune('a'+i)))
	}
	if sz := e.countRows(`SELECT coalesce(sum(octet_length(description)), 0)::int FROM issue_description_versions WHERE issue_id = $1`, is.ID); sz > 2<<20 {
		t.Fatalf("size cap: %d bytes", sz)
	}
	vs = e.dvList(e.chen, is.Identifier)
	var live tracker.Issue
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier, e.chen, nil)).json(t, &live)
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier+"/description-versions/"+vs[0].ID.String(), e.chen, nil)).json(t, &top)
	if *top.Description != live.Description {
		t.Fatal("the newest version is the live description")
	}
}

const maxVersionsForTest = 50

func TestDescriptionVersions_CrossOrgAndDelete(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit", "description": "orbit text"})
	vs := e.dvList(tok, is.Identifier)
	A := "/api/v1/orgs/acme/issues/" + is.ID.String() + "/description-versions"
	expectCode(t, e.do("GET", A, tok, nil), 404, "not_found")
	expectCode(t, e.do("GET", A+"/"+vs[0].ID.String(), tok, nil), 404, "not_found")
	expectCode(t, e.do("POST", A+"/"+vs[0].ID.String()+"/restore", tok, nil), 404, "not_found")
	expectCode(t, e.do("DELETE", A, tok, nil), 404, "not_found")
	// The composite FK refuses a version on another org's issue.
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO issue_description_versions (org_id, issue_id, description) VALUES ($1, $2, 'x')`, acmeID, is.ID); err == nil {
		t.Fatal("the database accepted a version on another org's issue")
	}
	// T32: a hard delete takes the versions with it.
	e.must(204, e.do("DELETE", O+"/issues/"+is.Identifier, tok, nil))
	if n := e.countRows(`SELECT count(*) FROM issue_description_versions WHERE issue_id = $1`, is.ID); n != 0 {
		t.Fatalf("versions outlived the issue: %d", n)
	}
}

// texts reads the version texts of an issue, oldest first.
func (e *env) dvTexts(token, ident string) []string {
	e.t.Helper()
	vs := e.dvList(token, ident)
	out := make([]string, 0, len(vs))
	for i := len(vs) - 1; i >= 0; i-- {
		var v tracker.DescriptionVersion
		e.must(200, e.do("GET", O+"/issues/"+ident+"/description-versions/"+vs[i].ID.String(), token, nil)).json(e.t, &v)
		out = append(out, *v.Description)
	}
	return out
}

func TestDescriptionVersions_PruneAfterFold(t *testing.T) {
	var clock atomic.Pointer[time.Time]
	start := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	clock.Store(&start)
	e := newEnvWith(t, envOpts{now: func() time.Time { return *clock.Load() }})
	is := e.createIssue(e.chen, map[string]any{"title": "fold prune", "description": "small"})
	// 9 older rows of 300 KB (2.7 MB) are kept by the count cap but not the size cap once the
	// newest row (small) grows by a fold.
	if _, err := e.pool.Exec(context.Background(), `
INSERT INTO issue_description_versions (org_id, issue_id, description, created_at)
SELECT $1, $2, repeat('y', 300000), $3::timestamptz - (g || ' hours')::interval FROM generate_series(1, 9) g`,
		e.orgID, is.ID, start); err != nil {
		t.Fatal(err)
	}
	big := strings.Repeat("z", 190_000)
	e.dvPatch(e.chen, is.Identifier, big) // same author, same instant: a fold
	if n := e.countRows(`SELECT count(*) FROM issue_description_versions WHERE issue_id = $1 AND description = $2`, is.ID, big); n != 1 {
		t.Fatalf("the fold keeps one row for the new text: %d", n)
	}
	if sz := e.countRows(`SELECT coalesce(sum(octet_length(description)), 0)::int FROM issue_description_versions WHERE issue_id = $1`, is.ID); sz > 2<<20 {
		t.Fatalf("a fold left %d bytes, over the cap", sz)
	}
}

func TestDescriptionVersions_DirectWriterIsRepairedAtNextEdit(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "direct", "description": "A"})
	e.dvPatch(e.chen, is.Identifier, "B")
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET description = 'C' WHERE id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	e.dvPatch(e.chen, is.Identifier, "D")
	got := e.dvTexts(e.chen, is.Identifier)
	if len(got) != 3 || got[0] != "B" || got[1] != "C" || got[2] != "D" {
		t.Fatalf("history after a direct writer: %v", got)
	}
}

func TestDescriptionVersions_ParallelEditsFoldIntoOneRow(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "race", "description": "start"})
	var wg sync.WaitGroup
	for _, text := range []string{"left", "right"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.dvPatch(e.chen, is.Identifier, text)
		}()
	}
	wg.Wait()
	got := e.dvTexts(e.chen, is.Identifier)
	if len(got) != 1 || (got[0] != "left" && got[0] != "right") {
		t.Fatalf("the row lock serialises: one folded row, got %v", got)
	}
}

func TestDescriptionVersions_AgentReadsAndClear(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "clear", "description": "one"})
	e.dvPatch(e.claude, is.Identifier, "two")
	e.dvPatch(e.chen, is.Identifier, "three")
	if n := len(e.dvList(e.claude, is.Identifier)); n != 3 { // an agent token reads the history
		t.Fatalf("agent read: %d", n)
	}
	path := O + "/issues/" + is.Identifier + "/description-versions"
	rw, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("DELETE", path, rw, nil), 403, "insufficient_scope")
	if n := len(e.dvList(e.chen, is.Identifier)); n != 3 {
		t.Fatalf("a refused clear deleted rows: %d", n)
	}
	before := e.countRows(`SELECT count(*) FROM events`)
	e.must(204, e.do("DELETE", path, e.chen, nil))
	e.must(204, e.do("DELETE", path, e.chen, nil)) // a repeat is a no-op
	if got := e.dvTexts(e.chen, is.Identifier); len(got) != 1 || got[0] != "three" {
		t.Fatalf("clear keeps only the live text: %v", got)
	}
	if after := e.countRows(`SELECT count(*) FROM events`); after != before {
		t.Fatalf("clear emitted %d events", after-before)
	}
	var live tracker.Issue
	e.must(200, e.do("GET", O+"/issues/"+is.Identifier, e.chen, nil)).json(t, &live)
	if live.Description != "three" {
		t.Fatalf("the issue changed: %q", live.Description)
	}
	// A direct writer left the newest row stale: clear keeps ONE row holding the live text.
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET description = 'direct' WHERE id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	e.must(204, e.do("DELETE", path, e.chen, nil))
	if got := e.dvTexts(e.chen, is.Identifier); len(got) != 1 || got[0] != "direct" {
		t.Fatalf("clear after a direct writer: %v", got)
	}
}

type purgeRes struct {
	DryRun   bool `json:"dryRun"`
	Versions int  `json:"versions"`
	Issues   int  `json:"issues"`
}

// LAUN-359 (decisions-T111): the org-wide purge.
func TestDescriptionVersions_OrgPurge(t *testing.T) {
	e := newEnv(t)
	is := e.createIssue(e.chen, map[string]any{"title": "purge", "description": "one"})
	e.dvPatch(e.claude, is.Identifier, "two")
	e.dvPatch(e.chen, is.Identifier, "three")
	young := e.createIssue(e.chen, map[string]any{"title": "young", "description": "fresh"})
	// Age the rows of the first issue by two days; the second issue stays young.
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE issue_description_versions SET created_at = created_at - interval '2 days' WHERE issue_id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	path := O + "/description-history/purge"
	cutoff := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	body := func(extra map[string]any) map[string]any {
		b := map[string]any{"before": cutoff}
		for k, v := range extra {
			b[k] = v
		}
		return b
	}
	// Admin scope only.
	rw, _ := e.newToken(e.user("chen").ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("POST", path+"?dryRun=true", rw, body(nil)), 403, "insufficient_scope")
	// A real run without the confirm count is refused and deletes nothing.
	expectCode(t, e.do("POST", path, e.chen, body(nil)), 400, "validation_failed")
	expectCode(t, e.do("POST", path+"?dryRun=maybe", e.chen, body(nil)), 400, "validation_failed")
	expectCode(t, e.do("POST", path+"?dryRun=true", e.chen, map[string]any{}), 400, "validation_failed")
	expectCode(t, e.do("POST", path+"?dryRun=true", e.chen, body(map[string]any{"team": "NOPE"})), 400, "validation_failed")
	if n := len(e.dvList(e.chen, is.Identifier)); n != 3 {
		t.Fatalf("a refused purge deleted rows: %d", n)
	}
	var dry purgeRes
	e.must(200, e.do("POST", path+"?dryRun=true", e.chen, body(nil))).json(t, &dry)
	if !dry.DryRun || dry.Versions != 2 || dry.Issues != 1 {
		t.Fatalf("dry run: %+v", dry)
	}
	if n := len(e.dvList(e.chen, is.Identifier)); n != 3 {
		t.Fatalf("a dry run deleted rows: %d", n)
	}
	// A wrong count: 409, nothing deleted.
	expectCode(t, e.do("POST", path, e.chen, body(map[string]any{"confirmVersions": 5})), 409, "conflict")
	if n := len(e.dvList(e.chen, is.Identifier)); n != 3 {
		t.Fatalf("a refused purge deleted rows: %d", n)
	}
	// A stale newest row (a direct writer) is set to the live text.
	if _, err := e.pool.Exec(context.Background(), `UPDATE issues SET description = 'direct' WHERE id = $1`, is.ID); err != nil {
		t.Fatal(err)
	}
	events := e.countRows(`SELECT count(*) FROM events`)
	var res purgeRes
	e.must(200, e.do("POST", path, e.chen, body(map[string]any{"confirmVersions": 2}))).json(t, &res)
	if res.DryRun || res.Versions != 2 || res.Issues != 1 {
		t.Fatalf("purge: %+v", res)
	}
	if got := e.dvTexts(e.chen, is.Identifier); len(got) != 1 || got[0] != "direct" {
		t.Fatalf("purge keeps only the live text: %v", got)
	}
	if n := len(e.dvList(e.chen, young.Identifier)); n != 1 {
		t.Fatalf("a young issue lost its version: %d", n)
	}
	if after := e.countRows(`SELECT count(*) FROM events`); after != events {
		t.Fatalf("purge emitted %d events", after-events)
	}
	e.must(200, e.do("POST", path+"?dryRun=true", e.chen, body(nil))).json(t, &dry)
	if dry.Versions != 0 {
		t.Fatalf("a repeat finds more: %+v", dry)
	}
}

func TestDescriptionVersions_OrgPurgeCrossOrg(t *testing.T) {
	e := newEnv(t)
	chen := e.user("chen")
	acmeID := e.newOrg("acme", "ACM")
	e.addMember(acmeID, chen.ID, "admin")
	tok, _ := e.newToken(chen.ID, tokenOpts{})
	is := e.createIssue(tok, map[string]any{"title": "orbit", "description": "one"})
	e.dvPatch(e.claude, is.Identifier, "two")
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE issue_description_versions SET created_at = created_at - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	A := "/api/v1/orgs/acme/description-history/purge"
	var dry purgeRes
	e.must(200, e.do("POST", A+"?dryRun=true", tok, map[string]any{"before": cutoff})).json(t, &dry)
	if dry.Versions != 0 {
		t.Fatalf("acme sees orbit rows: %+v", dry)
	}
	// A team of another org in the body is 400.
	expectCode(t, e.do("POST", A+"?dryRun=true", tok, map[string]any{"before": cutoff, "team": "ORB"}), 400, "validation_failed")
	e.must(200, e.do("POST", A, tok, map[string]any{"before": cutoff, "confirmVersions": 0}))
	if n := len(e.dvList(tok, is.Identifier)); n != 2 {
		t.Fatalf("another org's purge deleted rows: %d", n)
	}
	// A plain member of the org cannot purge.
	dana := e.newUser("dana")
	e.addMember(acmeID, dana.ID, "member")
	mt, _ := e.newToken(dana.ID, tokenOpts{scopes: []string{"read", "write"}})
	expectCode(t, e.do("POST", A+"?dryRun=true", mt, map[string]any{"before": cutoff}), 403, "insufficient_scope")
}

// A purge narrowed to team A leaves team B untouched.
func TestDescriptionVersions_OrgPurgeTeamNarrowing(t *testing.T) {
	e := newEnv(t)
	e.must(201, e.do("POST", O+"/teams", e.chen, map[string]any{"key": "TWO", "name": "Two"}))
	a := e.createIssue(e.chen, map[string]any{"title": "a", "description": "a1"})
	b := e.createIssue(e.chen, map[string]any{"title": "b", "description": "b1", "team": "TWO"})
	e.dvPatch(e.claude, a.Identifier, "a2")
	e.dvPatch(e.claude, b.Identifier, "b2")
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE issue_description_versions SET created_at = created_at - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	path := O + "/description-history/purge"
	cutoff := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	var dry purgeRes
	e.must(200, e.do("POST", path+"?dryRun=true", e.chen, map[string]any{"before": cutoff, "team": "ORB"})).json(t, &dry)
	if dry.Versions != 1 || dry.Issues != 1 {
		t.Fatalf("dry run for team A: %+v", dry)
	}
	e.must(200, e.do("POST", path, e.chen, map[string]any{"before": cutoff, "team": "ORB", "confirmVersions": 1}))
	if n := len(e.dvList(e.chen, a.Identifier)); n != 1 {
		t.Fatalf("team A kept %d versions", n)
	}
	if n := len(e.dvList(e.chen, b.Identifier)); n != 2 {
		t.Fatalf("team B lost versions: %d", n)
	}
}

// A purge racing edits of the same issues: the newest row always equals the live text.
func TestDescriptionVersions_OrgPurgeVsEdits(t *testing.T) {
	e := newEnv(t)
	var issues []tracker.Issue
	for i := 0; i < 5; i++ {
		is := e.createIssue(e.chen, map[string]any{"title": "race", "description": "start"})
		e.dvPatch(e.claude, is.Identifier, "second")
		issues = append(issues, is)
	}
	if _, err := e.pool.Exec(context.Background(),
		`UPDATE issue_description_versions SET created_at = created_at - interval '2 days'`); err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	path := O + "/description-history/purge"
	var wg sync.WaitGroup
	for i, is := range issues {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e.dvPatch(e.chen, is.Identifier, "edited "+string(rune('a'+i)))
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		// The count may differ from the dry run under the race: 200 or 409 are both fine.
		for n := 5; n >= 0; n-- {
			if r := e.do("POST", path, e.chen, map[string]any{"before": cutoff, "confirmVersions": n}); r.status == 200 {
				return
			}
		}
	}()
	wg.Wait()
	for _, is := range issues {
		var live tracker.Issue
		e.must(200, e.do("GET", O+"/issues/"+is.Identifier, e.chen, nil)).json(t, &live)
		got := e.dvTexts(e.chen, is.Identifier)
		if len(got) == 0 || got[len(got)-1] != live.Description {
			t.Fatalf("%s: newest version %v is not the live text %q", is.Identifier, got, live.Description)
		}
	}
}
