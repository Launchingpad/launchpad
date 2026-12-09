package tracker_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/tracker"
)

// LAUN-304 (decisions-T101): the aggregate, with the clock injected and the
// expected numbers worked out by hand from the dates below.

var insightNow = time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)

func ts(m, d, h int) time.Time { return time.Date(2026, time.Month(m), d, h, 0, 0, 0, time.UTC) }

type insEnv struct {
	*cycEnv
	team2 uuid.UUID
}

func newInsEnv(t *testing.T) *insEnv {
	t.Helper()
	e := &insEnv{cycEnv: newCycEnv(t)}
	e.svc.SetClock(func() time.Time { return insightNow })
	e.exec(`DELETE FROM issues WHERE org_id = $1`, e.org.ID)
	tb, err := tracker.CreateTeamTx(context.Background(), e.q, e.org.ID, "BBB", "Team B", "")
	if err != nil {
		t.Fatal(err)
	}
	e.team2 = tb.ID
	return e
}

func (e *insEnv) stateOf(team uuid.UUID, typ string) uuid.UUID {
	e.t.Helper()
	var id uuid.UUID
	err := e.pool.QueryRow(context.Background(), `SELECT id FROM workflow_states WHERE team_id = $1 AND type = $2 ORDER BY position LIMIT 1`, team, typ).Scan(&id)
	if err != nil {
		e.exec(`INSERT INTO workflow_states (org_id, team_id, name, type, position) VALUES ($1, $2, $3, $4, 99)`, e.org.ID, team, "T-"+typ, typ)
		if err := e.pool.QueryRow(context.Background(), `SELECT id FROM workflow_states WHERE team_id = $1 AND type = $2 LIMIT 1`, team, typ).Scan(&id); err != nil {
			e.t.Fatal(err)
		}
	}
	return id
}

type seed struct {
	team               string
	teamID             uuid.UUID
	typ                string
	created            time.Time
	started, completed *time.Time
	est                *int
	prio               int
	left               *time.Time // leaves Triage at this time
	assignee           *uuid.UUID
}

func tp(t time.Time) *time.Time { return &t }
func ip(i int) *int             { return &i }

func (e *insEnv) mk(s seed) uuid.UUID {
	e.t.Helper()
	if s.team == "" {
		s.team, s.teamID = "ORB", e.team.ID
	}
	is, err := e.svc.CreateIssue(context.Background(), e.org, e.chen, tracker.CreateIssueInput{Team: s.team, Title: "secret title " + s.typ})
	if err != nil {
		e.t.Fatal(err)
	}
	id := is.ID
	e.exec(`UPDATE issues SET created_at = $2, started_at = $3, completed_at = $4, state_id = $5, estimate = $6, priority = $7, assignee_id = $8 WHERE id = $1`,
		id, s.created, s.started, s.completed, e.stateOf(s.teamID, s.typ), s.est, s.prio, s.assignee)
	e.exec(`DELETE FROM issue_state_changes WHERE issue_id = $1`, id)
	if s.left != nil {
		e.exec(`INSERT INTO issue_state_changes (org_id, issue_id, from_state_id, to_state_id, created_at) VALUES ($1, $2, $3, $4, $5)`,
			e.org.ID, id, e.stateOf(s.teamID, "triage"), e.stateOf(s.teamID, "backlog"), *s.left)
	}
	return id
}

func (e *insEnv) run(org *auth.Org, query string) tracker.Insights {
	e.t.Helper()
	out, err := e.runErr(org, query)
	if err != nil {
		e.t.Fatalf("insights %q: %v", query, err)
	}
	return out
}

func (e *insEnv) runErr(org *auth.Org, query string) (tracker.Insights, error) {
	v, err := url.ParseQuery(query)
	if err != nil {
		e.t.Fatal(err)
	}
	q, err := tracker.ParseInsightsQuery(v, insightNow)
	if err != nil {
		return tracker.Insights{}, err
	}
	return e.svc.Insights(context.Background(), org, e.chen, q)
}

