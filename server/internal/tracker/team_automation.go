package tracker

import (
	"context"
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
	"devops/internal/events"
	"devops/internal/httpx"
)

// Team automations (LAUN-257, docs/internal/decisions-T80-team-automations.md).
//
// A team may close issues that nobody has touched for a while, and archive
// issues that have been closed for a while. Both are off by default (NULL).
// The job is one pass per interval, like the cycle job. Every issue is its own
// transaction under the team's automation lock; the issue is locked and its
// eligibility is tested AGAIN under that lock, so two instances, a restart or a
// repeated run never change an issue twice.

// The settings sets. A value outside the set is 400 validation_failed.
var (
	AutoCloseDaysSet     = []int{30, 60, 90, 180}
	AutoArchiveMonthsSet = []int{1, 3, 6, 12}
)

// DefaultMaxAutomationPerRun caps the issues one run closes (and archives) for
// one team. The cap is not an error: the next run continues.
const DefaultMaxAutomationPerRun = 200

// AutomationRun counts what one run did.
type AutomationRun struct {
	Teams    int // teams with a setting on
	Closed   int
	Archived int
}

// SetMaxAutomationPerRun changes the cap per team, kind and run (tests use a
// small one). Call it before the service is shared.
func (s *Service) SetMaxAutomationPerRun(n int) { s.maxAutomation = n }

// subMonths is t minus n calendar months with the month end clamped: Mar 31
// minus one month is Feb 28 (or 29), never Mar 3 (decisions-T80 #8).
func subMonths(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month()-time.Month(n), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
	last := time.Date(first.Year(), first.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
	return time.Date(first.Year(), first.Month(), min(t.Day(), last), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location())
}

func (s *Service) automationCap() int {
	if s.maxAutomation > 0 {
		return s.maxAutomation
	}
	return DefaultMaxAutomationPerRun
}

func lockTeamAutomation(ctx context.Context, tx pgx.Tx, teamID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:team-automation:' || $1::text, 0))`, teamID); err != nil {
		return fmt.Errorf("team automation lock: %w", err)
	}
	return nil
}

// applyAutomationInput validates the two settings of a team PATCH and returns
// the new values and the changed field names. A null turns the automation off.
func applyAutomationInput(cur dbq.Team, closeDays, archiveMonths httpx.Opt[int]) (days, months *int32, changes []string, err error) {
	days, months = cur.AutoCloseDays, cur.AutoArchiveMonths
	set := func(o httpx.Opt[int], allowed []int, field, unit string, now **int32, was *int32) error {
		if !o.Set {
			return nil
		}
		var v *int32
		if !o.Null {
			if !slices.Contains(allowed, o.V) {
				return httpx.Invalid("%s must be null (off) or one of %v %s", field, allowed, unit)
			}
			n := int32(o.V)
			v = &n
		}
		if (v == nil) != (was == nil) || (v != nil && *v != *was) {
			*now = v
			changes = append(changes, field)
		}
		return nil
	}
	if err = set(closeDays, AutoCloseDaysSet, "autoCloseDays", "days", &days, cur.AutoCloseDays); err != nil {
		return
	}
	err = set(archiveMonths, AutoArchiveMonthsSet, "autoArchiveMonths", "months", &months, cur.AutoArchiveMonths)
	return
}

