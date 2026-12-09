package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Reminders and the due job (LAUN-293, docs/internal/decisions-T86-snooze-reminders.md).
// A reminder is a private row of its member: no change-feed event, agents get
// 403 at the route. A due reminder makes ONE inbox row (kind reminder, ids
// only) and the reminder is deleted in the same transaction.

// Reminder limits (T86 #7, #8).
const (
	// MaxReminderAhead is the furthest a reminder can be set.
	MaxReminderAhead = 366 * 24 * time.Hour
	// MaxReminders is the most pending reminders one member holds in one org.
	MaxReminders = 200
	// DueInterval is how often the job runs (after the boot run).
	DueInterval = time.Minute
	// dueMaxPerRun bounds one run, so a large backlog never holds the job.
	dueMaxPerRun = 1000
)

// Reminder target types.
const (
	ReminderIssue    = "issue"
	ReminderProject  = "project"
	ReminderDocument = "document"
)

// Reminder is one pending reminder of the caller.
type Reminder struct {
	ID         uuid.UUID `json:"id"`
	TargetType string    `json:"targetType"`
	TargetID   uuid.UUID `json:"targetId"`
	RemindAt   time.Time `json:"remindAt"`
	CreatedAt  time.Time `json:"createdAt"`
}

// ReminderInput is the body of PUT .../reminder.
type ReminderInput struct {
	RemindAt *time.Time `json:"remindAt"`
}

// ReminderList is the body of GET /reminders (at most MaxReminders rows).
type ReminderList struct {
	Items []Reminder `json:"items"`
}

func toReminder(id uuid.UUID, issue, project, document *uuid.UUID, at, created time.Time) Reminder {
	r := Reminder{ID: id, RemindAt: at, CreatedAt: created}
	switch {
	case issue != nil:
		r.TargetType, r.TargetID = ReminderIssue, *issue
	case project != nil:
		r.TargetType, r.TargetID = ReminderProject, *project
	case document != nil:
		r.TargetType, r.TargetID = ReminderDocument, *document
	}
	return r
}

// SetReminder creates or changes the caller's reminder on an item. The caller
// (the API handler) resolved the item with the caller's team access first: a
// hidden item never reaches this method. The time must be after now and at
// most MaxReminderAhead ahead.
func (s *Service) SetReminder(ctx context.Context, org *auth.Org, user uuid.UUID, targetType string, targetID uuid.UUID, in ReminderInput) (Reminder, error) {
	if in.RemindAt == nil || in.RemindAt.IsZero() {
		return Reminder{}, httpx.Invalid("remindAt is required")
	}
	now := s.now()
	if !in.RemindAt.After(now) {
		return Reminder{}, httpx.Invalid("remindAt must be in the future")
	}
	if in.RemindAt.After(now.Add(MaxReminderAhead)) {
		return Reminder{}, httpx.Invalid("remindAt must be at most %d days ahead", int(MaxReminderAhead/(24*time.Hour)))
	}
	at := in.RemindAt.UTC()
	var out Reminder
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// One writer at a time per member, so the cap holds under concurrency.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "reminders:"+user.String()); err != nil {
			return fmt.Errorf("lock reminders: %w", err)
		}
		switch targetType {
		case ReminderIssue:
			r, err := q.UpsertIssueReminder(ctx, dbq.UpsertIssueReminderParams{OrgID: org.ID, UserID: user, IssueID: &targetID, RemindAt: at})
			if err != nil {
				return err
			}
			out = toReminder(r.ID, r.IssueID, r.ProjectID, r.DocumentID, r.RemindAt, r.CreatedAt)
		case ReminderProject:
			r, err := q.UpsertProjectReminder(ctx, dbq.UpsertProjectReminderParams{OrgID: org.ID, UserID: user, ProjectID: &targetID, RemindAt: at})
			if err != nil {
				return err
			}
			out = toReminder(r.ID, r.IssueID, r.ProjectID, r.DocumentID, r.RemindAt, r.CreatedAt)
		case ReminderDocument:
			r, err := q.UpsertDocumentReminder(ctx, dbq.UpsertDocumentReminderParams{OrgID: org.ID, UserID: user, DocumentID: &targetID, RemindAt: at})
			if err != nil {
				return err
			}
			out = toReminder(r.ID, r.IssueID, r.ProjectID, r.DocumentID, r.RemindAt, r.CreatedAt)
		default:
			return fmt.Errorf("reminder target %q", targetType)
		}
		n, err := q.CountMemberReminders(ctx, dbq.CountMemberRemindersParams{OrgID: org.ID, UserID: user})
		if err != nil {
			return fmt.Errorf("count reminders: %w", err)
		}
		if n > MaxReminders {
			return httpx.Invalid("at most %d pending reminders", MaxReminders)
		}
		return nil
	})
	if err != nil {
		var he *httpx.Error
		if errors.As(err, &he) {
			return Reminder{}, err
		}
		return Reminder{}, fmt.Errorf("set reminder: %w", err)
	}
	return out, nil
}