// The standard data set (team ORB, all UTC):
//
//	A completed  created 11-02 10:00 started 11-03 10:00 completed 11-05 10:00  est 3  prio 1  cycle 2d lead 3d
//	B completed  created 11-02 12:00 started 11-04 12:00 completed 11-09 12:00  est 5  prio 2  cycle 5d lead 7d
//	C completed  created 11-03 00:00 started 11-03 12:00 completed 11-03 18:00  est 1  prio 3  cycle 6h lead 18h
//	D started    created 11-04 00:00                                           no est prio 0  age 6.5d
//	E backlog    created 11-09 12:00                                           est 2  prio 4  age 1d
//	F backlog    created 11-05 00:00 left Triage 11-05 06:00                              triage 6h
//	G backlog    created 11-06 00:00 left Triage 11-06 02:00                              triage 2h
func (e *insEnv) standard() {
	e.mk(seed{typ: "completed", created: ts(11, 2, 10), started: tp(ts(11, 3, 10)), completed: tp(ts(11, 5, 10)), est: ip(3), prio: 1})
	e.mk(seed{typ: "completed", created: ts(11, 2, 12), started: tp(ts(11, 4, 12)), completed: tp(ts(11, 9, 12)), est: ip(5), prio: 2})
	e.mk(seed{typ: "completed", created: ts(11, 3, 0), started: tp(ts(11, 3, 12)), completed: tp(ts(11, 3, 18)), est: ip(1), prio: 3})
	e.mk(seed{typ: "started", created: ts(11, 4, 0), started: tp(ts(11, 5, 0)), prio: 0})
	e.mk(seed{typ: "backlog", created: ts(11, 9, 12), est: ip(2), prio: 4})
	e.mk(seed{typ: "backlog", created: ts(11, 5, 0), left: tp(ts(11, 5, 6))})
	e.mk(seed{typ: "backlog", created: ts(11, 6, 0), left: tp(ts(11, 6, 2))})
}

func i64(p *int64) int64 {
	if p == nil {
		return -1
	}
	return *p
}

