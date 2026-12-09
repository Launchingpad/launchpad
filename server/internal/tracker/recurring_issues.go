package tracker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Recurring issues (LAUN-263, docs/internal/decisions-T103-recurring-issues.md).
//
// A team keeps schedules. Each schedule owns the fields of the issues it
// makes. At 00:01 in the team's time zone on each due day the job makes ONE
// issue through the normal creation path (issue.created, the state history,
// the rank), then moves the schedule to its next due time. The schedule row is
// locked and re-tested in the issue's own transaction, so a restart, two
// instances or a repeated run never make a second issue for one due time.

// The frequencies.
const (
	RecurDaily   = "daily"
	RecurWeekly  = "weekly"
	RecurMonthly = "monthly"
)

// RecurringJobInterval is how often the job looks for due schedules.
const RecurringJobInterval = 5 * time.Minute

// maxRecurringPerTeam caps the schedules of one team; maxRecurringPerOrg caps
// the schedules of one org (decisions-T125 #7).
const (
	maxRecurringPerTeam = 50
	maxRecurringPerOrg  = 200
)

// defaultRunMinute is 00:01, the run time of every schedule made before LAUN-392.
const defaultRunMinute = 1

// DefaultMaxRecurringPerRun caps the schedules one run works through. The cap
// is not an error: the next run continues.
const DefaultMaxRecurringPerRun = 500

// maxRecurInterval is the largest "every N" per frequency.
var maxRecurInterval = map[string]int{RecurDaily: 365, RecurWeekly: 52, RecurMonthly: 12}

