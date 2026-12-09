package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"devops/internal/tracker"
)

func i64(n int64) *int64 { return &n }

// LAUN-426 (decisions-T101 #23): the CSV is the page's table: a Total row, then a row per group and per group and
// segment, with the same columns as the browser CSV. A group name that a spreadsheet would run is quoted as text.
func TestWriteInsightsCSV(t *testing.T) {
	avg := 3.456
	in := tracker.Insights{
		Measure: "cycleTime", Unit: "seconds", Slice: "assignee", Segment: "priority",
		Total:    tracker.InsightStats{Count: 3, Sum: 30, Avg: &avg, Min: i64(1), P50: i64(5), Max: i64(9)},
		Segments: []tracker.InsightSegment{{Key: "1", Label: "Urgent"}},
		Slices: []tracker.InsightSlice{
			{Key: "a", Label: "=cmd, \"x\"", Stats: tracker.InsightStats{Count: 2, Sum: 20},
				Segments: []tracker.InsightSegmentStats{{Key: "1", Stats: tracker.InsightStats{Count: 1, Sum: 5}}, {Key: "9", Stats: tracker.InsightStats{Count: 1}}}},
		},
	}
	rec := httptest.NewRecorder()
	writeInsightsCSV(rec, in)
	if ct := rec.Header().Get("Content-Type"); ct != "text/csv; charset=utf-8" {
		t.Errorf("content type %q", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); cd != `attachment; filename="insights-cycleTime-assignee.csv"` {
		t.Errorf("disposition %q", cd)
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("headers %v", rec.Header())
	}
	want := strings.Join([]string{
		"slice_by,segment_by,group,segment,count,sum,avg,min,p25,p50,p75,p90,p95,max,unit",
		"assignee,priority,Total,,3,30,3.46,1,,5,,,,9,seconds",
		`assignee,priority,"'=cmd, ""x""",,2,20,,,,,,,,,seconds`,
		`assignee,priority,"'=cmd, ""x""",Urgent,1,5,,,,,,,,,seconds`,
		`assignee,priority,"'=cmd, ""x""",9,1,0,,,,,,,,,seconds`,
	}, "\r\n") + "\r\n"
	if got := rec.Body.String(); got != want {
		t.Errorf("csv:\n%q\nwant\n%q", got, want)
	}
}

// The formula guard is csvSafe: a name that starts with | or with spaces before = is quoted as text, and a name with
// a line break stays one quoted cell. With no slice only the Total row is written.
func TestWriteInsightsCSV_GuardsAndNoSlice(t *testing.T) {
	in := tracker.Insights{
		Measure: "count", Unit: "issues", Slice: "label", Segment: "none",
		Slices: []tracker.InsightSlice{
			{Key: "1", Label: "|x"},
			{Key: "2", Label: "  =y"},
			{Key: "3", Label: "a\nb"},
		},
	}
	rec := httptest.NewRecorder()
	writeInsightsCSV(rec, in)
	got := rec.Body.String()
	for _, want := range []string{",'|x,,0,0,", ",'  =y,,0,0,", ",\"a\r\nb\",,0,0,"} {
		if !strings.Contains(got, want) {
			t.Errorf("csv lacks %q:\n%q", want, got)
		}
	}
	rec = httptest.NewRecorder()
	writeInsightsCSV(rec, tracker.Insights{Measure: "count", Unit: "issues", Slice: "none", Segment: "none"})
	if lines := strings.Count(rec.Body.String(), "\r\n"); lines != 2 {
		t.Errorf("no slice: %d lines in %q", lines, rec.Body.String())
	}
}
