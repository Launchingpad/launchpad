package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"devops/internal/auth"
	"devops/internal/httpx"
)

// Insights (LAUN-304, decisions-T101-insights.md): one measure over the issues
// the caller may read, sliced by one dimension and optionally segmented by
// another. The rows are chosen by listWhere, the filter of GET /issues, whose
// first predicates are the org and the team scope: nothing here is computed from
// a hidden row, and every group key comes from a visible row and a visible
// dimension row (#2).

// Caps (#12, #13).
var insightMaxRows = 100000 // a var so a test can lower it

// The group caps are vars so a test can lower them. Cells (slice x segment) are capped apart from the roll-ups
// (slices, segments), and the total is never capped, so a big level never starves another (#13).
var (
	insightMaxPoints = 1000
	insightMaxCells  = 20000
	insightMaxRollup = 5000
)

const (
	insightMaxSlices   = 200
	insightMaxSegments = 20
	insightMaxBuckets  = 5000
	insightTimeoutMS   = "10000"
)

var (
	insightMeasures = []string{"count", "estimate", "cycleTime", "leadTime", "triageTime", "age"}
	insightDims     = []string{"team", "state", "stateType", "assignee", "creator", "label", "project", "milestone", "cycle", "priority", "created", "completed"}
	insightBuckets  = []string{"day", "week", "month"}
	// The flat list parameters that make no sense for an aggregate.
	insightRefused = []string{"orderBy", "sort", "full", "limit", "cursor"}
)

// InsightsQuery is a parsed GET /insights query string.
type InsightsQuery struct {
	Filter                  ListFilter
	Measure, Slice, Segment string
	Bucket                  string
	// TimeZone is an IANA name for the periods (LAUN-426, decisions-T101 #24); empty means the org's zone.
	TimeZone                     string
	Points, Cumulative           bool
	CreatedFrom, CreatedTo       *time.Time
	CompletedFrom, CompletedTo   *time.Time
	hasTimeSlice, hasTimeSegment bool
}

func isTimeDim(d string) bool { return d == "created" || d == "completed" }

// ParseInsightsQuery reads the insights parameters and leaves the rest to
// ParseListFilter, so a flat issue-list filter means the same here.
func ParseInsightsQuery(v url.Values, now time.Time) (InsightsQuery, error) {
	q := InsightsQuery{Measure: "count", Slice: "none", Bucket: "week"}
	rest := url.Values{}
	for k, vals := range v {
		rest[k] = vals
	}
	for _, k := range insightRefused {
		if _, ok := rest[k]; ok {
			return q, httpx.Invalid("unknown query parameter %q", k)
		}
	}
	take := func(name string) string {
		s := rest.Get(name)
		delete(rest, name)
		return strings.TrimSpace(s)
	}
	pick := func(name, def string, allowed []string) (string, error) {
		s := take(name)
		if s == "" {
			return def, nil
		}
		if !slices.Contains(allowed, s) {
			return "", httpx.Invalid("%s must be one of %s", name, strings.Join(allowed, ", "))
		}
		return s, nil
	}
	var err error
	if q.Measure, err = pick("measure", "count", insightMeasures); err != nil {
		return q, err
	}
	dims := append([]string{"none"}, insightDims...)
	if q.Slice, err = pick("slice", "none", dims); err != nil {
		return q, err
	}
	if q.Segment, err = pick("segment", "none", dims); err != nil {
		return q, err
	}
	if q.Bucket, err = pick("bucket", "week", insightBuckets); err != nil {
		return q, err
	}
	if tz := take("timeZone"); tz != "" {
		if _, zerr := LoadZone(tz); zerr != nil {
			return q, httpx.Invalid("timeZone must be an IANA name such as Europe/London")
		}
		q.TimeZone = tz
	}
	if q.Slice != "none" && q.Slice == q.Segment {
		return q, httpx.Invalid("segment must differ from slice")
	}
	if q.Points, err = parseBool(take("points")); err != nil {
		return q, httpx.Invalid("points must be true or false")
	}
	if q.Cumulative, err = parseBool(take("cumulative")); err != nil {
		return q, httpx.Invalid("cumulative must be true or false")
	}
	if q.Points && !slices.Contains([]string{"cycleTime", "leadTime", "triageTime", "age"}, q.Measure) {
		return q, httpx.Invalid("points needs a time measure (cycleTime, leadTime, triageTime or age)")
	}
	if q.Cumulative && !isTimeDim(q.Slice) {
		return q, httpx.Invalid("cumulative needs slice=created or slice=completed")
	}
	if q.Cumulative && q.Measure != "count" && q.Measure != "estimate" {
		return q, httpx.Invalid("cumulative needs measure=count or measure=estimate")
	}
	for name, dst := range map[string]**time.Time{"createdFrom": &q.CreatedFrom, "createdTo": &q.CreatedTo,
		"completedFrom": &q.CompletedFrom, "completedTo": &q.CompletedTo} {
		if s := take(name); s != "" {
			t, err := ParseTimeFilter(s, now)
			if err != nil {
				return q, httpx.Invalid("%s: %v", name, err)
			}
			*dst = &t
		}
	}
	if q.CreatedFrom != nil && q.CreatedTo != nil && !q.CreatedTo.After(*q.CreatedFrom) {
		return q, httpx.Invalid("createdTo must be after createdFrom")
	}
	if q.CompletedFrom != nil && q.CompletedTo != nil && !q.CompletedTo.After(*q.CompletedFrom) {
		return q, httpx.Invalid("completedTo must be after completedFrom")
	}
	if q.Filter, err = ParseListFilter(rest, now); err != nil {
		return q, err
	}
	return q, nil
}