func TestInsights_Measures(t *testing.T) {
	e := newInsEnv(t)
	e.standard()

	// count: 7 issues; by state type, in workflow order.
	c := e.run(e.org, "measure=count&slice=stateType")
	if c.Total.Count != 7 || c.Total.Sum != 7 || c.Unit != "issues" || c.Total.P50 != nil {
		t.Fatalf("count total = %+v", c.Total)
	}
	var got []string
	for _, s := range c.Slices {
		got = append(got, s.Key+"="+itoa(s.Stats.Count))
	}
	if strings.Join(got, ",") != "backlog=3,started=1,completed=3" {
		t.Errorf("by state type = %v", got)
	}

	// estimate: A3 + B5 + C1 + E2 = 11 over 4 issues (D, F, G have none).
	est := e.run(e.org, "measure=estimate")
	if est.Total.Count != 4 || est.Total.Sum != 11 || est.Unit != "points" || i64(est.Total.Max) != 5 || i64(est.Total.Min) != 1 {
		t.Errorf("estimate total = %+v", est.Total)
	}

	// cycle time: 6h, 2d, 5d = 21600, 172800, 432000. Nearest rank over n=3:
	// p25 -> rank 1, p50 -> rank 2, p75, p90, p95 -> rank 3.
	ct := e.run(e.org, "measure=cycleTime").Total
	if ct.Count != 3 || ct.Sum != 626400 || *ct.Avg != 208800 || i64(ct.Min) != 21600 || i64(ct.Max) != 432000 ||
		i64(ct.P25) != 21600 || i64(ct.P50) != 172800 || i64(ct.P75) != 432000 || i64(ct.P90) != 432000 || i64(ct.P95) != 432000 {
		t.Errorf("cycle time = %+v", ct)
	}
	// lead time: 18h, 3d, 7d = 64800, 259200, 604800.
	lt := e.run(e.org, "measure=leadTime").Total
	if lt.Count != 3 || lt.Sum != 928800 || i64(lt.P50) != 259200 || i64(lt.P25) != 64800 || i64(lt.P95) != 604800 {
		t.Errorf("lead time = %+v", lt)
	}
	// triage time: 6h and 2h; H-like issues never left Triage and are left out.
	tr := e.run(e.org, "measure=triageTime").Total
	if tr.Count != 2 || tr.Sum != 28800 || i64(tr.Min) != 7200 || i64(tr.P50) != 7200 || i64(tr.P75) != 21600 {
		t.Errorf("triage time = %+v", tr)
	}
	// age, with the injected clock (now = 11-10 12:00): D 6.5d, E 1d, F and G
	// (backlog, open) too. Completed issues are left out.
	age := e.run(e.org, "measure=age").Total
	// D 561600, E 86400, F 11-05 00:00 -> 5.5d = 475200, G 11-06 00:00 -> 4.5d = 388800.
	if age.Count != 4 || age.Sum != 561600+86400+475200+388800 || i64(age.Max) != 561600 || i64(age.Min) != 86400 {
		t.Errorf("age = %+v", age)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func TestInsights_PeriodsFillCumulativeAndSegments(t *testing.T) {
	e := newInsEnv(t)
	e.standard()

	// Weekly created: 11-02 (Monday) holds A B C D F G = 6, 11-09 holds E = 1.
	w := e.run(e.org, "slice=created&bucket=week")
	if len(w.Slices) != 2 || w.Slices[0].Key != "2026-11-02" || w.Slices[0].Stats.Count != 6 || w.Slices[1].Key != "2026-11-09" || w.Slices[1].Stats.Count != 1 {
		t.Fatalf("weekly created = %+v", w.Slices)
	}
	if w.Bucket == nil || *w.Bucket != "week" || w.TimeZone != "UTC" {
		t.Errorf("bucket/zone = %v %q", w.Bucket, w.TimeZone)
	}
	// Daily created, filled: 11-02 .. 11-09 is 8 days; counts 2,1,1,1,1,0,0,1.
	d := e.run(e.org, "slice=created&bucket=day")
	var counts []int64
	for _, s := range d.Slices {
		counts = append(counts, s.Stats.Count)
	}
	if len(counts) != 8 || counts[0] != 2 || counts[5] != 0 || counts[6] != 0 || counts[7] != 1 {
		t.Errorf("daily created = %v", counts)
	}
	// Burn-up: cumulative completed per day: 11-03 C, 11-05 A, 11-09 B.
	cum := e.run(e.org, "slice=completed&bucket=day&cumulative=true")
	var run []int64
	for _, s := range cum.Slices {
		run = append(run, s.Stats.Count)
	}
	if want := []int64{1, 1, 2, 2, 2, 2, 3}; !equal64(run, want) {
		t.Errorf("cumulative completed = %v, want %v", run, want)
	}
	if cum.Slices[0].Stats.Avg != nil || cum.Slices[0].Stats.P50 != nil {
		t.Error("cumulative must leave only count and sum")
	}
	// Monthly fill, a completed-slice drops the issues that are not completed from the total.
	if m := e.run(e.org, "slice=completed&bucket=month"); len(m.Slices) != 1 || m.Total.Count != 3 || m.Slices[0].Key != "2026-11-01" {
		t.Errorf("monthly completed = %+v total %+v", m.Slices, m.Total)
	}

	// Segment by priority, slice by stateType: cells are present for every segment.
	sg := e.run(e.org, "slice=stateType&segment=priority")
	if len(sg.Segments) != 5 || sg.Segments[0].Key != "1" || sg.Segments[4].Key != "0" {
		t.Fatalf("segments = %+v", sg.Segments)
	}
	for _, s := range sg.Slices {
		if len(s.Segments) != 5 {
			t.Errorf("slice %s has %d cells", s.Key, len(s.Segments))
		}
		if s.Key == "completed" && (s.Segments[0].Stats.Count != 1 || s.Segments[1].Stats.Count != 1 || s.Segments[2].Stats.Count != 1) {
			t.Errorf("completed cells = %+v", s.Segments)
		}
	}
	// Filters: completed from 11-04 keeps A and B only.
	if f := e.run(e.org, "measure=leadTime&completedFrom=2026-11-04"); f.Total.Count != 2 {
		t.Errorf("completedFrom total = %+v", f.Total)
	}
	if f := e.run(e.org, "createdTo=2026-11-03&createdFrom=2026-11-02"); f.Total.Count != 2 {
		t.Errorf("created range total = %+v", f.Total)
	}
	if f := e.run(e.org, "stateType=completed&priority=2"); f.Total.Count != 1 {
		t.Errorf("stateType+priority total = %+v", f.Total)
	}
}

func equal64(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestInsights_PointsLabelsAndInput(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	pts := e.run(e.org, "measure=cycleTime&points=true&slice=stateType")
	if len(pts.Points) != 3 || pts.Points[0].At != ts(11, 9, 12) || pts.Points[0].Value != 432000 || !strings.HasPrefix(pts.Points[0].Identifier, "ORB-") {
		t.Fatalf("points = %+v", pts.Points)
	}
	if pts.Points[0].Slice == nil || *pts.Points[0].Slice != "completed" {
		t.Errorf("point slice = %v", pts.Points[0].Slice)
	}
	// No title or text anywhere in the answer.
	if b, _ := json.Marshal(pts); strings.Contains(string(b), "secret title") {
		t.Error("the answer holds issue text")
	}

	// Labels: an issue with two labels is in both groups; the total counts it once.
	var l1, l2 uuid.UUID
	e.exec(`INSERT INTO labels (org_id, name) VALUES ($1, 'ins-bug'), ($1, 'ins-ui')`, e.org.ID)
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM labels WHERE org_id = $1 AND name = 'ins-bug'`, e.org.ID).Scan(&l1); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(context.Background(), `SELECT id FROM labels WHERE org_id = $1 AND name = 'ins-ui'`, e.org.ID).Scan(&l2); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO issue_labels (org_id, issue_id, label_id) SELECT org_id, id, $2 FROM issues WHERE org_id = $1 AND priority IN (1, 2)`, e.org.ID, l1)
	e.exec(`INSERT INTO issue_labels (org_id, issue_id, label_id) SELECT org_id, id, $2 FROM issues WHERE org_id = $1 AND priority = 1`, e.org.ID, l2)
	lb := e.run(e.org, "slice=label")
	by := map[string]int64{}
	for _, s := range lb.Slices {
		by[s.Label] = s.Stats.Count
	}
	if by["ins-bug"] != 2 || by["ins-ui"] != 1 || by["No label"] != 5 || lb.Total.Count != 7 {
		t.Errorf("label groups = %v total %d", by, lb.Total.Count)
	}

	for _, bad := range []string{
		"measure=nope", "slice=nope", "segment=assignee&slice=assignee", "bucket=year", "points=true&measure=count",
		"cumulative=true", "cumulative=true&slice=team", "limit=5", "orderBy=createdAt", "cursor=x", "full=true", "zzz=1",
		"createdFrom=2026-11-05&createdTo=2026-11-01", "points=maybe",
	} {
		if _, err := e.runErr(e.org, bad); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestInsights_Caps(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	// More than 5000 daily periods is refused.
	e.mk(seed{typ: "backlog", created: time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)})
	if _, err := e.runErr(e.org, "slice=created&bucket=day"); err == nil || !strings.Contains(err.Error(), "periods") {
		t.Errorf("a decade of days: %v", err)
	}
	// 250 labels: only 200 slices come back, and the cap is named.
	e.exec(`INSERT INTO labels (org_id, name) SELECT $1, 'l' || g FROM generate_series(1, 250) g`, e.org.ID)
	e.exec(`INSERT INTO issue_labels (org_id, issue_id, label_id) SELECT $1, (SELECT id FROM issues WHERE org_id = $1 LIMIT 1), id FROM labels WHERE org_id = $1`, e.org.ID)
	r := e.run(e.org, "slice=label")
	if len(r.Slices) != 200 || !contains(r.Capped, "slices") {
		t.Errorf("slices = %d capped = %v", len(r.Slices), r.Capped)
	}
	r = e.run(e.org, "slice=stateType&segment=label")
	if len(r.Segments) != 20 || !contains(r.Capped, "segments") {
		t.Errorf("segments = %d capped = %v", len(r.Segments), r.Capped)
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

// A caller who sees team ORB only: the aggregate reads no row of team BBB, and no
// group (team, label, project, assignee, cycle) is named after it.
func TestInsights_HiddenTeam(t *testing.T) {
	e := newInsEnv(t)
	ctx := context.Background()
	e.standard()
	var secretUser uuid.UUID
	e.exec(`INSERT INTO users (username, name, email) VALUES ('bbbonly', 'Hidden Person', 'bbbonly@example.com')`)
	if err := e.pool.QueryRow(ctx, `SELECT id FROM users WHERE username = 'bbbonly'`).Scan(&secretUser); err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'member')`, e.org.ID, secretUser)
	b1 := e.mk(seed{team: "BBB", teamID: e.team2, typ: "completed", created: ts(11, 2, 0), started: tp(ts(11, 2, 1)), completed: tp(ts(11, 8, 0)), est: ip(8), prio: 1, assignee: &secretUser})
	e.mk(seed{team: "BBB", teamID: e.team2, typ: "backlog", created: ts(11, 1, 0), left: tp(ts(11, 1, 5))})
	e.exec(`INSERT INTO labels (org_id, name, team_id) VALUES ($1, 'bbb-secret-label', $2)`, e.org.ID, e.team2)
	e.exec(`INSERT INTO issue_labels (org_id, issue_id, label_id) SELECT $1, $2, id FROM labels WHERE name = 'bbb-secret-label'`, e.org.ID, b1)
	pj, err := e.svc.CreateProject(ctx, e.org, e.chen, tracker.CreateProjectInput{Name: "bbb-secret-project", Teams: []string{"BBB"}})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`UPDATE issues SET project_id = $2 WHERE id = $1`, b1, pj.ID)
	e.exec(`INSERT INTO cycles (org_id, team_id, number, name, starts_at, ends_at) VALUES ($1, $2, 1, 'bbb-secret-cycle', $3, $4)`, e.org.ID, e.team2, ts(11, 1, 0), ts(11, 15, 0))
	e.exec(`UPDATE issues SET cycle_id = (SELECT id FROM cycles WHERE team_id = $2) WHERE id = $1`, b1, e.team2)

	restricted := *e.org
	restricted.Role = "member"
	restricted.Access = auth.TeamAccess{IDs: []uuid.UUID{e.team.ID}}

	all := e.run(e.org, "slice=team")
	if all.Total.Count != 9 || len(all.Slices) != 2 {
		t.Fatalf("admin total = %+v slices %d", all.Total, len(all.Slices))
	}
	for _, q := range []string{
		"slice=team", "slice=label", "slice=project", "slice=assignee", "slice=cycle", "slice=creator", "slice=milestone", "slice=state",
		"slice=stateType&segment=label", "slice=created&segment=project", "slice=priority&segment=assignee",
		"measure=cycleTime&points=true&slice=team", "measure=estimate&slice=assignee", "measure=triageTime", "measure=age&segment=cycle",
		"slice=label&label=bbb-secret-label", "project=bbb-secret-project&slice=project", "team=BBB",
	} {
		r := e.run(&restricted, q)
		b, _ := json.Marshal(r)
		for _, secret := range []string{"BBB", "Hidden Person", "bbb-secret", "bbbonly", "Team B", b1.String(), "secret title"} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%q: the answer names %q: %s", q, secret, b)
			}
		}
	}
	// The totals are exactly the visible rows.
	r := e.run(&restricted, "measure=estimate")
	if r.Total.Count != 4 || r.Total.Sum != 11 {
		t.Errorf("restricted estimate = %+v", r.Total)
	}
	if r := e.run(&restricted, "measure=triageTime"); r.Total.Count != 2 || r.Total.Sum != 28800 {
		t.Errorf("restricted triage = %+v", r.Total)
	}
	if r := e.run(&restricted, "measure=cycleTime"); r.Total.Count != 3 || i64(r.Total.Max) != 432000 {
		t.Errorf("restricted cycle = %+v", r.Total)
	}
	if r := e.run(&restricted, "slice=assignee"); r.Total.Count != 7 || len(r.Slices) != 1 || r.Slices[0].Key != "none" {
		t.Errorf("restricted assignee = %+v", r.Slices)
	}
	// A hidden label filter matches nothing, as the issue list.
	if r := e.run(&restricted, "label=bbb-secret-label"); r.Total.Count != 0 {
		t.Errorf("hidden label total = %+v", r.Total)
	}
	// The admin sees the hidden rows in the same groups.
	if r := e.run(e.org, "slice=project"); len(r.Slices) != 2 {
		t.Errorf("admin projects = %+v", r.Slices)
	}
}

// The row cap reads the newest issues only and says so.
func TestInsights_RowCap(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	defer tracker.SetInsightMaxRows(5)()
	r := e.run(e.org, "slice=stateType")
	if r.Rows != 5 || r.Total.Count != 5 || !contains(r.Capped, "rows") {
		t.Errorf("rows = %d total = %d capped = %v", r.Rows, r.Total.Count, r.Capped)
	}
	// The newest five are E, G, F, D and C (by created_at): 11-09 12:00, 11-06, 11-05, 11-04, 11-03.
	by := map[string]int64{}
	for _, s := range r.Slices {
		by[s.Key] = s.Stats.Count
	}
	if by["backlog"] != 3 || by["started"] != 1 || by["completed"] != 1 {
		t.Errorf("capped groups = %v", by)
	}
}

// ref is the GET /issues filter value of a group (the click-through of the web page).
func TestInsights_Refs(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	val := func(p *string) string {
		if p == nil {
			return "<nil>"
		}
		return *p
	}
	for q, want := range map[string]string{
		"slice=team": "ORB", "slice=priority": "1", "slice=stateType": "backlog", "slice=assignee": "none", "slice=project": "none",
		"slice=label": "<nil>", "slice=created": "<nil>", "slice=creator": "chen",
	} {
		r := e.run(e.org, q)
		found := false
		for _, s := range r.Slices {
			if val(s.Ref) == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s: no slice has ref %q: %+v", q, want, r.Slices)
		}
	}
}

// A big cell level must not starve the total and the roll-ups, and it is named in capped (#13).
func TestInsights_GroupCaps(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	defer tracker.SetInsightCaps(3, 2, 3)()
	r := e.run(e.org, "slice=priority&segment=stateType")
	// 5 priorities x 6 types of cells would exceed 3; the roll-ups hold 5 and 3 groups over a cap of 2.
	if r.Total.Count != 7 {
		t.Errorf("the total must always arrive: %+v", r.Total)
	}
	if !contains(r.Capped, "groups") {
		t.Errorf("capped = %v", r.Capped)
	}
	if len(r.Slices) == 0 || len(r.Segments) == 0 {
		t.Errorf("slices %d segments %d: the roll-ups must arrive", len(r.Slices), len(r.Segments))
	}
	// Points cap.
	p := e.run(e.org, "measure=leadTime&points=true")
	if len(p.Points) != 3 || contains(p.Capped, "points") {
		t.Errorf("3 points fit a cap of 3: %d %v", len(p.Points), p.Capped)
	}
	p = e.run(e.org, "measure=age&points=true")
	if len(p.Points) != 3 || !contains(p.Capped, "points") || p.Points[0].At.Before(p.Points[2].At) {
		t.Errorf("4 points over a cap of 3: %d %v", len(p.Points), p.Capped)
	}
}

// rows is what was read, not what had a value; canceled, reopened and direct-to-done issues (#5).
func TestInsights_RowsAndLifecycle(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	if r := e.run(e.org, "measure=estimate"); r.Rows != 7 || r.Total.Count != 4 {
		t.Errorf("estimate rows = %d count = %d, want 7 read and 4 with an estimate", r.Rows, r.Total.Count)
	}
	// Canceled: no completed_at, state type canceled: not in lead time, cycle time or age.
	e.mk(seed{typ: "canceled", created: ts(11, 1, 0), started: tp(ts(11, 2, 0))})
	// Reopened: it was completed, now started again, completed_at cleared.
	e.mk(seed{typ: "started", created: ts(11, 1, 0), started: tp(ts(11, 2, 0))})
	// Direct to done from Backlog: started_at = completed_at.
	e.mk(seed{typ: "completed", created: ts(11, 7, 0), started: tp(ts(11, 8, 0)), completed: tp(ts(11, 8, 0))})
	lead := e.run(e.org, "measure=leadTime").Total
	if lead.Count != 4 || lead.Sum != 928800+86400 { // the direct-to-done issue: 1 day
		t.Errorf("lead = %+v", lead)
	}
	cyc := e.run(e.org, "measure=cycleTime").Total
	if cyc.Count != 3 || cyc.Sum != 626400 {
		t.Errorf("cycle time must skip the instant issue: %+v", cyc)
	}
	age := e.run(e.org, "measure=age").Total
	// D, E, F, G as before, plus the reopened one (11-01 00:00 -> 9.5d = 820800); the canceled one is left out.
	if age.Count != 5 || age.Sum != 561600+86400+475200+388800+820800 {
		t.Errorf("age = %+v", age)
	}
}

// Weeks run in the org time zone: 2026-03-29 23:30 UTC is Monday 00:30 BST, so it is in the week of 03-30.
func TestInsights_DSTWeek(t *testing.T) {
	e := newInsEnv(t)
	e.exec(`UPDATE orgs SET time_zone = 'Europe/London' WHERE id = $1`, e.org.ID)
	e.mk(seed{typ: "backlog", created: time.Date(2026, 3, 29, 23, 30, 0, 0, time.UTC)})
	e.mk(seed{typ: "backlog", created: time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)})
	// Autumn: 2026-10-25 23:30 UTC is still Sunday (GMT): the week of 10-19.
	e.mk(seed{typ: "backlog", created: time.Date(2026, 10, 25, 23, 30, 0, 0, time.UTC)})
	r := e.run(e.org, "slice=created&bucket=week")
	got := map[string]int64{}
	for _, s := range r.Slices {
		got[s.Key] = s.Stats.Count
	}
	if r.TimeZone != "Europe/London" || got["2026-03-23"] != 1 || got["2026-03-30"] != 1 || got["2026-10-19"] != 1 {
		t.Errorf("weeks = %v (%s)", got, r.TimeZone)
	}
}

// LAUN-388: the typed filter (T81) narrows an insight with the flat filters, takes a
// multi-value priority, and never reaches a hidden team's rows.
func TestInsights_TypedFilter(t *testing.T) {
	e := newInsEnv(t)
	e.standard()
	e.mk(seed{team: "BBB", teamID: e.team2, typ: "completed", created: ts(11, 2, 0), started: tp(ts(11, 2, 1)), completed: tp(ts(11, 8, 0)), est: ip(8), prio: 1})
	f := func(raw string) string { return "filter=" + url.QueryEscape(raw) }

	// Priority 1 and 2 across both teams: A, B and the BBB issue.
	if r := e.run(e.org, f(`{"field":"priority","op":"in","value":[1,2]}`)); r.Total.Count != 3 {
		t.Errorf("priority in [1,2] = %+v", r.Total)
	}
	// Narrowed by a flat filter as well (AND): the ORB ones only.
	if r := e.run(e.org, "team=ORB&"+f(`{"field":"priority","op":"in","value":[1,2]}`)); r.Total.Count != 2 {
		t.Errorf("team=ORB and priority in [1,2] = %+v", r.Total)
	}
	// A group of rules, and the measure still reads only the matches.
	r := e.run(e.org, "measure=estimate&"+f(`{"or":[{"field":"priority","op":"in","value":[3]},{"field":"priority","op":"in","value":[4]}]}`))
	if r.Total.Count != 2 || r.Total.Sum != 3 {
		t.Errorf("or group estimate = %+v", r.Total)
	}
	// An invalid filter is 400, as on the list.
	if _, err := e.runErr(e.org, f(`{"field":"nope","op":"in","value":[1]}`)); err == nil {
		t.Error("an unknown filter field was accepted")
	}

	// A restricted caller: the typed filter adds no hidden row, and naming the hidden team matches nothing.
	restricted := *e.org
	restricted.Role = "member"
	restricted.Access = auth.TeamAccess{IDs: []uuid.UUID{e.team.ID}}
	if r := e.run(&restricted, f(`{"field":"priority","op":"in","value":[1,2]}`)); r.Total.Count != 2 {
		t.Errorf("restricted priority in [1,2] = %+v", r.Total)
	}
	hidden := e.run(&restricted, f(`{"field":"team","op":"in","value":["BBB"]}`))
	made := e.run(&restricted, f(`{"field":"team","op":"in","value":["ZZZ"]}`))
	hb, _ := json.Marshal(hidden)
	mb, _ := json.Marshal(made)
	if hidden.Total.Count != 0 || string(hb) != string(mb) {
		t.Errorf("hidden team answers differ from a made-up one:\n%s\n%s", hb, mb)
	}
}
