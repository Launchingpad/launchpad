package tracker

// The project graph (LAUN-306, docs/internal/decisions-T84-project-graph.md):
// daily snapshots per project and team, the series, the weekly bars, the
// breakdown by assignee and label, and the finish-date prediction.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/google/uuid"

	"devops/internal/auth"
	"devops/internal/dbq"
)

// SnapshotRun counts what one snapshot run did.
type SnapshotRun struct {
	Projects int // projects looked at
	Written  int // rows written or changed
}

// RunProjectSnapshotJob runs the job once now (the boot run) and then every
// interval until ctx ends. A failed run is logged; the next run repeats it.
func RunProjectSnapshotJob(ctx context.Context, run func(context.Context, time.Time) (SnapshotRun, error),
	clock func() time.Time, interval time.Duration, log *slog.Logger) {
	once := func() {
		r, err := run(ctx, clock())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.ErrorContext(ctx, "project snapshot job failed", "err", err)
		}
		if r.Written > 0 {
			log.InfoContext(ctx, "project snapshot job", "projects", r.Projects, "rows", r.Written)
		}
	}
	once()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			once()
		}
	}
}

// SnapshotProjects is one run of the job at the instant now: today's rows
// (the org's local date) for every started or paused project. Writing twice
// is harmless; an unchanged row is not rewritten.
func (s *Service) SnapshotProjects(ctx context.Context, now time.Time) (SnapshotRun, error) {
	list, err := s.q.ListSnapshotProjects(ctx)
	if err != nil {
		return SnapshotRun{}, fmt.Errorf("list snapshot projects: %w", err)
	}
	var run SnapshotRun
	var errs []error
	for _, it := range list {
		if ctx.Err() != nil {
			return run, ctx.Err()
		}
		loc, err := time.LoadLocation(it.TimeZone)
		if err != nil {
			errs = append(errs, fmt.Errorf("org time zone %q: %w", it.TimeZone, err))
			continue
		}
		n, err := s.q.UpsertProjectSnapshots(ctx, dbq.UpsertProjectSnapshotsParams{
			OrgID: it.OrgID, ProjectID: it.ID, SnapshotDate: localDate(now, loc)})
		if err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", it.ID, err))
			continue
		}
		run.Projects++
		run.Written += int(n)
	}
	return run, errors.Join(errs...)
}

// graphRefreshGap is the least time between two refreshes of one project by
// reads. A burst of GETs aggregates the issues once a minute, not once each.
// The guard is in memory (per process); the refresh is idempotent anyway.
const graphRefreshGap = time.Minute

// graphRefreshDue reports whether a read at now should refresh the project's
// rows, and marks it refreshed when it should.
func (s *Service) graphRefreshDue(id uuid.UUID, now time.Time) bool {
	if v, ok := s.graphRefreshed.Load(id); ok {
		if last := v.(time.Time); now.Sub(last) < graphRefreshGap && !now.Before(last) {
			return false
		}
	}
	s.graphRefreshed.Store(id, now)
	return true
}