// RunTeamAutomationJob runs the job once now (the boot run), then every
// interval until ctx ends. A failed run is logged; the next run repeats the work.
func RunTeamAutomationJob(ctx context.Context, run func(context.Context, time.Time) (AutomationRun, error),
	clock func() time.Time, interval time.Duration, log *slog.Logger) {
	once := func() {
		r, err := run(ctx, clock())
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.ErrorContext(ctx, "team automation job failed", "err", err)
		}
		if r.Closed > 0 || r.Archived > 0 {
			log.InfoContext(ctx, "team automation job", "teams", r.Teams, "closed", r.Closed, "archived", r.Archived)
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

// RunTeamAutomations is one run of the job at the instant now. A failure is
// per team (and per issue): it is collected, the rest still run.
func (s *Service) RunTeamAutomations(ctx context.Context, now time.Time) (AutomationRun, error) {
	teams, err := s.q.ListAutomationTeams(ctx)
	if err != nil {
		return AutomationRun{}, fmt.Errorf("list automation teams: %w", err)
	}
	var run AutomationRun
	var errs []error
	for _, t := range teams {
		if ctx.Err() != nil {
			return run, ctx.Err()
		}
		run.Teams++
		n, err := s.autoCloseTeam(ctx, t.OrgID, t.ID, now)
		run.Closed += n
		if err != nil {
			errs = append(errs, fmt.Errorf("team %s close: %w", t.ID, err))
		}
		n, err = s.autoArchiveTeam(ctx, t.OrgID, t.ID, now)
		run.Archived += n
		if err != nil {
			errs = append(errs, fmt.Errorf("team %s archive: %w", t.ID, err))
		}
	}
	return run, errors.Join(errs...)
}

func (s *Service) autoCloseTeam(ctx context.Context, orgID, teamID uuid.UUID, now time.Time) (int, error) {
	team, err := s.q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: orgID, ID: teamID})
	if err != nil || team.AutoCloseDays == nil || team.ArchivedAt != nil {
		return 0, ignoreNoRows(err)
	}
	ids, err := s.q.ListAutoCloseCandidates(ctx, dbq.ListAutoCloseCandidatesParams{
		OrgID: orgID, TeamID: teamID, Cutoff: now.AddDate(0, 0, -int(*team.AutoCloseDays)), MaxRows: int32(s.automationCap())})
	if err != nil {
		return 0, fmt.Errorf("list candidates: %w", err)
	}
	var n int
	var errs []error
	if len(ids) >= s.automationCap() {
		// The oldest go first, so a team with more candidates than the cap is worked
		// through in order, one cap per run (decisions-T80 #14). Counts only.
		slog.InfoContext(ctx, "team automation cap reached", "kind", "close", "team", teamID, "cap", len(ids))
	}
	for _, id := range ids {
		done, err := s.autoCloseIssue(ctx, orgID, teamID, id, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("issue %s: %w", id, err))
			continue
		}
		if done {
			n++
		}
	}
	return n, errors.Join(errs...)
}

func ignoreNoRows(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	return err
}

func (s *Service) autoCloseIssue(ctx context.Context, orgID, teamID, id uuid.UUID, now time.Time) (done bool, err error) {
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		done = false // a retried closure never double counts
		q := s.q.WithTx(tx)
		if err := lockTeamAutomation(ctx, tx, teamID); err != nil {
			return err
		}
		// The rank lock, then the issue row: the order of every writer (decisions-T14 #10).
		if err := rankLock(ctx, tx, teamID); err != nil {
			return err
		}
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: orgID, ID: teamID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (team.AutoCloseDays == nil || team.ArchivedAt != nil)) {
			return nil // deleted or turned off since the list
		}
		if err != nil {
			return err
		}
		to, err := q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: orgID, TeamID: teamID, Type: "canceled"})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // a team without a canceled state is left alone
		}
		if err != nil {
			return err
		}
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: orgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if cur.TeamID != teamID {
			return nil
		}
		ok, err := q.ListAutoCloseCandidates(ctx, dbq.ListAutoCloseCandidatesParams{
			OrgID: orgID, TeamID: teamID, IssueID: &id, Cutoff: now.AddDate(0, 0, -int(*team.AutoCloseDays)), MaxRows: 1})
		if err != nil {
			return err
		}
		if len(ok) == 0 {
			return nil // touched, moved or closed since the list
		}
		started, completed, canceled := stateTimestamps(to.Type, now, cur.StartedAt, cur.CompletedAt, cur.CanceledAt)
		rank, err := topRank(ctx, q, orgID, teamID, to.ID)
		if err != nil {
			return err
		}
		if err := holdActiveState(ctx, q, orgID, to.ID); err != nil {
			return err
		}
		updated, err := q.UpdateIssue(ctx, dbq.UpdateIssueParams{
			OrgID: orgID, ID: id, Title: cur.Title, Description: cur.Description, StateID: to.ID,
			Priority: cur.Priority, Estimate: cur.Estimate, AssigneeID: cur.AssigneeID, DelegateID: cur.DelegateID, ParentID: cur.ParentID,
			ProjectID: cur.ProjectID, MilestoneID: cur.MilestoneID, CycleID: cur.CycleID, DueDate: cur.DueDate,
			StartedAt: started, CompletedAt: completed, CanceledAt: canceled, SortOrder: rank,
		})
		if err != nil {
			return fmt.Errorf("close issue: %w", err)
		}
		// History: source system, no actor (decisions-T80 #7).
		if err := q.InsertStateChange(ctx, dbq.InsertStateChangeParams{
			OrgID: orgID, IssueID: id, FromStateID: &cur.StateID, ToStateID: to.ID, Source: "system",
		}); err != nil {
			return fmt.Errorf("insert state change: %w", err)
		}
		done = true
		// Ids only. The LAST statement of the transaction.
		_, err = events.Emit(ctx, q, orgID, events.Event{
			Type: events.IssueUpdated, EntityType: "issue", EntityID: id,
			Payload: map[string]any{
				"id": id, "identifier": Identifier(team.Key, cur.Number), "changes": []string{"state", "sortOrder"},
				"version": updated.Version, "sortOrder": rank, "stateId": to.ID, "fromStateId": cur.StateID, "toStateId": to.ID,
				"source": "system", "reason": ReasonAutoClose, "teamId": teamID, "assigneeId": cur.AssigneeID,
			},
		}, events.ScopeTeams(teamID))
		return err
	})
	return done, err
}