// ListReminders lists the caller's pending reminders for items the caller can
// see, soonest first.
func (s *Service) ListReminders(ctx context.Context, org *auth.Org, user uuid.UUID) (ReminderList, error) {
	scopeAll, scopeIDs := org.Access.Args()
	rows, err := s.q.ListMemberReminders(ctx, dbq.ListMemberRemindersParams{OrgID: org.ID, UserID: user, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return ReminderList{}, fmt.Errorf("list reminders: %w", err)
	}
	out := ReminderList{Items: make([]Reminder, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, toReminder(r.ID, r.IssueID, r.ProjectID, r.DocumentID, r.RemindAt, r.CreatedAt))
	}
	return out, nil
}

// DeleteReminder cancels the caller's own reminder. Another member's, another
// org's or a missing id is 404.
func (s *Service) DeleteReminder(ctx context.Context, org *auth.Org, user, id uuid.UUID) error {
	n, err := s.q.DeleteReminder(ctx, dbq.DeleteReminderParams{OrgID: org.ID, UserID: user, ID: id})
	if err != nil {
		return fmt.Errorf("delete reminder: %w", err)
	}
	if n == 0 {
		return httpx.NotFound("reminder")
	}
	return nil
}

// DueRun counts what one run of the due job did.
type DueRun struct {
	Delivered int // reminders that made an inbox row
	Dropped   int // reminders deleted with no row (the member lost the item, or left)
	Returned  int // snoozed rows that came back
	Failed    int // reminders that failed this run (skipped; parked after 5 attempts)
	// Orgs are the orgs whose inbox streams need a wake-up.
	Orgs []uuid.UUID
}

// DeliverDue is one run of the job at the instant now (T86 #11): it returns the
// due snoozed rows to the top of their inbox, unread, and delivers the due
// reminders. Each reminder is its own transaction (a row lock that other
// instances skip), so a restart, a second instance or a repeated run never
// delivers twice. It wakes the open inbox streams of the orgs it changed.
func (s *Service) DeliverDue(ctx context.Context, now time.Time) (DueRun, error) {
	var run DueRun
	orgs := map[uuid.UUID]bool{}
	var errs []error

	returned, err := s.q.ReturnDueSnoozes(ctx, now)
	if err != nil {
		errs = append(errs, fmt.Errorf("return snoozes: %w", err))
	}
	run.Returned = len(returned)
	for _, o := range returned {
		orgs[o] = true
	}
	if _, err := s.q.ClearDueArchivedSnoozes(ctx, now); err != nil {
		errs = append(errs, fmt.Errorf("clear archived snoozes: %w", err))
	}

	var skip []uuid.UUID // reminders that failed in this run (T86 #11): one bad row never blocks the rest
	for i := 0; i < dueMaxPerRun; i++ {
		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}
		id, org, delivered, ok, err := s.deliverOne(ctx, now, skip)
		if err != nil {
			errs = append(errs, err)
			if id == uuid.Nil {
				break // the claim itself failed: nothing to skip
			}
			// Count the attempt (a reminder with 5 is parked) and go on with the next one.
			_ = s.q.BumpReminderAttempts(ctx, id)
			skip = append(skip, id)
			run.Failed++
			continue
		}
		if !ok {
			break
		}
		if delivered {
			run.Delivered++
			orgs[org] = true
		} else {
			run.Dropped++
		}
	}
	for o := range orgs {
		run.Orgs = append(run.Orgs, o)
		// A missed wake-up costs only the stream's poll delay.
		_ = s.q.NotifyEvents(ctx, o.String())
	}
	slices.SortFunc(run.Orgs, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return run, errors.Join(errs...)
}

// deliverOne claims one due reminder and delivers or drops it. ok is false
// when no reminder is due.
func (s *Service) deliverOne(ctx context.Context, now time.Time, skip []uuid.UUID) (id, org uuid.UUID, delivered, ok bool, err error) {
	if skip == nil {
		skip = []uuid.UUID{}
	}
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		r, err := q.ClaimDueReminder(ctx, dbq.ClaimDueReminderParams{Now: now, Skip: skip})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("claim reminder: %w", err)
		}
		ok, org, id = true, r.OrgID, r.ID
		sees, err := reminderRecipientSees(ctx, q, r)
		if err != nil {
			return err
		}
		if sees {
			data, _ := json.Marshal(map[string]any{"reminderId": r.ID, "remindAt": r.RemindAt}) // ids and a time only
			if _, err := q.InsertReminderNotification(ctx, dbq.InsertReminderNotificationParams{
				OrgID: r.OrgID, RecipientID: r.UserID, IssueID: r.IssueID, ProjectID: r.ProjectID, DocumentID: r.DocumentID,
				Data: data, DedupeKey: "reminder:" + r.ID.String(), CreatedAt: now,
			}); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("insert reminder notification: %w", err)
			}
			delivered = true
		}
		// A reminder fires once; a hidden item delivers nothing (T86 #10).
		return q.DeleteReminderByID(ctx, dbq.DeleteReminderByIDParams{OrgID: r.OrgID, ID: r.ID})
	})
	return id, org, delivered, ok, err
}

