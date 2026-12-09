package api

import (
	"encoding/csv"
	"math"
	"net/http"
	"strconv"

	"devops/internal/tracker"
)

// writeInsightsCSV answers GET /insights?format=csv (LAUN-426, decisions-T101 #23): the SAME table the page shows
// and the browser CSV holds, one row per total, group, and group and segment. It is built from the result the
// route already computed under the caller's team access, so it holds group names and numbers only: never an issue
// title or text, never a point. A group name that starts with = + - @ gets a leading quote (csvSafe). Times are
// seconds. Columns, rows and number formats are those of the web's "Export CSV"; the formula guard is the wider csvSafe.
func writeInsightsCSV(w http.ResponseWriter, in tracker.Insights) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="insights-`+in.Measure+`-`+in.Slice+`.csv"`)
	h.Set("Cache-Control", "private, no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	_ = cw.Write([]string{"slice_by", "segment_by", "group", "segment", "count", "sum", "avg", "min", "p25", "p50", "p75", "p90", "p95", "max", "unit"})
	i64 := func(p *int64) string {
		if p == nil {
			return ""
		}
		return strconv.FormatInt(*p, 10)
	}
	row := func(group, segment string, st tracker.InsightStats) {
		avg := ""
		if st.Avg != nil {
			avg = strconv.FormatFloat(math.Round(*st.Avg*100)/100, 'f', -1, 64)
		}
		_ = cw.Write([]string{in.Slice, in.Segment, csvSafe(group), csvSafe(segment),
			strconv.FormatInt(st.Count, 10), strconv.FormatInt(st.Sum, 10), avg,
			i64(st.Min), i64(st.P25), i64(st.P50), i64(st.P75), i64(st.P90), i64(st.P95), i64(st.Max), in.Unit})
	}
	label := make(map[string]string, len(in.Segments))
	for _, sg := range in.Segments {
		label[sg.Key] = sg.Label
	}
	row("Total", "", in.Total)
	for _, sl := range in.Slices {
		row(sl.Label, "", sl.Stats)
		for _, sg := range sl.Segments {
			name, ok := label[sg.Key]
			if !ok {
				name = sg.Key
			}
			row(sl.Label, name, sg.Stats)
		}
	}
	cw.Flush()
}