// The reason words of an automation event. The notify consumer makes no
// notification for the first two (decisions-T80 #9).
const (
	ReasonAutoClose   = "auto_close"
	ReasonAutoArchive = "auto_archive"
)

func (s *Service) autoArchiveTeam(ctx context.Context, orgID, teamID uuid.UUID, now time.Time) (int, error) {
	team, err := s.q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: orgID, ID: teamID})
	if err != nil || team.AutoArchiveMonths == nil || team.ArchivedAt != nil {
		return 0, ignoreNoRows(err)
	}
	ids, err := s.q.ListAutoArchiveCandidates(ctx, dbq.ListAutoArchiveCandidatesParams{
		OrgID: orgID, TeamID: teamID, Cutoff: subMonths(now, int(*team.AutoArchiveMonths)), MaxRows: int32(s.automationCap())})
	if err != nil {
		return 0, fmt.Errorf("list candidates: %w", err)
	}
	var n int
	var errs []error
	if len(ids) >= s.automationCap() {
		slog.InfoContext(ctx, "team automation cap reached", "kind", "archive", "team", teamID, "cap", len(ids))
	}
	for _, id := range ids {
		done, err := s.autoArchiveIssue(ctx, orgID, teamID, id, now)
		if err != nil {
			errs = append(errs, fmt.Errorf("issue %s: %w", id, err))
			continue
		}
		if done {
			n++
		}
	}
	return n, errors.Join(errs...)
}

func (s *Service) autoArchiveIssue(ctx context.Context, orgID, teamID, id uuid.UUID, now time.Time) (done bool, err error) {
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		done = false
		q := s.q.WithTx(tx)
		if err := lockTeamAutomation(ctx, tx, teamID); err != nil {
			return err
		}
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: orgID, ID: teamID})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && (team.AutoArchiveMonths == nil || team.ArchivedAt != nil)) {
			return nil
		}
		if err != nil {
			return err
		}
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: orgID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if cur.TeamID != teamID {
			return nil
		}
		ok, err := q.ListAutoArchiveCandidates(ctx, dbq.ListAutoArchiveCandidatesParams{
			OrgID: orgID, TeamID: teamID, IssueID: &id, Cutoff: subMonths(now, int(*team.AutoArchiveMonths)), MaxRows: 1})
		if err != nil {
			return err
		}
		if len(ok) == 0 {
			return nil
		}
		done = true
		return s.archiveLocked(ctx, q, orgID, team, cur, true, now, nil, "system", ReasonAutoArchive)
	})
	return done, err
}