// InsightStats are the numbers of one group. Count is the number of issues
// with a value for the measure; the percentiles are nearest-rank (#6) and absent
// for the count measure.
type InsightStats struct {
	Count int64    `json:"count"`
	Sum   int64    `json:"sum"`
	Avg   *float64 `json:"avg"`
	Min   *int64   `json:"min"`
	Max   *int64   `json:"max"`
	P25   *int64   `json:"p25"`
	P50   *int64   `json:"p50"`
	P75   *int64   `json:"p75"`
	P90   *int64   `json:"p90"`
	P95   *int64   `json:"p95"`
}

// InsightSegment is a legend entry; InsightSegmentStats is a segment's cell in a slice.
type InsightSegment struct {
	Key   string  `json:"key"`
	Label string  `json:"label"`
	Color *string `json:"color"`
	// Ref is the value of the GET /issues parameter that selects this group (a team key, a state name,
	// a state type, a username, a label name, a project id, a cycle id, a priority number, or "none"
	// for assignee and project), or nil where the list has none.
	Ref *string `json:"ref"`
}

type InsightSegmentStats struct {
	Key   string       `json:"key"`
	Stats InsightStats `json:"stats"`
}

// InsightSlice is one group on the x axis.
type InsightSlice struct {
	Key      string                `json:"key"`
	Label    string                `json:"label"`
	Color    *string               `json:"color"`
	Ref      *string               `json:"ref"`
	Stats    InsightStats          `json:"stats"`
	Segments []InsightSegmentStats `json:"segments"`
}

// InsightPoint is one issue of a scatterplot: an id and an identifier, never text (#3).
type InsightPoint struct {
	ID         string    `json:"id"`
	Identifier string    `json:"identifier"`
	At         time.Time `json:"at"`
	Value      int64     `json:"value"`
	Slice      *string   `json:"slice"`
	Segment    *string   `json:"segment"`
}

// Insights is the answer of GET /insights.
type Insights struct {
	Measure    string           `json:"measure"`
	Unit       string           `json:"unit"`
	Slice      string           `json:"slice"`
	Segment    string           `json:"segment"`
	Bucket     *string          `json:"bucket"`
	Cumulative bool             `json:"cumulative"`
	TimeZone   string           `json:"timeZone"`
	Rows       int              `json:"rows"`
	Total      InsightStats     `json:"total"`
	Slices     []InsightSlice   `json:"slices"`
	Segments   []InsightSegment `json:"segments"`
	Points     []InsightPoint   `json:"points"`
	Capped     []string         `json:"capped"`
}

// dimSQL is the SQL of one dimension over the base rows (alias b): the joins,
// and the columns key (never NULL), label, color and ord (a sort key, or NULL
// when the order is by count). prefix keeps two dimensions' aliases apart.
type dimSQL struct {
	join, key, label, color, ord, ref string
	ordered                           bool
}