// reminderRecipientSees is the T13 eligibility rule at delivery time: the
// member is active and human, and sees the item's team or project.
func reminderRecipientSees(ctx context.Context, q *dbq.Queries, r dbq.Reminder) (bool, error) {
	users := []uuid.UUID{r.UserID}
	switch {
	case r.IssueID != nil:
		is, err := q.GetMailIssue(ctx, dbq.GetMailIssueParams{OrgID: r.OrgID, ID: *r.IssueID})
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("reminder issue: %w", err)
		}
		ids, err := q.ListNotifyEligibleUsers(ctx, dbq.ListNotifyEligibleUsersParams{OrgID: r.OrgID, UserIds: users, TeamID: is.TeamID})
		return len(ids) == 1, err
	case r.ProjectID != nil:
		ids, err := q.ListNotifyEligibleProjectUsers(ctx, dbq.ListNotifyEligibleProjectUsersParams{OrgID: r.OrgID, UserIds: users, ProjectID: *r.ProjectID})
		return len(ids) == 1, err
	case r.DocumentID != nil:
		ids, err := documentEligibleUsers(ctx, q, r.OrgID, *r.DocumentID, users)
		return len(ids) == 1, err
	}
	return false, nil
}

// RunDueJob runs DeliverDue once now (the boot run), then every interval until
// ctx ends. A failed run is logged and the loop goes on. It logs counts only.
func RunDueJob(ctx context.Context, s *Service, clock func() time.Time, interval time.Duration, log *slog.Logger) {
	once := func() {
		run, err := s.DeliverDue(ctx, clock())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.ErrorContext(ctx, "reminder job failed", "err", err)
		}
		if run.Delivered+run.Dropped+run.Returned > 0 {
			log.InfoContext(ctx, "reminder job", "delivered", run.Delivered, "dropped", run.Dropped, "snoozes_returned", run.Returned)
		}
		if run.Failed > 0 {
			log.WarnContext(ctx, "reminder job: reminders failed", "failed", run.Failed)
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