// archiveLocked archives (or restores) a locked issue and writes the timeline
// row and the event, the event LAST. actor is nil for the job.
func (s *Service) archiveLocked(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, team dbq.Team, cur dbq.Issue,
	archive bool, now time.Time, actor *uuid.UUID, source, reason string) error {
	var updated dbq.Issue
	var err error
	kind := ActArchived
	if archive {
		updated, err = q.ArchiveIssue(ctx, dbq.ArchiveIssueParams{OrgID: orgID, ID: cur.ID, At: &now})
	} else {
		kind = ActUnarchived
		updated, err = q.UnarchiveIssue(ctx, dbq.UnarchiveIssueParams{OrgID: orgID, ID: cur.ID, At: now})
	}
	if err != nil {
		return fmt.Errorf("archive issue: %w", err)
	}
	if err := insertActivity(ctx, q, orgID, cur.ID, actor, source, activityRow{kind: kind}); err != nil {
		return err
	}
	_, err = events.Emit(ctx, q, orgID, events.Event{
		Type: events.IssueUpdated, EntityType: "issue", EntityID: cur.ID, ActorID: actor,
		Payload: map[string]any{
			"id": cur.ID, "identifier": Identifier(team.Key, cur.Number), "changes": []string{"archivedAt"},
			"version": updated.Version, "reason": reason, "teamId": cur.TeamID, "assigneeId": cur.AssigneeID,
		},
	}, events.ScopeTeams(cur.TeamID))
	return err
}

// SetIssueArchived is POST /issues/{issue}/archive and /unarchive (member
// scope, decisions-T80 #12). Archive takes only a closed issue with no open
// sub-issue; a repeat is a no-op (no version bump, no event). A restore starts
// the auto-archive wait again (updated_at moves).
func (s *Service) SetIssueArchived(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, archive bool) (Issue, error) {
	var id uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if id, err = resolveIssueID(ctx, q, org, ref); err != nil {
			return err
		}
		var teamID uuid.UUID
		if err := tx.QueryRow(ctx, `/* scope: resolved */ SELECT team_id FROM issues WHERE org_id = $1 AND id = $2`, org.ID, id).Scan(&teamID); err != nil {
			return notFound(err, "issue")
		}
		if err := lockTeamAutomation(ctx, tx, teamID); err != nil {
			return err
		}
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "issue")
		}
		if (cur.ArchivedAt != nil) == archive {
			return nil // already there
		}
		if archive {
			st, err := q.GetStateByIDSystem(ctx, dbq.GetStateByIDSystemParams{OrgID: org.ID, ID: cur.StateID})
			if err != nil {
				return fmt.Errorf("issue state: %w", err)
			}
			if st.Type != "completed" && st.Type != "canceled" {
				return httpx.Invalid("only a completed or canceled issue can be archived")
			}
			var open bool
			if err := tx.QueryRow(ctx, `/* scope: resolved */ SELECT EXISTS (SELECT 1 FROM issues ch JOIN workflow_states cs ON cs.org_id = ch.org_id AND cs.id = ch.state_id
				WHERE ch.org_id = $1 AND ch.parent_id = $2 AND ch.archived_at IS NULL AND cs.type NOT IN ('completed', 'canceled'))`, org.ID, id).Scan(&open); err != nil {
				return fmt.Errorf("open sub-issues: %w", err)
			}
			if open {
				return httpx.Invalid("the issue has open sub-issues: close or archive them first")
			}
		}
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: org.ID, ID: cur.TeamID})
		if err != nil {
			return fmt.Errorf("issue team: %w", err)
		}
		reason := "archive"
		if !archive {
			reason = "restore"
		}
		return s.archiveLocked(ctx, q, org.ID, team, cur, archive, s.now(), &p.UserID, "api", reason)
	})
	if err != nil {
		return Issue{}, err
	}
	return s.getIssueByID(ctx, org, p, id, Includes{})
}