// insightDim builds a dimension. A dimension row the caller may not see is not
// joined (the same predicate as the list), so it falls in the "none" group and
// is never named (#2).
func insightDim(org *auth.Org, kind, pfx, tz, bucket string, arg argFunc) dimSQL {
	d := insightDimSQL(org, kind, pfx, tz, bucket, arg)
	if d.ref == "" {
		d.ref = "NULL::text"
	}
	return d
}

func insightDimSQL(org *auth.Org, kind, pfx, tz, bucket string, arg argFunc) dimSQL {
	switch kind {
	case "team":
		return dimSQL{
			join: fmt.Sprintf(`/* scope: team */ JOIN teams %[1]st ON %[1]st.org_id = b.org_id AND %[1]st.id = b.team_id`, pfx),
			key:  pfx + "t.id::text", label: pfx + "t.name", color: "NULL::text", ord: "NULL::float8", ref: pfx + "t.key",
		}
	case "state":
		return dimSQL{key: "lower(b.state_name)", label: "b.state_name", color: "NULL::text", ord: "NULL::float8", ref: "b.state_name"}
	case "stateType":
		return dimSQL{key: "b.stype", label: `CASE b.stype WHEN 'triage' THEN 'Triage' WHEN 'backlog' THEN 'Backlog' WHEN 'unstarted' THEN 'Unstarted' WHEN 'started' THEN 'Started' WHEN 'completed' THEN 'Completed' ELSE 'Canceled' END`,
			color: "NULL::text", ordered: true, ref: "b.stype",
			ord: `(CASE b.stype WHEN 'triage' THEN 0 WHEN 'backlog' THEN 1 WHEN 'unstarted' THEN 2 WHEN 'started' THEN 3 WHEN 'completed' THEN 4 ELSE 5 END)::float8`}
	case "assignee", "creator":
		col, none := "b.assignee_id", "No assignee"
		if kind == "creator" {
			col, none = "b.creator_id", "No creator"
		}
		d := dimSQL{
			join:  fmt.Sprintf(`LEFT JOIN users %[1]su ON %[1]su.id = %[2]s`, pfx, col),
			key:   fmt.Sprintf(`COALESCE(%s::text, 'none')`, col),
			label: fmt.Sprintf(`COALESCE(NULLIF(%[1]su.name, ''), %[1]su.username, '%[2]s')`, pfx, none),
			color: "NULL::text", ord: "NULL::float8", ref: fmt.Sprintf(`%su.username`, pfx),
		}
		if kind == "assignee" {
			d.ref = fmt.Sprintf(`COALESCE(%su.username, 'none')`, pfx)
		}
		return d
	case "label":
		// A label the caller may not see (a team label of a hidden team) is not a
		// group; an issue with no visible label is in "none" (T20 #8).
		vis := func(l string) string {
			return `(` + l + `.team_id IS NULL OR ` + teamScope(org, l+".team_id", arg) + `)`
		}
		return dimSQL{
			join: fmt.Sprintf(`/* scope: team */ CROSS JOIN LATERAL (
				SELECT l.id, l.name, l.color FROM issue_labels il JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
				WHERE il.org_id = b.org_id AND il.issue_id = b.id AND %s
				UNION ALL
				SELECT NULL::uuid, NULL::text, NULL::text
				WHERE NOT EXISTS (SELECT 1 FROM issue_labels il2 JOIN labels l2 ON l2.org_id = il2.org_id AND l2.id = il2.label_id
					WHERE il2.org_id = b.org_id AND il2.issue_id = b.id AND %s)) %slb`, vis("l"), vis("l2"), pfx),
			key: fmt.Sprintf(`COALESCE(%slb.id::text, 'none')`, pfx), label: fmt.Sprintf(`COALESCE(%slb.name, 'No label')`, pfx),
			color: pfx + "lb.color", ord: "NULL::float8", ref: pfx + "lb.name",
		}
	case "project":
		return dimSQL{
			join: fmt.Sprintf(`/* scope: project */ LEFT JOIN projects %[1]sp ON %[1]sp.org_id = b.org_id AND %[1]sp.id = b.project_id AND %[2]s`, pfx, projectScope(org, pfx+"p", arg)),
			key:  fmt.Sprintf(`COALESCE(%sp.id::text, 'none')`, pfx), label: fmt.Sprintf(`COALESCE(%sp.name, 'No project')`, pfx),
			color: "NULL::text", ord: "NULL::float8", ref: fmt.Sprintf(`COALESCE(%sp.id::text, 'none')`, pfx),
		}
	case "milestone":
		return dimSQL{
			join: fmt.Sprintf(`/* scope: project */ LEFT JOIN milestones %[1]sm ON %[1]sm.org_id = b.org_id AND %[1]sm.id = b.milestone_id
				AND EXISTS (SELECT 1 FROM projects %[1]smp WHERE %[1]smp.org_id = %[1]sm.org_id AND %[1]smp.id = %[1]sm.project_id AND %[2]s)`, pfx, projectScope(org, pfx+"mp", arg)),
			key: fmt.Sprintf(`COALESCE(%sm.id::text, 'none')`, pfx), label: fmt.Sprintf(`COALESCE(%sm.name, 'No milestone')`, pfx),
			color: "NULL::text", ord: "NULL::float8",
		}
	case "cycle":
		return dimSQL{
			join:  fmt.Sprintf(`/* scope: team */ LEFT JOIN cycles %[1]sc ON %[1]sc.org_id = b.org_id AND %[1]sc.id = b.cycle_id AND %[2]s`, pfx, teamScope(org, pfx+"c.team_id", arg)),
			key:   fmt.Sprintf(`COALESCE(%sc.id::text, 'none')`, pfx),
			label: fmt.Sprintf(`COALESCE(b.team_key || ' ' || COALESCE(%[1]sc.name, 'Cycle ' || %[1]sc.number), 'No cycle')`, pfx),
			color: "NULL::text", ordered: true, ref: fmt.Sprintf(`%sc.id::text`, pfx),
			ord: fmt.Sprintf(`COALESCE(extract(epoch FROM %sc.starts_at), 1e15)::float8`, pfx),
		}
	case "priority":
		return dimSQL{key: "b.priority::text", label: `CASE b.priority WHEN 1 THEN 'Urgent' WHEN 2 THEN 'High' WHEN 3 THEN 'Medium' WHEN 4 THEN 'Low' ELSE 'No priority' END`,
			color: "NULL::text", ordered: true, ref: "b.priority::text", ord: `(CASE b.priority WHEN 0 THEN 5 ELSE b.priority END)::float8`}
	default: // created, completed
		col := "b.created_at"
		if kind == "completed" {
			col = "b.completed_at"
		}
		local := fmt.Sprintf(`date_trunc(%s::text, %s AT TIME ZONE %s::text)`, arg(bucket), col, arg(tz))
		return dimSQL{key: fmt.Sprintf(`to_char(%s, 'YYYY-MM-DD')`, local), label: fmt.Sprintf(`to_char(%s, 'YYYY-MM-DD')`, local),
			color: "NULL::text", ordered: true, ord: fmt.Sprintf(`extract(epoch FROM %s)::float8`, local)}
	}
}

