package api

import (
	"net/http"
	"strings"
	"testing"

	"devops/internal/tracker"
)

// LAUN-291 (decisions-T91): GET /search over HTTP. The query text reaches no
// log; an agent token may read; a bad query is 400; a snippet is plain text.
func TestSearch_HTTP(t *testing.T) {
	e := newEnvWith(t, envOpts{logLevel: -4})
	const O = "/api/v1/orgs/orbit"
	const word = "xylophonequartz"
	e.createIssue(e.chen, map[string]any{"title": "Tune the " + word + " now", "team": "ORB", "description": "see <b>" + word + "</b> and more"})

	var p tracker.SearchPage
	e.must(200, e.do("GET", O+"/search?q="+word, e.chen, nil)).json(t, &p)
	if len(p.Items) != 1 || p.Items[0].Type != "issue" || p.Items[0].Identifier == nil {
		t.Fatalf("got %+v", p)
	}
	var seg string
	for _, s := range p.Items[0].Snippet {
		seg += s.Text
	}
	// Markup in stored text is data: the client renders segments as text.
	if !strings.Contains(seg, word) || strings.ContainsAny(seg, "\uE000\uE001") {
		t.Fatalf("snippet %q", seg)
	}
	var again tracker.SearchPage
	e.must(200, e.do("GET", O+"/search?q="+word, e.claude, nil)).json(t, &again)
	if len(again.Items) != 1 {
		t.Fatalf("agent read: %+v", again)
	}
	for _, bad := range []string{"", "?q=", "?q=a&limit=0", "?q=a&nope=1", "?q=a&type=team", "?q=%00", "?q=a%ffb"} {
		expectCode(t, e.do("GET", O+"/search"+bad, e.chen, nil), 400, "validation_failed")
	}
	if logs := e.logs.String(); strings.Contains(logs, word) {
		t.Fatalf("the query text is in the log")
	}
}

// LAUN-378 (decisions-T93 #26, #45): GET /search finds a moved issue by its
// old identifier, and a hidden team stays hidden (no oracle).
func TestSearch_OldIdentifierThroughAlias(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	find := func(token, q string) []tracker.SearchHit {
		t.Helper()
		var p tracker.SearchPage
		e.must(200, e.do("GET", f.orgPath("/search?type=issue&q="+q), token, nil)).json(t, &p)
		return p.Items
	}
	// ORB -> HID: the admin finds it by the old key and number; rita (ORB only)
	// finds nothing by either identifier.
	a := e.createIssue(e.chen, map[string]any{"title": "zzqa unrelated one"})
	res, r := e.moveIssue(e.chen, a.Identifier, map[string]any{"team": "HID"})
	if r.status != 200 {
		t.Fatalf("move: %d %s", r.status, r.body)
	}
	for _, q := range []string{a.Identifier, res.Issue.Identifier, "%23" + strings.ToLower(a.Identifier)} {
		hits := find(e.chen, q)
		if len(hits) != 1 || hits[0].ID != a.ID || *hits[0].Identifier != res.Issue.Identifier || hits[0].MatchedIn != "identifier" {
			t.Errorf("admin q=%s: %+v", q, hits)
		}
		if h := find(f.restricted, q); len(h) != 0 {
			t.Errorf("rita q=%s sees %+v", q, h)
		}
	}
	// A team filter on the new team keeps it; on the old team drops it.
	if h := find(e.chen, a.Identifier+"&team=HID"); len(h) != 1 {
		t.Errorf("team=HID: %+v", h)
	}
	if h := find(e.chen, a.Identifier+"&team=ORB"); len(h) != 0 {
		t.Errorf("team=ORB: %+v", h)
	}
	// HID -> ORB: rita sees the issue and may search it by the hidden old key.
	b := e.createIssue(e.chen, map[string]any{"team": "HID", "title": "zzqb unrelated two"})
	mb, _ := e.moveIssue(e.chen, b.Identifier, map[string]any{"team": "ORB"})
	if h := find(f.restricted, b.Identifier); len(h) != 1 || h[0].ID != b.ID || *h[0].Identifier != mb.Issue.Identifier {
		t.Errorf("rita old key of a visible issue: %+v", h)
	}
	// A hidden issue is not found through the old number of a team rita sees.
	if h := find(f.restricted, f.hidden["issue"]); len(h) != 0 {
		t.Errorf("hidden issue found: %+v", h)
	}
}

// LAUN-372 (decisions-T91 #20, #21): the state and assignee filters answer a
// hidden team's state name and a hidden-only assignee exactly like a made-up
// value, and the concurrent cap is a 429 with Retry-After that frees its slot.
func TestSearch_FiltersNoOracleAndCap(t *testing.T) {
	f, s := newExportFixture(t, nil)
	e := f.e
	// The hidden issue has a state name and an assignee found nowhere else.
	e.exec(`UPDATE workflow_states SET name = 'zzquarantine' WHERE id = $1`, f.hiddenState)
	e.exec(`UPDATE issues SET state_id = $1 WHERE title = 'hidden issue'`, f.hiddenState)
	e.exec(`UPDATE issues SET assignee_id = (SELECT id FROM users WHERE username = 'claude') WHERE title = 'hidden issue'`)
	read := func(token, extra string) string {
		t.Helper()
		res := e.do("GET", f.orgPath("/search?q=hidden"+extra), token, nil)
		if res.status != http.StatusOK {
			t.Fatalf("%s: %d %s", extra, res.status, res.body)
		}
		return string(res.body)
	}
	for _, c := range [][2]string{{"&state=zzquarantine", "&state=zzmadeup"}, {"&assignee=claude", "&assignee=nosuchperson"}} {
		real, fake := read(f.restricted, c[0]), read(f.restricted, c[1])
		if real != fake {
			t.Fatalf("%s answers differently from %s:\n%s\n%s", c[0], c[1], real, fake)
		}
		if strings.Contains(real, "hidden issue") {
			t.Fatalf("hidden issue leaked: %s", real)
		}
		// The admin does see it through the same filter.
		if got := read(e.chen, c[0]); !strings.Contains(got, "hidden issue") {
			t.Fatalf("admin %s: %s", c[0], got)
		}
	}

	// The cap: a full per-user allowance is a 429 with Retry-After and the code.
	chen := chenID(t, f)
	var rels []func()
	for i := 0; i < searchMaxPerUser; i++ {
		r, ok := s.searches.acquire(e.orgID, chen)
		if !ok {
			t.Fatal("slot refused")
		}
		rels = append(rels, r)
	}
	res := e.do("GET", f.orgPath("/search?q=hidden"), e.chen, nil)
	if res.status != http.StatusTooManyRequests || res.errCode(t) != "rate_limited" || res.header.Get("Retry-After") == "" {
		t.Fatalf("over the cap: %d %s %v", res.status, res.body, res.header)
	}
	if res := e.do("GET", f.orgPath("/search?q=hidden"), f.restricted, nil); res.status != http.StatusOK {
		t.Fatalf("another user: %d", res.status)
	}
	for _, r := range rels {
		r()
	}
	if res := e.do("GET", f.orgPath("/search?q=hidden"), e.chen, nil); res.status != http.StatusOK {
		t.Fatalf("after the release: %d %s", res.status, res.body)
	}
	// A finished handler holds no slot (also after a 400).
	e.do("GET", f.orgPath("/search?q="), e.chen, nil)
	if n := s.searches.inUse(); n != 0 {
		t.Fatalf("a slot is still held: %d", n)
	}
}
