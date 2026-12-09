package tracker

import (
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/httpx"
)

func TestParseInsightsQuery(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	ok, err := ParseInsightsQuery(url.Values{"measure": {"estimate"}, "slice": {"created"}, "bucket": {"month"}, "cumulative": {"true"},
		"stateType": {"completed"}, "team": {"orb"}, "createdFrom": {"2026-10-01"}}, now)
	if err != nil || ok.Measure != "estimate" || ok.Bucket != "month" || !ok.Cumulative || ok.Filter.Team != "orb" || ok.CreatedFrom == nil {
		t.Fatalf("parse = %+v, %v", ok, err)
	}
	def, err := ParseInsightsQuery(url.Values{}, now)
	if err != nil || def.Measure != "count" || def.Slice != "none" || def.Bucket != "week" {
		t.Fatalf("defaults = %+v, %v", def, err)
	}
	tz, err := ParseInsightsQuery(url.Values{"timeZone": {"Pacific/Auckland"}}, now)
	if err != nil || tz.TimeZone != "Pacific/Auckland" {
		t.Fatalf("timeZone = %+v, %v", tz, err)
	}
	for _, bad := range []url.Values{
		{"timeZone": {"Nowhere/City"}}, {"timeZone": {"local"}}, {"timeZone": {"+02:00"}},
		{"measure": {"x"}}, {"slice": {"x"}}, {"segment": {"x"}}, {"bucket": {"x"}}, {"limit": {"1"}}, {"cursor": {"x"}},
		{"orderBy": {"createdAt"}}, {"sort": {"manual"}}, {"full": {"true"}}, {"nope": {"1"}},
		{"slice": {"team"}, "segment": {"team"}}, {"points": {"true"}}, {"cumulative": {"true"}}, {"cumulative": {"true"}, "slice": {"created"}, "measure": {"leadTime"}},
		{"createdFrom": {"2026-11-05"}, "createdTo": {"2026-11-05"}}, {"completedFrom": {"zzz"}}, {"stateType": {"nope"}},
	} {
		var api *httpx.Error
		if _, err := ParseInsightsQuery(bad, now); err == nil || !errors.As(err, &api) || api.Status != http.StatusBadRequest {
			t.Errorf("%v: want 400, got %v", bad, err)
		}
	}
}

func TestFillBuckets(t *testing.T) {
	g := func(k string) *insightGroup { return &insightGroup{key: k, label: k} }
	got, err := fillBuckets([]*insightGroup{g("2026-01-01"), g("2026-04-01")}, "month")
	if err != nil || len(got) != 4 || got[1].key != "2026-02-01" || got[3].key != "2026-04-01" {
		t.Errorf("months = %v, %v", got, err)
	}
	got, err = fillBuckets([]*insightGroup{g("2026-11-02"), g("2026-11-23")}, "week")
	if err != nil || len(got) != 4 || got[2].key != "2026-11-16" {
		t.Errorf("weeks = %v, %v", got, err)
	}
	if _, err := fillBuckets([]*insightGroup{g("2000-01-01"), g("2026-01-01")}, "day"); err == nil {
		t.Error("a span of more than 5000 days must be refused")
	}
}

func TestInsightsErrTimeout(t *testing.T) {
	err := insightsErr(&pgconn.PgError{Code: "57014", Message: "canceling statement due to statement timeout"})
	var api *httpx.Error
	if !errors.As(err, &api) || api.Status != http.StatusServiceUnavailable || api.Code != httpx.CodeOverloaded || api.RetryAfter != 5 {
		t.Fatalf("timeout = %#v", err)
	}
	if err := insightsErr(errors.New("boom")); errors.As(err, &api) {
		t.Error("another error must stay internal")
	}
}