// Insights runs the aggregate. The caller's team access is in the WHERE of
// the base rows (listWhere), before any grouping.
func (s *Service) Insights(ctx context.Context, org *auth.Org, p *auth.Principal, q InsightsQuery) (Insights, error) {
	now := s.now()
	tz, err := s.q.GetOrgTimeZone(ctx, org.ID)
	if err != nil {
		return Insights{}, fmt.Errorf("org time zone: %w", err)
	}
	if _, err := LoadZone(tz); err != nil {
		tz = "UTC"
	}
	if q.TimeZone != "" {
		tz = q.TimeZone // the person's own zone: periods only, the access rules are unchanged
	}
	args := []any{org.ID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where, _, _, _, _, err := s.listWhere(ctx, org, p, q.Filter, arg)
	if err != nil {
		return Insights{}, err
	}
	// The caller's team scope again, here in the aggregate's own text: the rows
	// come from the caller's visible teams whatever listWhere does (#2).
	where = append(where, teamScope(org, "i.team_id", arg))
	// The measure: its value v and the x of a point, the rows it keeps (#5).
	v, x, lateral := "1::bigint", "i.created_at", ""
	secs := func(a, b string) string {
		d := "(" + a + " - " + b + ")"
		return "(CASE WHEN " + d + " IS NULL THEN NULL ELSE GREATEST(0, floor(extract(epoch FROM " + d + "))) END)::bigint"
	}
	// A row with no value for the measure has v NULL and is left out of the groups (not of `rows`): a
	// canceled issue has no completed_at, a reopened one has cleared it, and an issue completed straight from
	// Backlog has started_at = completed_at, so it has no cycle time (#5).
	switch q.Measure {
	case "estimate":
		v = "i.estimate::bigint"
	case "cycleTime":
		v, x = "CASE WHEN i.started_at IS NOT NULL AND i.completed_at > i.started_at THEN "+secs("i.completed_at", "i.started_at")+" END", "i.completed_at"
	case "leadTime":
		v, x = secs("i.completed_at", "i.created_at"), "i.completed_at"
	case "triageTime":
		lateral = `/* scope: team */ LEFT JOIN LATERAL (SELECT min(sc.created_at) AS left_at FROM issue_state_changes sc
			JOIN workflow_states fs ON fs.org_id = sc.org_id AND fs.id = sc.from_state_id
			WHERE sc.org_id = i.org_id AND sc.issue_id = i.id AND fs.type = 'triage') tl ON true`
		v, x = secs("tl.left_at", "i.created_at"), "tl.left_at"
	case "age":
		v = "CASE WHEN s.type NOT IN ('completed', 'canceled') THEN " + secs(arg(now)+"::timestamptz", "i.created_at") + " END"
	}
	for _, b := range []struct {
		col string
		t   *time.Time
		op  string
	}{{"i.created_at", q.CreatedFrom, ">="}, {"i.created_at", q.CreatedTo, "<"},
		{"i.completed_at", q.CompletedFrom, ">="}, {"i.completed_at", q.CompletedTo, "<"}} {
		if b.t != nil {
			where = append(where, b.col+" "+b.op+" "+arg(*b.t))
		}
	}
	if q.Slice == "completed" || q.Segment == "completed" {
		where = append(where, "i.completed_at IS NOT NULL")
	}
	base := `/* scope: team */
WITH base AS MATERIALIZED (
	SELECT i.org_id, i.id, i.team_id, t.key AS team_key, i.number, s.name AS state_name, s.type AS stype, i.priority,
	       i.assignee_id, i.creator_id, i.project_id, i.milestone_id, i.cycle_id, i.created_at, i.completed_at,
	       ` + v + ` AS v, ` + x + ` AS x, /* scope: team */
	       row_number() OVER (ORDER BY i.created_at DESC, i.id DESC) AS rn
	FROM issues i
	JOIN teams t           ON t.org_id = i.org_id AND t.id = i.team_id
	JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
	LEFT JOIN users a      ON a.id = i.assignee_id
	LEFT JOIN users c      ON c.id = i.creator_id
	` + lateral + `
	WHERE ` + strings.Join(where, " AND ") + `
	ORDER BY i.created_at DESC, i.id DESC
	LIMIT ` + strconv.Itoa(insightMaxRows+1) + `
)`
	hasS, hasG := q.Slice != "none", q.Segment != "none"
	sd, gd := dimSQL{key: "NULL::text", label: "NULL::text", color: "NULL::text", ord: "NULL::float8", ref: "NULL::text"}, dimSQL{key: "NULL::text", label: "NULL::text", color: "NULL::text", ord: "NULL::float8", ref: "NULL::text"}
	if hasS {
		sd = insightDim(org, q.Slice, "s_", tz, q.Bucket, arg)
	}
	if hasG {
		gd = insightDim(org, q.Segment, "g_", tz, q.Bucket, arg)
	}
	cells := base + `,
cells AS MATERIALIZED (
	SELECT b.id, b.team_key || '-' || b.number AS ident, b.x, b.v, ` +
		sd.key + ` AS sk, ` + sd.label + ` AS sl, ` + sd.color + ` AS scol, ` + sd.ord + ` AS sord, ` + sd.ref + ` AS sref, ` +
		gd.key + ` AS gk, ` + gd.label + ` AS gl, ` + gd.color + ` AS gcol, ` + gd.ord + ` AS gord, ` + gd.ref + ` AS gref,
		(SELECT max(rn) FROM base) AS maxrn
	FROM base b ` + sd.join + ` ` + gd.join + `
	WHERE b.rn <= ` + strconv.Itoa(insightMaxRows) + ` AND b.v IS NOT NULL
)`
	pct := func(f string) string {
		if q.Measure == "count" {
			return "NULL::bigint"
		}
		return "percentile_disc(" + f + ") WITHIN GROUP (ORDER BY v)"
	}
	// One part per level. A label slice or segment repeats an issue once per
	// label, so every roll-up reads each issue once per group key (DISTINCT ON):
	// the total counts an issue once however many labels it has (#8).
	part := func(lvl int, sk, gk, from, group string, limit int) string {
		lim := ""
		if limit > 0 {
			lim = " LIMIT " + strconv.Itoa(limit+1)
		}
		return `(SELECT ` + strconv.Itoa(lvl) + ` AS lvl, ` + sk + ` AS sk, ` + gk + ` AS gk,
	max(sl) AS sl, max(scol) AS scol, max(sord) AS sord, max(gl) AS gl, max(gcol) AS gcol, max(gord) AS gord, max(sref) AS sref, max(gref) AS gref, (SELECT max(rn) FROM base) AS maxrn,
	count(*) AS n, COALESCE(sum(v), 0)::bigint AS sm, avg(v)::float8 AS av, min(v) AS mn, max(v) AS mx,
	` + pct("0.25") + ` AS p25, ` + pct("0.5") + ` AS p50, ` + pct("0.75") + ` AS p75, ` + pct("0.9") + ` AS p90, ` + pct("0.95") + ` AS p95
FROM ` + from + group + lim + `)`
	}
	null := "NULL::text"
	var parts []string
	if hasS && hasG {
		parts = append(parts, part(3, "sk", "gk", "cells", " GROUP BY sk, gk", insightMaxCells))
	}
	if hasS {
		parts = append(parts, part(1, "sk", null, "(SELECT DISTINCT ON (id, sk) * FROM cells) d", " GROUP BY sk", insightMaxRollup))
	}
	if hasG {
		parts = append(parts, part(2, null, "gk", "(SELECT DISTINCT ON (id, gk) * FROM cells) d", " GROUP BY gk", insightMaxRollup))
	}
	parts = append(parts, part(0, null, null, "(SELECT DISTINCT ON (id) * FROM cells) d", "", 0))
	groupSQL := cells + "\nSELECT * FROM (\n" + strings.Join(parts, "\nUNION ALL\n") + "\n) g ORDER BY lvl"
	pointSQL := cells + `
SELECT id::text, ident, x, v, sk, gk FROM cells ORDER BY x DESC, id DESC LIMIT ` + strconv.Itoa(insightMaxPoints+1)

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return Insights{}, fmt.Errorf("insights begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT set_config('statement_timeout', '"+insightTimeoutMS+"', true)"); err != nil {
		return Insights{}, fmt.Errorf("insights timeout: %w", err)
	}
	if q.TimeZone != "" {
		// Go and Postgres keep their own zone databases: a name Go loads may be unknown to Postgres, which would be
		// a 500 in the query below. Ask Postgres, so the answer for such a name is the same 400.
		var known bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM pg_timezone_names WHERE name = $1)", q.TimeZone).Scan(&known); err != nil {
			return Insights{}, fmt.Errorf("insights zone: %w", err)
		}
		if !known {
			return Insights{}, httpx.Invalid("timeZone must be an IANA name such as Europe/London")
		}
	}
	rows, err := tx.Query(ctx, groupSQL, args...)
	if err != nil {
		return Insights{}, insightsErr(err)
	}
	var (
		total  = InsightStats{}
		sliceG = map[string]*insightGroup{}
		segG   = map[string]*insightGroup{}
		cellS  = map[[2]string]InsightStats{}
		capped []string
		maxrn  int
		nlvl   [4]int
	)
	for rows.Next() {
		var (
			lvl                                    int
			sk, gk, sl, gl, scol, gcol, sref, gref *string
			sord, gord                             *float64
			mr                                     *int64
			st                                     InsightStats
		)
		if err := rows.Scan(&lvl, &sk, &gk, &sl, &scol, &sord, &gl, &gcol, &gord, &sref, &gref, &mr, &st.Count, &st.Sum, &st.Avg, &st.Min, &st.Max,
			&st.P25, &st.P50, &st.P75, &st.P90, &st.P95); err != nil {
			rows.Close()
			return Insights{}, fmt.Errorf("scan insights: %w", err)
		}
		if mr != nil && int(*mr) > maxrn {
			maxrn = int(*mr)
		}
		nlvl[lvl]++
		if lim := map[int]int{3: insightMaxCells, 1: insightMaxRollup, 2: insightMaxRollup}[lvl]; lim > 0 && nlvl[lvl] > lim {
			capped = appendOnce(capped, "groups")
			continue
		}
		str := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		switch {
		case lvl == 3:
			cellS[[2]string{*sk, *gk}] = st
		case lvl == 1:
			sliceG[*sk] = &insightGroup{key: *sk, label: str(sl), color: scol, ref: sref, ord: sord, st: st}
		case lvl == 2:
			segG[*gk] = &insightGroup{key: *gk, label: str(gl), color: gcol, ref: gref, ord: gord, st: st}
		default:
			total = st
		}
	}
	if err := rows.Err(); err != nil {
		return Insights{}, insightsErr(err)
	}
	rows.Close()
	if maxrn > insightMaxRows {
		capped = appendOnce(capped, "rows")
	}

	var points []InsightPoint
	if q.Points {
		pr, err := tx.Query(ctx, pointSQL, args...)
		if err != nil {
			return Insights{}, insightsErr(err)
		}
		for pr.Next() {
			var pt InsightPoint
			var sk, gk *string
			if err := pr.Scan(&pt.ID, &pt.Identifier, &pt.At, &pt.Value, &sk, &gk); err != nil {
				pr.Close()
				return Insights{}, fmt.Errorf("scan insight point: %w", err)
			}
			if hasS {
				pt.Slice = sk
			}
			if hasG {
				pt.Segment = gk
			}
			pt.At = pt.At.UTC()
			points = append(points, pt)
		}
		if err := pr.Err(); err != nil {
			return Insights{}, insightsErr(err)
		}
		pr.Close()
		if len(points) > insightMaxPoints {
			points = points[:insightMaxPoints]
			capped = appendOnce(capped, "points")
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Insights{}, fmt.Errorf("insights commit: %w", err)
	}

	// Segments: the top by count (or the order of the dimension), at most 20.
	less := func(ordered bool) func(a, b *insightGroup) int {
		return func(a, b *insightGroup) int {
			if ordered && a.ord != nil && b.ord != nil && *a.ord != *b.ord {
				if *a.ord < *b.ord {
					return -1
				}
				return 1
			}
			if !ordered && a.st.Count != b.st.Count {
				if a.st.Count > b.st.Count {
					return -1
				}
				return 1
			}
			if c := strings.Compare(a.label, b.label); c != 0 {
				return c
			}
			return strings.Compare(a.key, b.key)
		}
	}
	sorted := func(m map[string]*insightGroup, ordered bool) []*insightGroup {
		out := make([]*insightGroup, 0, len(m))
		for _, g := range m {
			out = append(out, g)
		}
		slices.SortFunc(out, less(ordered))
		return out
	}
	segs := sorted(segG, insightOrdered(q.Segment))
	if len(segs) > insightMaxSegments {
		if insightOrdered(q.Segment) {
			// Keep the most populated, then restore the dimension order.
			slices.SortStableFunc(segs, less(false))
			segs = segs[:insightMaxSegments]
			slices.SortFunc(segs, less(true))
		} else {
			segs = segs[:insightMaxSegments]
		}
		capped = appendOnce(capped, "segments")
	}
	sliceList := sorted(sliceG, insightOrdered(q.Slice))
	if isTimeDim(q.Slice) {
		var err error
		if sliceList, err = fillBuckets(sliceList, q.Bucket); err != nil {
			return Insights{}, err
		}
	}
	out := Insights{
		Measure: q.Measure, Unit: insightUnit(q.Measure), Slice: q.Slice, Segment: q.Segment,
		Cumulative: q.Cumulative, TimeZone: tz,
		Rows: min(maxrn, insightMaxRows), Total: total,
		Slices: []InsightSlice{}, Segments: []InsightSegment{}, Points: points, Capped: capped,
	}
	if out.Points == nil {
		out.Points = []InsightPoint{}
	}
	if out.Capped == nil {
		out.Capped = []string{}
	}
	if isTimeDim(q.Slice) || isTimeDim(q.Segment) {
		b := q.Bucket
		out.Bucket = &b
	}
	if q.Measure == "count" {
		out.Total = countOnly(out.Total)
	}
	for _, g := range segs {
		out.Segments = append(out.Segments, InsightSegment{Key: g.key, Label: g.label, Color: g.color, Ref: g.ref})
	}
	run := map[string]InsightStats{} // running totals per segment, and "" for the slice itself
	for _, g := range sliceList {
		sl := InsightSlice{Key: g.key, Label: g.label, Color: g.color, Ref: g.ref, Stats: g.st, Segments: []InsightSegmentStats{}}
		if q.Measure == "count" {
			sl.Stats = countOnly(sl.Stats)
		}
		for _, sg := range segs {
			st := cellS[[2]string{g.key, sg.key}]
			if q.Measure == "count" {
				st = countOnly(st)
			}
			if q.Cumulative {
				r := run[sg.key]
				r.Count, r.Sum = r.Count+st.Count, r.Sum+st.Sum
				run[sg.key] = r
				st = InsightStats{Count: r.Count, Sum: r.Sum}
			}
			sl.Segments = append(sl.Segments, InsightSegmentStats{Key: sg.key, Stats: st})
		}
		if q.Cumulative {
			r := run[""]
			r.Count, r.Sum = r.Count+sl.Stats.Count, r.Sum+sl.Stats.Sum
			run[""] = r
			sl.Stats = InsightStats{Count: r.Count, Sum: r.Sum}
		}
		out.Slices = append(out.Slices, sl)
	}
	if len(out.Slices) > insightMaxSlices {
		if isTimeDim(q.Slice) {
			out.Slices = out.Slices[len(out.Slices)-insightMaxSlices:] // the latest periods
		} else {
			out.Slices = out.Slices[:insightMaxSlices]
		}
		out.Capped = appendOnce(out.Capped, "slices")
	}
	return out, nil
}