// RecurringIssue is the wire shape of a schedule. CreatorID is null once its
// user is deleted; the job then pauses the schedule.
type RecurringIssue struct {
	ID          uuid.UUID  `json:"id"`
	TeamID      uuid.UUID  `json:"teamId"`
	CreatorID   *uuid.UUID `json:"creatorId"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Priority    int16      `json:"priority"`
	Estimate    *int32     `json:"estimate"`
	AssigneeID  *uuid.UUID `json:"assigneeId"`
	DueInDays   *int32     `json:"dueInDays"`
	Frequency   string     `json:"frequency"`
	Interval    int32      `json:"interval"`
	StartDate   string     `json:"startDate"`
	Paused      bool       `json:"paused"`
	// PausedReason is null when not paused; else manual, creator (the creator
	// is gone or no longer a human member), access (the creator lost the team)
	// or errors (too many failed runs). A fixed word, never content.
	PausedReason *string `json:"pausedReason"`
	// FailCount is the failed runs in a row; LastError is a fixed word.
	FailCount int32   `json:"failCount"`
	LastError *string `json:"lastError"`
	// TimeZone is the team's time zone (the due time is 00:01 in it).
	TimeZone string `json:"timeZone"`
	// RunTime is "HH:MM" in the team's time zone (default 00:01).
	RunTime string `json:"runTime"`
	// Weekdays is ISO weekday numbers (1 Monday to 7 Sunday), weekly only;
	// empty: the weekday of startDate.
	Weekdays []int `json:"weekdays"`
	// LabelIDs are the labels each new issue gets.
	LabelIDs []uuid.UUID `json:"labelIds"`
	// WaitForDone: no new issue while the last one made is still open.
	WaitForDone bool `json:"waitForDone"`
	// LastIssueID and LastIssueIdentifier name the last issue made (null before
	// the first, or after that issue was deleted).
	LastIssueID         *uuid.UUID `json:"lastIssueId"`
	LastIssueIdentifier *string    `json:"lastIssueIdentifier"`
	NextRunAt           time.Time  `json:"nextRunAt"`
	LastRunAt           *time.Time `json:"lastRunAt"`
	CreatedAt           time.Time  `json:"createdAt"`
	UpdatedAt           time.Time  `json:"updatedAt"`
}

// RecurringIssueList is the GET list answer.
type RecurringIssueList struct {
	Items []RecurringIssue `json:"items"`
}

func recurringOf(r dbq.RecurringIssue, tz string, labels []uuid.UUID, lastIdent *string) RecurringIssue {
	if labels == nil {
		labels = []uuid.UUID{}
	}
	return RecurringIssue{
		ID: r.ID, TeamID: r.TeamID, CreatorID: r.CreatorID, Title: r.Title, Description: r.Description,
		Priority: r.Priority, Estimate: r.Estimate, AssigneeID: r.AssigneeID, DueInDays: r.DueInDays,
		Frequency: r.Frequency, Interval: r.IntervalCount, StartDate: r.StartDate.Format(time.DateOnly),
		Paused: r.Paused, PausedReason: r.PausedReason, FailCount: int32(r.FailCount), LastError: r.LastError, TimeZone: tz,
		RunTime: fmt.Sprintf("%02d:%02d", r.RunMinute/60, r.RunMinute%60), Weekdays: weekdayList(r.Weekdays), LabelIDs: labels,
		WaitForDone: r.WaitForDone, LastIssueID: r.LastIssueID, LastIssueIdentifier: lastIdent,
		NextRunAt: r.NextRunAt, LastRunAt: r.LastRunAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// weekdayList turns the stored bit mask into ISO weekday numbers.
func weekdayList(mask int16) []int {
	out := []int{}
	for d := 1; d <= 7; d++ {
		if mask&(1<<(d-1)) != 0 {
			out = append(out, d)
		}
	}
	return out
}

// weekdayMask validates ISO weekday numbers and returns the bit mask. Only a
// weekly schedule may name weekdays.
func weekdayMask(freq string, days []int) (int16, error) {
	if len(days) == 0 {
		return 0, nil
	}
	if freq != RecurWeekly {
		return 0, httpx.Invalid("weekdays apply to a weekly schedule only")
	}
	var m int16
	for _, d := range days {
		if d < 1 || d > 7 {
			return 0, httpx.Invalid("weekdays are 1 (Monday) to 7 (Sunday)")
		}
		m |= 1 << (d - 1)
	}
	return m, nil
}

// parseRunTime reads "HH:MM" (24 hours) into minutes after midnight.
func parseRunTime(s string) (int16, error) {
	t, err := time.Parse("15:04", s)
	if err != nil || len(s) != 5 {
		return 0, httpx.Invalid("runTime must be HH:MM (24 hours)")
	}
	return int16(t.Hour()*60 + t.Minute()), nil
}

// recurringViews loads the labels and the last-issue identifiers of rows of one
// team (two queries, no N+1) and builds the wire shapes.
func recurringViews(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, t dbq.Team, rows []dbq.RecurringIssue) ([]RecurringIssue, error) {
	lrows, err := q.ListRecurringIssueLabels(ctx, dbq.ListRecurringIssueLabelsParams{OrgID: orgID, TeamID: t.ID})
	if err != nil {
		return nil, fmt.Errorf("list recurring issue labels: %w", err)
	}
	labels := map[uuid.UUID][]uuid.UUID{}
	for _, l := range lrows {
		labels[l.RecurringID] = append(labels[l.RecurringID], l.LabelID)
	}
	var ids []uuid.UUID
	for _, r := range rows {
		if r.LastIssueID != nil {
			ids = append(ids, *r.LastIssueID)
		}
	}
	nums := map[uuid.UUID]int32{}
	if len(ids) > 0 {
		irows, err := q.ListRecurringLastIssues(ctx, dbq.ListRecurringLastIssuesParams{OrgID: orgID, TeamID: t.ID, Ids: ids})
		if err != nil {
			return nil, fmt.Errorf("list recurring last issues: %w", err)
		}
		for _, i := range irows {
			nums[i.ID] = i.Number
		}
	}
	out := make([]RecurringIssue, 0, len(rows))
	for _, r := range rows {
		var ident *string
		if r.LastIssueID != nil {
			if n, ok := nums[*r.LastIssueID]; ok {
				v := fmt.Sprintf("%s-%d", t.Key, n)
				ident = &v
			}
		}
		if ident == nil {
			r.LastIssueID = nil // a hidden or moved-away issue leaks nothing
		}
		out = append(out, recurringOf(r, t.CycleTimezone, labels[r.ID], ident))
	}
	return out, nil
}

// CreateRecurringIssueInput is the POST body. Issue is optional: the
// identifier of an issue whose title, description, priority, estimate and
// assignee fill every field the body leaves out.
type CreateRecurringIssueInput struct {
	Issue       string  `json:"issue"`
	Title       string  `json:"title"`
	Description *string `json:"description"`
	Priority    *int    `json:"priority"`
	Estimate    *int32  `json:"estimate"`
	Assignee    string  `json:"assignee"` // username or "me"
	DueInDays   *int    `json:"dueInDays"`
	Frequency   string  `json:"frequency"`
	Interval    *int    `json:"interval"`
	StartDate   string  `json:"startDate"` // YYYY-MM-DD in the team's time zone; default today
	Paused      bool    `json:"paused"`
	// Labels (names or ids) go on every issue made. With Issue and no Labels,
	// the source issue's labels are copied.
	Labels      []string `json:"labels"`
	RunTime     string   `json:"runTime"`  // HH:MM in the team's time zone; default 00:01
	Weekdays    []int    `json:"weekdays"` // weekly: ISO weekdays; default: the start date's weekday
	WaitForDone bool     `json:"waitForDone"`
}

// UpdateRecurringIssueInput is the PATCH body: an absent field keeps its value.
type UpdateRecurringIssueInput struct {
	Title       *string             `json:"title"`
	Description *string             `json:"description"`
	Priority    *int                `json:"priority"`
	Estimate    httpx.Opt[int32]    `json:"estimate"`
	Assignee    httpx.Opt[string]   `json:"assignee"`
	DueInDays   httpx.Opt[int]      `json:"dueInDays"`
	Frequency   *string             `json:"frequency"`
	Interval    *int                `json:"interval"`
	StartDate   *string             `json:"startDate"`
	Paused      *bool               `json:"paused"`
	Labels      httpx.Opt[[]string] `json:"labels"` // replaces the set; null clears
	RunTime     *string             `json:"runTime"`
	Weekdays    *[]int              `json:"weekdays"` // [] goes back to the start date's weekday
	WaitForDone *bool               `json:"waitForDone"`
}

// --- schedule arithmetic ---------------------------------------------------

// recurDate is the local calendar date of occurrence k (0 is the start date).
// Monthly keeps the start day and clamps it to the month end, counted from the
// start (Jan 31 gives Feb 28, then Mar 31), never from the previous date.
func recurDate(start time.Time, freq string, interval, k int) time.Time {
	switch freq {
	case RecurWeekly:
		return start.AddDate(0, 0, 7*interval*k)
	case RecurMonthly:
		first := time.Date(start.Year(), start.Month()+time.Month(interval*k), 1, 0, 0, 0, 0, time.UTC)
		last := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day()
		return time.Date(first.Year(), first.Month(), min(start.Day(), last), 0, 0, 0, 0, time.UTC)
	default:
		return start.AddDate(0, 0, interval*k)
	}
}

// recurInstant is minute (after midnight) of the local date d in loc, as an instant.
func recurInstant(d time.Time, minute int, loc *time.Location) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), minute/60, minute%60, 0, 0, loc).UTC()
}

// nextRecurrence returns the first due instant strictly after t at the default
// run time. start is a calendar date (UTC midnight stands for the date).
func nextRecurrence(start time.Time, freq string, interval int, loc *time.Location, t time.Time) time.Time {
	return nextRecurrenceAt(start, freq, interval, 0, defaultRunMinute, loc, t)
}

// nextRecurrenceAt returns the first due instant strictly after t. A weekly
// schedule with a weekday mask is due on those weekdays of every interval-th
// week, counted from the week (Monday to Sunday) of the start date, never
// before the start date.
func nextRecurrenceAt(start time.Time, freq string, interval int, weekdays int16, minute int, loc *time.Location, t time.Time) time.Time {
	local := t.In(loc)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.UTC)
	if freq == RecurWeekly && weekdays != 0 {
		d := today.AddDate(0, 0, -1)
		if d.Before(start) {
			d = start
		}
		base := mondayOf(start)
		for ; ; d = d.AddDate(0, 0, 1) {
			week := int(mondayOf(d).Sub(base).Hours()/24) / 7
			if week%interval != 0 || weekdays&(1<<((int(d.Weekday())+6)%7)) == 0 {
				continue
			}
			if due := recurInstant(d, minute, loc); due.After(t) {
				return due
			}
		}
	}
	k := 0
	if today.After(start) {
		// A safe under-estimate, then step forward.
		days := int(today.Sub(start).Hours() / 24)
		switch freq {
		case RecurWeekly:
			k = days / (7 * interval)
		case RecurMonthly:
			k = ((today.Year()-start.Year())*12 + int(today.Month()-start.Month())) / interval
		default:
			k = days / interval
		}
		k = max(0, k-1)
	}
	for ; ; k++ {
		if due := recurInstant(recurDate(start, freq, interval, k), minute, loc); due.After(t) {
			return due
		}
	}
}

// teamZone is the team's time zone (the cycle time zone). An unreadable zone
// falls back to UTC so a bad value never stops the job.
func teamZone(t dbq.Team) *time.Location {
	loc, err := LoadZone(t.CycleTimezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

func parseRecurStart(s string) (time.Time, error) {
	d, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return time.Time{}, httpx.Invalid("startDate must be YYYY-MM-DD")
	}
	if d.Year() < 2000 || d.Year() > 2100 {
		return time.Time{}, httpx.Invalid("startDate must be between 2000-01-01 and 2100-12-31")
	}
	return d, nil
}

func validateRecurFrequency(freq string, interval int) error {
	maxN, ok := maxRecurInterval[freq]
	if !ok {
		return httpx.Invalid("frequency must be daily, weekly or monthly")
	}
	if interval < 1 || interval > maxN {
		return httpx.Invalid("interval must be 1 to %d for %s", maxN, freq)
	}
	return nil
}

// --- routes ----------------------------------------------------------------

// ListRecurringIssues lists a team's schedules, oldest first.
func (s *Service) ListRecurringIssues(ctx context.Context, org *auth.Org, teamRef string) (RecurringIssueList, error) {
	t, err := resolveTeam(ctx, s.q, org, teamRef)
	if err != nil {
		return RecurringIssueList{}, notFound(err, "team")
	}
	rows, err := s.q.ListRecurringIssues(ctx, dbq.ListRecurringIssuesParams{OrgID: org.ID, TeamID: t.ID})
	if err != nil {
		return RecurringIssueList{}, fmt.Errorf("list recurring issues: %w", err)
	}
	items, err := recurringViews(ctx, s.q, org.ID, t, rows)
	if err != nil {
		return RecurringIssueList{}, err
	}
	return RecurringIssueList{Items: items}, nil
}

// emitRecurringChange: ids and a fixed word only; the event is scoped to the team.
func emitRecurringChange(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, t dbq.Team, actor *uuid.UUID) error {
	return emitAll(ctx, q, orgID, events.ScopeTeams(t.ID), []events.Event{{
		Type: events.TeamUpdated, EntityType: "team", EntityID: t.ID, ActorID: actor,
		Payload: map[string]any{"id": t.ID, "key": t.Key, "changes": []string{"recurringIssues"}},
	}})
}

// CreateRecurringIssue adds a schedule to a team.
func (s *Service) CreateRecurringIssue(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef string, in CreateRecurringIssueInput) (RecurringIssue, error) {
	if in.Frequency == "" {
		return RecurringIssue{}, httpx.Invalid("frequency is required")
	}
	interval := 1
	if in.Interval != nil {
		interval = *in.Interval
	}
	if err := validateRecurFrequency(in.Frequency, interval); err != nil {
		return RecurringIssue{}, err
	}
	runMinute := int16(defaultRunMinute)
	if in.RunTime != "" {
		var err error
		if runMinute, err = parseRunTime(in.RunTime); err != nil {
			return RecurringIssue{}, err
		}
	}
	weekdays, err := weekdayMask(in.Frequency, in.Weekdays)
	if err != nil {
		return RecurringIssue{}, err
	}
	var out RecurringIssue
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		// Lock order (decisions-T125 #7): the org lock first, then the team lock.
		// No other path takes the org lock, so the order cannot deadlock.
		if err := q.LockOrgRecurring(ctx, org.ID); err != nil {
			return fmt.Errorf("lock org recurring: %w", err)
		}
		if _, err := q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
			return notFound(err, "team")
		}
		if on, err := q.CountOrgRecurringIssues(ctx, org.ID); err != nil {
			return fmt.Errorf("count org recurring issues: %w", err)
		} else if on >= maxRecurringPerOrg {
			return httpx.Invalid("an org has at most %d recurring issues", maxRecurringPerOrg)
		}
		n, err := q.CountRecurringIssues(ctx, dbq.CountRecurringIssuesParams{OrgID: org.ID, TeamID: t.ID})
		if err != nil {
			return fmt.Errorf("count recurring issues: %w", err)
		}
		if n >= maxRecurringPerTeam {
			return httpx.Invalid("a team has at most %d recurring issues", maxRecurringPerTeam)
		}
		// Fields: the body, else the source issue (a body reference to a hidden
		// or other-org issue is 400, like every body reference).
		title, desc, priority, estimate := strings.TrimSpace(in.Title), "", int16(0), in.Estimate
		var assignee *uuid.UUID
		labelIDs := []uuid.UUID{}
		if in.Issue != "" {
			id, err := resolveIssueID(ctx, q, org, in.Issue)
			if err != nil {
				return asInvalid(err, "unknown issue %q", in.Issue)
			}
			src, err := s.getIssueByID(ctx, org, p, id, Includes{})
			if err != nil {
				return asInvalid(err, "unknown issue %q", in.Issue)
			}
			if src.Team.ID != t.ID {
				return httpx.Invalid("issue %q is not in team %s", in.Issue, t.Key)
			}
			if title == "" {
				title = src.Title
			}
			desc, priority, estimate = src.Description, src.Priority, orPtr(in.Estimate, src.Estimate)
			if src.Assignee != nil {
				assignee = &src.Assignee.ID
			}
			if in.Labels == nil {
				for _, l := range src.Labels {
					labelIDs = append(labelIDs, l.ID)
				}
			}
		}
		if in.Labels != nil {
			if labelIDs, err = resolveLabels(ctx, q, org.ID, t.ID, in.Labels); err != nil {
				return err
			}
		}
		if in.Description != nil {
			desc = *in.Description
		}
		if in.Priority != nil {
			if priority, err = validatePriority(*in.Priority); err != nil {
				return err
			}
		}
		if title, err = validateTitle(title); err != nil {
			return err
		}
		if err := validateDescription(desc); err != nil {
			return err
		}
		if err := validateEstimate(estimate); err != nil {
			return err
		}
		if in.Assignee != "" {
			a, err := resolveAssignee(ctx, q, org.ID, p, in.Assignee)
			if err != nil {
				return err
			}
			assignee = &a
		}
		var dueIn *int32
		if in.DueInDays != nil {
			if dueIn, err = validateDueInDays(*in.DueInDays); err != nil {
				return err
			}
		}
		loc := teamZone(t)
		now := s.now()
		var start time.Time
		if in.StartDate != "" {
			if start, err = parseRecurStart(in.StartDate); err != nil {
				return err
			}
		} else {
			l := now.In(loc)
			start = time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
		}
		var reason *string
		if in.Paused {
			m := "manual"
			reason = &m
		}
		row, err := q.InsertRecurringIssue(ctx, dbq.InsertRecurringIssueParams{
			OrgID: org.ID, TeamID: t.ID, CreatorID: &p.UserID, Title: title, Description: desc, Priority: priority,
			Estimate: estimate, AssigneeID: assignee, DueInDays: dueIn, Frequency: in.Frequency, IntervalCount: int32(interval),
			StartDate: start, Paused: in.Paused, PausedReason: reason,
			NextRunAt: nextRecurrenceAt(start, in.Frequency, interval, weekdays, int(runMinute), loc, now),
			RunMinute: runMinute, Weekdays: weekdays, WaitForDone: in.WaitForDone,
		})
		if err != nil {
			return fmt.Errorf("insert recurring issue: %w", err)
		}
		if err := q.ReplaceRecurringIssueLabels(ctx, dbq.ReplaceRecurringIssueLabelsParams{OrgID: org.ID, RecurringID: row.ID, LabelIds: labelIDs}); err != nil {
			return fmt.Errorf("set recurring issue labels: %w", err)
		}
		vs, err := recurringViews(ctx, q, org.ID, t, []dbq.RecurringIssue{row})
		if err != nil {
			return err
		}
		out = vs[0]
		return emitRecurringChange(ctx, q, org.ID, t, &p.UserID)
	})
	return out, err
}

func orPtr[T any](a, b *T) *T {
	if a != nil {
		return a
	}
	return b
}

func validateDueInDays(n int) (*int32, error) {
	if n < 0 || n > 365 {
		return nil, httpx.Invalid("dueInDays must be 0 to 365")
	}
	v := int32(n)
	return &v, nil
}

// UpdateRecurringIssue changes a schedule. Issues already made stay as they
// are. A change of the schedule, or a resume, moves the next due time to the
// first due time after now (a paused spell is never caught up).
func (s *Service) UpdateRecurringIssue(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef, id string, in UpdateRecurringIssueInput) (RecurringIssue, error) {
	rid, err := uuid.Parse(id)
	if err != nil {
		return RecurringIssue{}, httpx.NotFound("recurring issue")
	}
	var out RecurringIssue
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		// Lock order (LAUN-418): the schedule row FIRST, then the team row. A team
		// delete locks the team's schedules before everything else, and the job
		// holds a schedule row before the rank lock; a PATCH that took the team row
		// first would deadlock with the delete (40P01). Under the row lock a job run
		// that holds it finishes first, and the copy read here is what that run
		// wrote (decisions-T103 #19). The row filter names the team, so a schedule
		// of another team is not found.
		cur, err := q.GetRecurringIssueForUpdate(ctx, dbq.GetRecurringIssueForUpdateParams{OrgID: org.ID, TeamID: t.ID, ID: rid})
		if err != nil {
			return notFound(err, "recurring issue")
		}
		if _, err := q.LockTeam(ctx, dbq.LockTeamParams{OrgID: org.ID, ID: t.ID}); err != nil {
			return notFound(err, "team")
		}
		next := cur
		if in.Title != nil {
			if next.Title, err = validateTitle(*in.Title); err != nil {
				return err
			}
		}
		if in.Description != nil {
			if err := validateDescription(*in.Description); err != nil {
				return err
			}
			next.Description = *in.Description
		}
		if in.Priority != nil {
			if next.Priority, err = validatePriority(*in.Priority); err != nil {
				return err
			}
		}
		if in.Estimate.Set {
			next.Estimate = nil
			if !in.Estimate.Null {
				v := in.Estimate.V
				next.Estimate = &v
			}
			if err := validateEstimate(next.Estimate); err != nil {
				return err
			}
		}
		if in.Assignee.Set {
			next.AssigneeID = nil
			if !in.Assignee.Null {
				a, err := resolveAssignee(ctx, q, org.ID, p, in.Assignee.V)
				if err != nil {
					return err
				}
				next.AssigneeID = &a
			}
		}
		if in.DueInDays.Set {
			next.DueInDays = nil
			if !in.DueInDays.Null {
				if next.DueInDays, err = validateDueInDays(in.DueInDays.V); err != nil {
					return err
				}
			}
		}
		reschedule := false
		if in.RunTime != nil {
			if next.RunMinute, err = parseRunTime(*in.RunTime); err != nil {
				return err
			}
			reschedule = reschedule || next.RunMinute != cur.RunMinute
		}
		if in.WaitForDone != nil {
			next.WaitForDone = *in.WaitForDone
		}
		if in.Weekdays != nil {
			if next.Weekdays, err = weekdayMask(RecurWeekly, *in.Weekdays); err != nil {
				return err
			}
			reschedule = reschedule || next.Weekdays != cur.Weekdays
		}
		if in.Frequency != nil {
			next.Frequency, reschedule = *in.Frequency, true
		}
		if in.Interval != nil {
			next.IntervalCount, reschedule = int32(*in.Interval), true
		}
		if err := validateRecurFrequency(next.Frequency, int(next.IntervalCount)); err != nil {
			return err
		}
		if next.Frequency != RecurWeekly {
			if in.Weekdays != nil && len(*in.Weekdays) > 0 {
				return httpx.Invalid("weekdays apply to a weekly schedule only")
			}
			// A change away from weekly drops the set.
			reschedule = reschedule || cur.Weekdays != 0
			next.Weekdays = 0
		}
		if in.StartDate != nil {
			if next.StartDate, err = parseRecurStart(*in.StartDate); err != nil {
				return err
			}
			reschedule = true
		}
		if in.Paused != nil {
			if cur.Paused && !*in.Paused {
				reschedule = true // a resume never catches up
				next.FailCount, next.LastError = 0, nil
			}
			next.Paused = *in.Paused
			next.PausedReason = nil
			if next.Paused {
				if cur.Paused {
					next.PausedReason = cur.PausedReason // already paused: keep the reason
				} else {
					m := "manual"
					next.PausedReason = &m
				}
			}
		}
		// next_run_at is written from the locked copy; it moves only when the
		// schedule changes or the schedule resumes.
		if reschedule {
			next.FailCount, next.LastError = 0, nil
			next.NextRunAt = nextRecurrenceAt(next.StartDate, next.Frequency, int(next.IntervalCount), next.Weekdays, int(next.RunMinute), teamZone(t), s.now())
		}
		row, err := q.UpdateRecurringIssue(ctx, dbq.UpdateRecurringIssueParams{
			OrgID: org.ID, TeamID: t.ID, ID: rid, Title: next.Title, Description: next.Description, Priority: next.Priority,
			Estimate: next.Estimate, AssigneeID: next.AssigneeID, DueInDays: next.DueInDays, Frequency: next.Frequency,
			IntervalCount: next.IntervalCount, StartDate: next.StartDate, Paused: next.Paused, PausedReason: next.PausedReason, NextRunAt: next.NextRunAt, FailCount: next.FailCount, LastError: next.LastError,
			RunMinute: next.RunMinute, Weekdays: next.Weekdays, WaitForDone: next.WaitForDone,
		})
		if err != nil {
			return fmt.Errorf("update recurring issue: %w", err)
		}
		if in.Labels.Set {
			ids := []uuid.UUID{}
			if !in.Labels.Null {
				if ids, err = resolveLabels(ctx, q, org.ID, t.ID, in.Labels.V); err != nil {
					return err
				}
			}
			if err := q.ReplaceRecurringIssueLabels(ctx, dbq.ReplaceRecurringIssueLabelsParams{OrgID: org.ID, RecurringID: rid, LabelIds: ids}); err != nil {
				return fmt.Errorf("set recurring issue labels: %w", err)
			}
		}
		vs, err := recurringViews(ctx, q, org.ID, t, []dbq.RecurringIssue{row})
		if err != nil {
			return err
		}
		out = vs[0]
		return emitRecurringChange(ctx, q, org.ID, t, &p.UserID)
	})
	return out, err
}

// DeleteRecurringIssue removes a schedule. Issues it made stay.
func (s *Service) DeleteRecurringIssue(ctx context.Context, org *auth.Org, p *auth.Principal, teamRef, id string) error {
	rid, err := uuid.Parse(id)
	if err != nil {
		return httpx.NotFound("recurring issue")
	}
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		t, err := resolveTeam(ctx, q, org, teamRef)
		if err != nil {
			return notFound(err, "team")
		}
		n, err := q.DeleteRecurringIssue(ctx, dbq.DeleteRecurringIssueParams{OrgID: org.ID, TeamID: t.ID, ID: rid})
		if err != nil {
			return fmt.Errorf("delete recurring issue: %w", err)
		}
		if n == 0 {
			return httpx.NotFound("recurring issue")
		}
		return emitRecurringChange(ctx, q, org.ID, t, &p.UserID)
	})
}

// --- the job ---------------------------------------------------------------

// RecurringRun counts what one run did.
type RecurringRun struct {
	Due     int // schedules due when the run started
	Created int
	Paused  int
}

// RunRecurringIssueJob runs the job once now (the boot run), then every
// interval until ctx ends. A failed run is logged; the next run repeats it.
func RunRecurringIssueJob(ctx context.Context, run func(context.Context, time.Time) (RecurringRun, error),
	clock func() time.Time, interval time.Duration, log *slog.Logger) {
	once := func() {
		r, err := run(ctx, clock())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.ErrorContext(ctx, "recurring issue job failed", "err", err)
		}
		if r.Created > 0 || r.Paused > 0 {
			log.InfoContext(ctx, "recurring issue job", "due", r.Due, "created", r.Created, "paused", r.Paused)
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

// SetMaxRecurringPerRun changes the cap per run (tests use a small one).
// Call it before the service is shared.
func (s *Service) SetMaxRecurringPerRun(n int) { s.maxRecurring = n }

// maxRecurringFails is the failed runs in a row after which a schedule pauses
// (reason errors). The backoff between tries is in FailRecurringIssue.
const maxRecurringFails = 5

// RunRecurringIssues is one run of the job at the instant now. A failure is
// per schedule: it is collected and recorded (a fixed word, a backoff, and a
// pause at five in a row), the rest still run.
func (s *Service) RunRecurringIssues(ctx context.Context, now time.Time) (RecurringRun, error) {
	limit := DefaultMaxRecurringPerRun
	if s.maxRecurring > 0 {
		limit = s.maxRecurring
	}
	due, err := s.q.ListDueRecurringIssues(ctx, dbq.ListDueRecurringIssuesParams{Now: now, MaxRows: int32(limit)})
	if err != nil {
		return RecurringRun{}, fmt.Errorf("list due recurring issues: %w", err)
	}
	run := RecurringRun{Due: len(due)}
	var errs []error
	for _, d := range due {
		if ctx.Err() != nil {
			return run, ctx.Err()
		}
		made, paused, err := s.runRecurring(ctx, d.OrgID, d.TeamID, d.ID, now)
		if err != nil {
			if ctx.Err() != nil {
				return run, ctx.Err()
			}
			errs = append(errs, fmt.Errorf("recurring %s: %w", d.ID, err))
			if p, ferr := s.failRecurring(ctx, d.OrgID, d.TeamID, d.ID, now); ferr != nil {
				errs = append(errs, fmt.Errorf("recurring %s: record failure: %w", d.ID, ferr))
			} else if p {
				run.Paused++
			}
			continue
		}
		if made {
			run.Created++
		}
		if paused {
			run.Paused++
		}
	}
	return run, errors.Join(errs...)
}

// failRecurring records a failed run in its own transaction (the run rolled
// back): the count, a fixed word, a later next_run_at, and a pause at the limit
// with its team.updated event. It stores no error text. Returns whether it paused.
func (s *Service) failRecurring(ctx context.Context, orgID, teamID, id uuid.UUID, now time.Time) (paused bool, err error) {
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		paused = false
		q := s.q.WithTx(tx)
		p, err := q.FailRecurringIssue(ctx, dbq.FailRecurringIssueParams{OrgID: orgID, ID: id, Now: now, MaxFails: maxRecurringFails})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // paused, moved or deleted since
		}
		if err != nil {
			return err
		}
		if !p {
			return nil
		}
		paused = true
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: orgID, ID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return emitRecurringChange(ctx, q, orgID, team, nil)
	})
	return paused, err
}

// runRecurring makes the issue of one due schedule. The schedule row is locked
// and re-tested. Before anything it re-checks the creator as the auth layer
// would: an active human member whose team access still holds the team, else
// the schedule pauses (reason creator or access) and a team.updated event says
// so. The issue is made with the creator's OWN role and access, so the
// assignee, project and cycle rules are those of the creator (decisions-T103
// #16). The schedule moves on BEFORE the issue is made, so the issue.created
// event is the LAST statement of the transaction. A due time missed while the
// server was down makes one issue, not a burst.
func (s *Service) runRecurring(ctx context.Context, orgID, teamID, id uuid.UUID, now time.Time) (made, paused bool, err error) {
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		made, paused = false, false // a retried transaction never double counts
		q := s.q.WithTx(tx)
		r, err := q.LockDueRecurringIssue(ctx, dbq.LockDueRecurringIssueParams{OrgID: orgID, ID: id, Now: now})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // made, paused, moved or deleted since the list, or locked by another run
		}
		if err != nil {
			return err
		}
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: orgID, ID: teamID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		// An archived team makes nothing; the schedule waits (no pause).
		if team.ArchivedAt != nil {
			return nil
		}
		pause := func(reason string) error {
			paused = true
			if err := q.PauseRecurringIssue(ctx, dbq.PauseRecurringIssueParams{OrgID: orgID, ID: id, PausedReason: &reason}); err != nil {
				return err
			}
			return emitRecurringChange(ctx, q, orgID, team, nil) // ids only; the LAST statement
		}
		if r.CreatorID == nil {
			return pause("creator")
		}
		m, err := q.GetRecurringMember(ctx, dbq.GetRecurringMemberParams{OrgID: orgID, UserID: *r.CreatorID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (m.IsAgent || m.Deactivated)) {
			return pause("creator") // gone, left the org, deactivated, or became an agent
		}
		if err != nil {
			return err
		}
		var teamIDs []uuid.UUID
		if auth.NeedsTeamRows(m.Role, m.TeamAccess) {
			if teamIDs, err = q.ListMemberTeamIDs(ctx, dbq.ListMemberTeamIDsParams{OrgID: orgID, UserID: *r.CreatorID}); err != nil {
				return err
			}
		}
		access := auth.NewTeamAccess(m.Role, m.TeamAccess, teamIDs)
		if !access.Can(teamID) {
			return pause("access")
		}
		loc := teamZone(team)
		nextRun := nextRecurrenceAt(r.StartDate, r.Frequency, int(r.IntervalCount), r.Weekdays, int(r.RunMinute), loc, now)
		// "Wait until done": while the last issue made is still open, this due
		// time makes nothing. Only next_run_at moves; last_run_at stays the time
		// of the last issue made (decisions-T125 #5).
		if r.WaitForDone && r.LastIssueID != nil {
			open, err := q.GetRecurringLastIssueOpen(ctx, dbq.GetRecurringLastIssueOpenParams{OrgID: orgID, ID: *r.LastIssueID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil && open {
				return q.SkipRecurringIssue(ctx, dbq.SkipRecurringIssueParams{OrgID: orgID, ID: id, NextRunAt: nextRun})
			}
		}
		if err := q.AdvanceRecurringIssue(ctx, dbq.AdvanceRecurringIssueParams{
			OrgID: orgID, ID: id, NextRunAt: nextRun, LastRunAt: &now,
		}); err != nil {
			return err
		}
		prio := int(r.Priority)
		in := CreateIssueInput{Team: teamID.String(), Title: r.Title, Description: r.Description, Estimate: r.Estimate, Priority: &prio}
		if r.AssigneeID != nil {
			// By username, as a caller sets it: any triage rule (LAUN-282) sees an
			// assignee the caller chose. A user who left or was deactivated is dropped.
			am, err := q.GetRecurringMember(ctx, dbq.GetRecurringMemberParams{OrgID: orgID, UserID: *r.AssigneeID})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if err == nil && !am.Deactivated {
				in.Assignee = am.Username
			}
		}
		if r.DueInDays != nil {
			local := now.In(loc)
			in.DueDate = time.Date(local.Year(), local.Month(), local.Day()+int(*r.DueInDays), 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		}
		due, err := parseOptDue(in.DueDate)
		if err != nil {
			return err
		}
		org := &auth.Org{ID: orgID, Role: m.Role, Access: access}
		p := &auth.Principal{UserID: *r.CreatorID, Username: m.Username}
		// Labels that were archived or deleted since drop out; the run goes on.
		lids, err := q.ListRecurringLabelIDsSystem(ctx, dbq.ListRecurringLabelIDsSystemParams{OrgID: orgID, RecurringID: id, TeamID: &teamID})
		if err != nil {
			return err
		}
		for _, l := range lids {
			in.Labels = append(in.Labels, l.String())
		}
		newID, _, pe, err := s.createIssueTx(ctx, tx, org, p, in, r.Title, r.Priority, due, rankPlan{})
		if err != nil {
			return err
		}
		if err := q.SetRecurringLastIssue(ctx, dbq.SetRecurringLastIssueParams{OrgID: orgID, ID: id, LastIssueID: &newID}); err != nil {
			return err
		}
		made = true
		return pe.emit(ctx, q, orgID)
	})
	return made, paused, err
}

func parseOptDue(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	return parseDueDate(s)
}
