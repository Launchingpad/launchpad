package api

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"devops/internal/tracker"
)

// LAUN-304 (decisions-T101): the route's own answers. The team-rule samples
// (teamrules_integration_test.go) cover the hidden-team reads; the numbers
// are checked in the tracker tests.
func TestInsights_Route(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var out tracker.Insights
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=stateType&measure=count"), e.chen, nil)).json(t, &out)
	if out.Measure != "count" || out.Unit != "issues" || out.Total.Count < 2 || len(out.Slices) == 0 || out.Capped == nil || out.Points == nil {
		t.Errorf("insights = %+v", out)
	}
	// An agent token may read it, as it reads the issue list.
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?measure=age&points=true"), e.claude, nil))
	// A restricted member counts only the visible team's issues.
	var vis tracker.Insights
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights"), f.restricted, nil)).json(t, &vis)
	if vis.Total.Count >= out.Total.Count {
		t.Errorf("restricted total %d is not under the admin total %d", vis.Total.Count, out.Total.Count)
	}

	for _, bad := range []string{"measure=x", "slice=x", "limit=3", "cursor=x", "orderBy=createdAt", "unknown=1", "points=true", "cumulative=true"} {
		r := e.do("GET", f.orgPath("/insights?"+bad), e.chen, nil)
		if r.status != http.StatusBadRequest || r.errCode(t) != "validation_failed" {
			t.Errorf("%s: %d %s", bad, r.status, r.body)
		}
	}
	if r := e.do("GET", f.orgPath("/insights"), "", nil); r.status != http.StatusUnauthorized {
		t.Errorf("no token: %d", r.status)
	}
	// Another org is a 404 for a caller who is not a member, both ways.
	if r := e.do("GET", "/api/v1/orgs/elsewhere/insights", e.chen, nil); r.status != http.StatusNotFound {
		t.Errorf("chen on another org: %d %s", r.status, r.body)
	}
	if r := e.do("GET", f.orgPath("/insights"), f.outsider, nil); r.status != http.StatusNotFound {
		t.Errorf("outsider on this org: %d %s", r.status, r.body)
	}
	// The other org's own numbers hold nothing of this org.
	var far tracker.Insights
	e.must(http.StatusOK, e.do("GET", "/api/v1/orgs/elsewhere/insights?slice=team", f.outsider, nil)).json(t, &far)
	for _, s := range far.Slices {
		if s.Label == "Hidden" || s.Label == "orbit" {
			t.Errorf("the other org shows %q", s.Label)
		}
	}
	// A filter naming another org's team is the empty answer of an unknown one.
	var none tracker.Insights
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?team=ELS"), e.chen, nil)).json(t, &none)
	if none.Total.Count != 0 {
		t.Errorf("team=ELS total = %d", none.Total.Count)
	}
}

// LAUN-426 (decisions-T101 #23): format=csv is the same table, computed under the caller's team access.
func TestInsights_CSV(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	r := e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=team&format=csv"), e.chen, nil))
	if ct := r.header.Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("content type %q", ct)
	}
	admin := string(r.body)
	if !strings.HasPrefix(admin, "slice_by,segment_by,group,segment,count,") || !strings.Contains(admin, "\r\nteam,none,Total,,") {
		t.Errorf("csv = %q", admin)
	}
	// A restricted member's file holds the visible team only: no hidden team's name or count.
	vis := e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=team&format=csv"), f.restricted, nil))
	if strings.Contains(string(vis.body), "Hidden") || len(vis.body) >= len(r.body) {
		t.Errorf("restricted csv = %q (admin %d bytes)", vis.body, len(r.body))
	}
	// format=json is the default; another value is a 400; csv takes the same checks as the JSON answer.
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?format=json"), e.chen, nil))
	// points is ignored for csv (no points are computed, even for a measure that cannot have them).
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?format=csv&points=true"), e.chen, nil))
	for _, bad := range []string{"format=xml", "format=csv&slice=x", "format=csv&limit=3"} {
		if r := e.do("GET", f.orgPath("/insights?"+bad), e.chen, nil); r.status != http.StatusBadRequest {
			t.Errorf("%s: %d %s", bad, r.status, r.body)
		}
	}
	if r := e.do("GET", f.orgPath("/insights?format=csv"), "", nil); r.status != http.StatusUnauthorized {
		t.Errorf("no token: %d", r.status)
	}
}

// LAUN-426 (decisions-T101 #24): timeZone puts the periods in the person's zone; the answer names it.
func TestInsights_TimeZone(t *testing.T) {
	f := newTeamFixture(t)
	e := f.e
	var def, own tracker.Insights
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=created&bucket=day"), e.chen, nil)).json(t, &def)
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=created&bucket=day&timeZone=Pacific/Auckland"), e.chen, nil)).json(t, &own)
	if own.TimeZone != "Pacific/Auckland" || def.TimeZone == "Pacific/Auckland" {
		t.Errorf("zones: own %q, default %q", own.TimeZone, def.TimeZone)
	}
	if own.Total.Count != def.Total.Count {
		t.Errorf("a zone changes the periods only: %d vs %d", own.Total.Count, def.Total.Count)
	}
	// A made-up name, a name that only differs in case (Go is case-sensitive) and `localtime` are a 400, never a 500.
	// The Postgres check in the service covers a name Go loads and Postgres does not know (the two zone databases
	// can differ by version); no such name exists in the test image, so that branch is read, not run.
	for _, bad := range []string{"Nowhere/City", "localtime", "europe/london"} {
		if r := e.do("GET", f.orgPath("/insights?slice=created&timeZone="+bad), e.chen, nil); r.status != http.StatusBadRequest {
			t.Errorf("zone %q: %d %s", bad, r.status, r.body)
		}
	}
	// UTC and a half-hour zone work, and the periods move: the same issues, different keys.
	var utc, kol tracker.Insights
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=created&bucket=day&timeZone=UTC"), e.chen, nil)).json(t, &utc)
	e.must(http.StatusOK, e.do("GET", f.orgPath("/insights?slice=created&bucket=day&timeZone=Asia/Kolkata"), e.chen, nil)).json(t, &kol)
	if utc.TimeZone != "UTC" || kol.TimeZone != "Asia/Kolkata" || utc.Total.Count != kol.Total.Count {
		t.Errorf("utc %q %d, kolkata %q %d", utc.TimeZone, utc.Total.Count, kol.TimeZone, kol.Total.Count)
	}
}

// LAUN-426 (decisions-T101 #14): when every slot is taken the route answers 503 overloaded with Retry-After,
// and it answers normally again once a slot is free. The limiter is unit tested; this is the HTTP answer.
func TestInsights_Overloaded(t *testing.T) {
	var srv *Server
	e := newEnvWith(t, envOpts{configure: func(_ *env, s *Server) {
		s.insights.max = 1
		srv = s
	}})
	f := &teamFixture{e: e}
	path := f.orgPath("/insights")

	release, ok := srv.insights.acquire(uuid.New())
	if !ok {
		t.Fatal("the first slot was not free")
	}
	r := e.do("GET", path, e.chen, nil)
	if r.status != http.StatusServiceUnavailable || r.errCode(t) != "overloaded" {
		t.Fatalf("full limiter: %d %s", r.status, r.body)
	}
	if got := r.header.Get("Retry-After"); got != "5" {
		t.Errorf("Retry-After = %q, want 5", got)
	}
	release()
	e.must(http.StatusOK, e.do("GET", path, e.chen, nil))
	// The slot of the finished request is free again.
	e.must(http.StatusOK, e.do("GET", path, e.chen, nil))
}