func countOnly(s InsightStats) InsightStats { return InsightStats{Count: s.Count, Sum: s.Sum} }

func insightOrdered(dim string) bool {
	return dim == "stateType" || dim == "cycle" || dim == "priority" || isTimeDim(dim)
}

func insightUnit(measure string) string {
	switch measure {
	case "count":
		return "issues"
	case "estimate":
		return "points"
	}
	return "seconds"
}

func appendOnce(s []string, v string) []string {
	if slices.Contains(s, v) {
		return s
	}
	return append(s, v)
}

// insightsErr turns a statement timeout into 503 (#13); the text names no row.
func insightsErr(err error) error {
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "57014" {
		e := httpx.Errorf(503, httpx.CodeOverloaded, "insights took too long; use a narrower filter or date range")
		e.RetryAfter = 5
		return e
	}
	return fmt.Errorf("insights: %w", err)
}

// insightGroup is a slice or a segment while the answer is built.
type insightGroup struct {
	key, label string
	color, ref *string
	ord        *float64
	st         InsightStats
}

// fillBuckets adds the empty periods between the first and the last (#7). A
// span over insightMaxBuckets is a 400 (#12). list is in time order, and its
// keys are the first local date of each bucket.
func fillBuckets(list []*insightGroup, bucket string) ([]*insightGroup, error) {
	if len(list) < 2 {
		return list, nil
	}
	first, err1 := time.Parse(time.DateOnly, list[0].key)
	last, err2 := time.Parse(time.DateOnly, list[len(list)-1].key)
	if err1 != nil || err2 != nil {
		return list, nil
	}
	step := func(t time.Time) time.Time {
		switch bucket {
		case "day":
			return t.AddDate(0, 0, 1)
		case "month":
			return t.AddDate(0, 1, 0)
		}
		return t.AddDate(0, 0, 7)
	}
	have := make(map[string]*insightGroup, len(list))
	for _, g := range list {
		have[g.key] = g
	}
	var out []*insightGroup
	for t := first; !t.After(last); t = step(t) {
		if len(out) >= insightMaxBuckets {
			return nil, httpx.Invalid("the date range holds more than %d %s periods; use a longer bucket or a shorter range", insightMaxBuckets, bucket)
		}
		k := t.Format(time.DateOnly)
		g := have[k]
		if g == nil {
			g = &insightGroup{key: k, label: k}
		}
		out = append(out, g)
	}
	return out, nil
}