// localDate is the calendar date of t in loc, as a UTC midnight (a date).
func localDate(t time.Time, loc *time.Location) time.Time {
	y, m, d := t.In(loc).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// --- the response ----------------------------------------------------------

// GraphPoint is one day of the series, summed over the teams the caller sees.
type GraphPoint struct {
	Date            string `json:"date"`
	ScopePoints     int64  `json:"scopePoints"`
	StartedPoints   int64  `json:"startedPoints"`
	CompletedPoints int64  `json:"completedPoints"`
	ScopeCount      int64  `json:"scopeCount"`
	StartedCount    int64  `json:"startedCount"`
	CompletedCount  int64  `json:"completedCount"`
	// ScopeDrop is the points that left scope since the previous point.
	ScopeDrop int64 `json:"scopeDrop"`
}

// GraphWeek is the completed points of one Monday-start week.
type GraphWeek struct {
	WeekStart       string `json:"weekStart"`
	CompletedPoints int64  `json:"completedPoints"`
	days            int
}

// BreakdownRow is one assignee or label row. Counts are issues.
type BreakdownRow struct {
	ID        *uuid.UUID `json:"id"`
	Name      string     `json:"name"`
	Username  *string    `json:"username"`
	Color     *string    `json:"color"`
	Scope     int32      `json:"scope"`
	Completed int32      `json:"completed"`
	Percent   int32      `json:"percent"`
}

// GraphBreakdown holds the two breakdown tables.
type GraphBreakdown struct {
	Assignees []BreakdownRow `json:"assignees"`
	Labels    []BreakdownRow `json:"labels"`
}

// Prediction statuses.
const (
	PredictionReady         = "ready"
	PredictionNotEnoughData = "not_enough_data"
	PredictionNoVelocity    = "no_velocity"
	PredictionComplete      = "complete"
	PredictionInactive      = "inactive" // archived: nothing is tracked
)

// Prediction is the finish-date estimate. Dates are set only when ready.
type Prediction struct {
	Status          string   `json:"status"`
	Velocity        *float64 `json:"velocity"`
	RemainingPoints *float64 `json:"remainingPoints"`
	Optimistic      *string  `json:"optimistic"`
	Expected        *string  `json:"expected"`
	Pessimistic     *string  `json:"pessimistic"`
}

// ProjectGraph is the GET /projects/{project}/graph body.
type ProjectGraph struct {
	ProjectID  uuid.UUID      `json:"projectId"`
	StartDate  *string        `json:"startDate"`
	TargetDate *string        `json:"targetDate"`
	Points     []GraphPoint   `json:"points"`
	Weeks      []GraphWeek    `json:"weeks"`
	Breakdown  GraphBreakdown `json:"breakdown"`
	Prediction Prediction     `json:"prediction"`
}

// ProjectGraph builds the graph of a project the caller can see (a hidden or
// foreign project is a 404). While the project is started or paused it first
// refreshes today's rows, so the last point is current: a derived write
// behind a read-scoped GET, changing no user data and emitting no event.
func (s *Service) ProjectGraph(ctx context.Context, org *auth.Org, id uuid.UUID) (ProjectGraph, error) {
	pr, err := s.getProject(ctx, org, id)
	if err != nil {
		return ProjectGraph{}, err
	}
	tz, err := s.q.GetOrgTimeZone(ctx, org.ID)
	if err != nil {
		return ProjectGraph{}, fmt.Errorf("org time zone: %w", err)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return ProjectGraph{}, fmt.Errorf("org time zone %q: %w", tz, err)
	}
	now := s.now()
	today := localDate(now, loc)
	live := pr.ArchivedAt == nil && (pr.State == "started" || pr.State == "paused")
	// A completed or canceled project gets one last refresh, on the first read
	// after the change, so the series ends where the project ended.
	var endedAt *time.Time
	if pr.ArchivedAt == nil && pr.State == "completed" {
		endedAt = pr.CompletedAt
	} else if pr.ArchivedAt == nil && pr.State == "canceled" {
		endedAt = pr.CanceledAt
	}
	refresh := false
	if live {
		refresh = s.graphRefreshDue(id, now)
	} else if endedAt != nil {
		final, err := s.q.HasProjectSnapshotSince(ctx, dbq.HasProjectSnapshotSinceParams{OrgID: org.ID, ProjectID: id, UpdatedAt: *endedAt})
		if err != nil {
			return ProjectGraph{}, fmt.Errorf("final snapshot check: %w", err)
		}
		refresh = !final
	}
	if refresh {
		if _, err := s.q.UpsertProjectSnapshots(ctx, dbq.UpsertProjectSnapshotsParams{OrgID: org.ID, ProjectID: id, SnapshotDate: today}); err != nil {
			return ProjectGraph{}, fmt.Errorf("refresh snapshot: %w", err)
		}
	}
	all, ids := org.Access.Args()
	days, err := s.q.ListProjectSnapshotDays(ctx, dbq.ListProjectSnapshotDaysParams{OrgID: org.ID, ProjectID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return ProjectGraph{}, fmt.Errorf("list snapshots: %w", err)
	}
	points := make([]GraphPoint, 0, len(days))
	for i, d := range days {
		p := GraphPoint{Date: d.SnapshotDate.Format(time.DateOnly), ScopePoints: d.ScopePoints, StartedPoints: d.StartedPoints,
			CompletedPoints: d.CompletedPoints, ScopeCount: d.ScopeCount, StartedCount: d.StartedCount, CompletedCount: d.CompletedCount}
		if i > 0 && days[i-1].ScopePoints > d.ScopePoints {
			p.ScopeDrop = days[i-1].ScopePoints - d.ScopePoints
		}
		points = append(points, p)
	}
	bd, err := s.projectBreakdown(ctx, org, id)
	if err != nil {
		return ProjectGraph{}, err
	}
	weeks := weeklyCompleted(points)
	pred := predict(points, weeks, today)
	switch {
	case pr.ArchivedAt != nil:
		pred = Prediction{Status: PredictionInactive}
	case pr.State == "completed" || pr.State == "canceled":
		zero := 0.0
		pred = Prediction{Status: PredictionComplete, RemainingPoints: &zero}
	}
	return ProjectGraph{ProjectID: id, StartDate: pr.StartDate, TargetDate: pr.TargetDate, Points: points,
		Weeks: weeks, Breakdown: bd, Prediction: pred}, nil
}

func pct(done, scope int32) int32 {
	if scope <= 0 {
		return 0
	}
	return int32(int64(done) * 100 / int64(scope))
}

func (s *Service) projectBreakdown(ctx context.Context, org *auth.Org, id uuid.UUID) (GraphBreakdown, error) {
	all, ids := org.Access.Args()
	bd := GraphBreakdown{Assignees: []BreakdownRow{}, Labels: []BreakdownRow{}}
	as, err := s.q.ProjectBreakdownByAssignee(ctx, dbq.ProjectBreakdownByAssigneeParams{OrgID: org.ID, ProjectID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return bd, fmt.Errorf("breakdown by assignee: %w", err)
	}
	var uids []uuid.UUID
	for _, r := range as {
		if r.AssigneeID != nil {
			uids = append(uids, *r.AssigneeID)
		}
	}
	refs := map[uuid.UUID]dbq.GetUserRefsRow{}
	if len(uids) > 0 {
		us, err := s.q.GetUserRefs(ctx, uids)
		if err != nil {
			return bd, fmt.Errorf("breakdown users: %w", err)
		}
		for _, u := range us {
			refs[u.ID] = u
		}
	}
	for _, r := range as {
		row := BreakdownRow{ID: r.AssigneeID, Name: "Unassigned", Scope: r.ScopeCount, Completed: r.CompletedCount, Percent: pct(r.CompletedCount, r.ScopeCount)}
		if r.AssigneeID != nil {
			u := refs[*r.AssigneeID]
			row.Name, row.Username = u.Name, &u.Username
		}
		bd.Assignees = append(bd.Assignees, row)
	}
	ls, err := s.q.ProjectBreakdownByLabel(ctx, dbq.ProjectBreakdownByLabelParams{OrgID: org.ID, ProjectID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return bd, fmt.Errorf("breakdown by label: %w", err)
	}
	for _, r := range ls {
		row := BreakdownRow{ID: r.LabelID, Name: "No label", Color: r.LabelColor, Scope: r.ScopeCount, Completed: r.CompletedCount, Percent: pct(r.CompletedCount, r.ScopeCount)}
		if r.LabelName != nil {
			row.Name = *r.LabelName
		}
		bd.Labels = append(bd.Labels, row)
	}
	return bd, nil
}

// --- pure functions (unit tested) -------------------------------------------

func mondayOf(d time.Time) time.Time {
	back := (int(d.Weekday()) + 6) % 7
	return d.AddDate(0, 0, -back)
}

// weeklyCompleted turns the daily series into the completed points of each
// Monday-start week: the completed points at the last point of the week minus
// those at the last point before it (the first point for the first week),
// never below 0. days is the span the delta covers, used to scale a part
// week in the velocity.
func weeklyCompleted(points []GraphPoint) []GraphWeek {
	weeks := []GraphWeek{}
	if len(points) == 0 {
		return weeks
	}
	parse := func(p GraphPoint) time.Time { t, _ := time.Parse(time.DateOnly, p.Date); return t }
	prev := points[0]
	var cur *GraphWeek
	var curStart time.Time
	for i, p := range points {
		ws := mondayOf(parse(p))
		if cur == nil || !ws.Equal(curStart) {
			weeks = append(weeks, GraphWeek{WeekStart: ws.Format(time.DateOnly)})
			cur = &weeks[len(weeks)-1]
			curStart = ws
			if i > 0 {
				prev = points[i-1]
			}
		}
		d := p.CompletedPoints - prev.CompletedPoints
		if d < 0 {
			d = 0
		}
		cur.CompletedPoints = d
		cur.days = int(parse(p).Sub(parse(prev)).Hours() / 24)
	}
	return weeks
}

const (
	velocityWeeks = 4
	minSpanDays   = 7
	minWeekDays   = 3    // a week with fewer days of data is not in the velocity
	startedDone   = 0.25 // a started issue counts as this part done
	spread        = 0.4  // optimistic and pessimistic: plus and minus 40 percent
)

// predict is the finish-date estimate at the org-local date today.
func predict(points []GraphPoint, weeks []GraphWeek, today time.Time) Prediction {
	if len(points) < 2 {
		return Prediction{Status: PredictionNotEnoughData}
	}
	first, _ := time.Parse(time.DateOnly, points[0].Date)
	last, _ := time.Parse(time.DateOnly, points[len(points)-1].Date)
	if int(last.Sub(first).Hours()/24) < minSpanDays {
		return Prediction{Status: PredictionNotEnoughData}
	}
	end := points[len(points)-1]
	remaining := float64(end.ScopePoints-end.CompletedPoints) - startedDone*float64(end.StartedPoints)
	if remaining <= 0 {
		zero := 0.0
		return Prediction{Status: PredictionComplete, RemainingPoints: &zero}
	}
	use := weeks
	if len(use) > velocityWeeks {
		use = use[len(use)-velocityWeeks:]
	}
	var sum, wsum float64
	for i, w := range use {
		// A part-week of fewer than minWeekDays (the first one, or the newest on a
		// Monday morning) is noise once scaled to 7 days: left out.
		if w.days < minWeekDays {
			continue
		}
		weight := float64(i + 1) // the newest week weighs most
		sum += weight * float64(w.CompletedPoints) * 7 / float64(w.days)
		wsum += weight
	}
	if wsum == 0 || sum <= 0 {
		return Prediction{Status: PredictionNoVelocity, RemainingPoints: &remaining}
	}
	v := sum / wsum
	wk := remaining / v
	at := func(f float64) *string {
		s := today.AddDate(0, 0, int(math.Ceil(wk*f*7))).Format(time.DateOnly)
		return &s
	}
	return Prediction{Status: PredictionReady, Velocity: &v, RemainingPoints: &remaining,
		Optimistic: at(1 - spread), Expected: at(1), Pessimistic: at(1 + spread)}
}
