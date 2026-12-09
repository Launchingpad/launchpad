package tracker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/dbq"
	"devops/internal/events"
)

// Sub-issue automation (LAUN-259, decisions-T74-subissue-automation.md).
//
// Two per-team switches, both off by default:
//
//   - auto_close_parent: when a sub-issue moves to a completed or canceled
//     state and every non-archived sub-issue of the same team is then
//     completed or canceled (at least one completed), the parent moves to the
//     team's first completed state.
//   - auto_close_children: when an issue moves to a completed state, its open
//     sub-issues move to the team's first completed state; to a canceled
//     state, to the first canceled state.
//
// Rules that keep it safe:
//   - Only issues of the SAME team as the issue that moved take part, so the
//     automation never reads or changes an issue the actor may not see, and
//     it never reveals one (a hidden sub-issue does not count for or against
//     the parent).
//   - A move made by the automation goes on in ONE direction only (a move
//     found by the up rule goes up, a move found by the down rule goes down),
//     and an issue is touched at most once per cascade, so nothing loops.
//   - The cascade stops at MaxCascadeDepth levels and MaxCascadeMoves issues,
//     flags the events it made with "capped": true and logs counts only.
//   - A move is written as the git workflow writes one: a state history row
//     with source "system" and no actor, an issue.updated event with no actor,
//     the version bumped, the issue at the top of its new column.
//   - The caller holds the team's rank lock (every path that changes a state
//     takes it before any issue row) and emits the returned events after its
//     own, as the last statements of the transaction.
const (
	// MaxCascadeDepth is the number of levels a cascade goes below or above
	// the issue that moved; MaxCascadeMoves is the number of issues it may move.
	MaxCascadeDepth = 10
	MaxCascadeMoves = 200
)

type cascadeDir int

const (
	dirBoth cascadeDir = iota
	dirUp
	dirDown
)

type subIssueCascade struct {
	s      *Service
	q      *dbq.Queries
	orgID  uuid.UUID
	now    time.Time
	seen   map[uuid.UUID]bool
	teams  map[uuid.UUID]dbq.Team
	states map[uuid.UUID]dbq.WorkflowState
	evs    []events.Event
	pls    []map[string]any // the payload of evs[i], to add the cascade-wide fields
	capped bool
}

func isTerminalState(t string) bool { return t == "completed" || t == "canceled" }

// runSubIssueAutomation runs the automation for an issue that has just moved
// to state `to`. It returns the events of the moves it made (none when the
// team's switches are off or nothing qualifies). actor is the person whose
// change started the cascade (nil for a git move); it goes into each event as
// "automationActor", an id only, so the notification consumer can skip that
// person (decisions-T74 #10). The event's own actor stays empty.
func (s *Service) runSubIssueAutomation(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, moved dbq.Issue, to dbq.WorkflowState, actor *uuid.UUID) ([]events.Event, error) {
	if !isTerminalState(to.Type) {
		return nil, nil
	}
	c := &subIssueCascade{s: s, q: q, orgID: orgID, now: s.now(), seen: map[uuid.UUID]bool{moved.ID: true},
		teams: map[uuid.UUID]dbq.Team{}, states: map[uuid.UUID]dbq.WorkflowState{to.ID: to}}
	if err := c.after(ctx, moved, to, dirBoth, 0); err != nil {
		return nil, err
	}
	for _, pl := range c.pls {
		if actor != nil {
			pl["automationActor"] = *actor
		}
		if c.capped {
			pl["capped"] = true
		}
	}
	if c.capped {
		slog.Warn("sub-issue automation: cascade capped", "org_id", orgID, "moves", len(c.evs),
			"max_moves", MaxCascadeMoves, "max_depth", MaxCascadeDepth)
	}
	return c.evs, nil
}

func (c *subIssueCascade) team(ctx context.Context, id uuid.UUID) (dbq.Team, error) {
	if t, ok := c.teams[id]; ok {
		return t, nil
	}
	t, err := c.q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: c.orgID, ID: id})
	if err != nil {
		return dbq.Team{}, fmt.Errorf("automation team: %w", err)
	}
	c.teams[id] = t
	return t, nil
}

func (c *subIssueCascade) state(ctx context.Context, id uuid.UUID) (dbq.WorkflowState, error) {
	if st, ok := c.states[id]; ok {
		return st, nil
	}
	st, err := c.q.GetStateByIDSystem(ctx, dbq.GetStateByIDSystemParams{OrgID: c.orgID, ID: id})
	if err != nil {
		return dbq.WorkflowState{}, fmt.Errorf("automation state: %w", err)
	}
	c.states[id] = st
	return st, nil
}

// after applies the rules to an issue that just moved to a terminal state.
func (c *subIssueCascade) after(ctx context.Context, is dbq.Issue, to dbq.WorkflowState, dir cascadeDir, depth int) error {
	if !isTerminalState(to.Type) {
		return nil
	}
	team, err := c.team(ctx, is.TeamID)
	if err != nil {
		return err
	}
	if dir != dirUp && team.AutoCloseChildren {
		if err := c.closeChildren(ctx, is, team, to, depth); err != nil {
			return err
		}
	}
	if dir != dirDown && team.AutoCloseParent && is.ParentID != nil {
		if err := c.closeParent(ctx, is, team, depth); err != nil {
			return err
		}
	}
	return nil
}

func (c *subIssueCascade) closeChildren(ctx context.Context, parent dbq.Issue, team dbq.Team, parentState dbq.WorkflowState, depth int) error {
	target, err := c.q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: c.orgID, TeamID: team.ID, Type: parentState.Type})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // the team has no such state: nothing to move to
	}
	if err != nil {
		return fmt.Errorf("automation target state: %w", err)
	}
	kids, err := c.q.LockSubIssuesOfTeam(ctx, dbq.LockSubIssuesOfTeamParams{OrgID: c.orgID, ParentID: &parent.ID, TeamID: team.ID})
	if err != nil {
		return fmt.Errorf("lock sub-issues: %w", err)
	}
	for _, kid := range kids {
		if c.seen[kid.ID] {
			continue
		}
		from, err := c.state(ctx, kid.StateID)
		if err != nil {
			return err
		}
		if isTerminalState(from.Type) {
			continue
		}
		if c.atCap(depth) {
			return nil
		}
		moved, err := c.move(ctx, kid, from, target, team, "closeChildren")
		if err != nil {
			return err
		}
		if err := c.after(ctx, moved, target, dirDown, depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (c *subIssueCascade) closeParent(ctx context.Context, child dbq.Issue, team dbq.Team, depth int) error {
	// An unlocked read first: a parent of another team is neither locked nor
	// changed (decisions-T74 #4). The team lock the caller holds does not cover
	// that team's rows, so the lock is taken only for a same-team parent.
	peek, err := c.q.GetIssueByIDSystem(ctx, dbq.GetIssueByIDSystemParams{OrgID: c.orgID, ID: *child.ParentID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read parent: %w", err)
	}
	if peek.TeamID != team.ID || peek.ArchivedAt != nil || c.seen[peek.ID] {
		return nil
	}
	parent, err := c.q.LockIssue(ctx, dbq.LockIssueParams{OrgID: c.orgID, ID: peek.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("lock parent: %w", err)
	}
	if parent.ArchivedAt != nil {
		return nil
	}
	from, err := c.state(ctx, parent.StateID)
	if err != nil {
		return err
	}
	if isTerminalState(from.Type) {
		return nil
	}
	kids, err := c.q.LockSubIssuesOfTeam(ctx, dbq.LockSubIssuesOfTeamParams{OrgID: c.orgID, ParentID: &parent.ID, TeamID: team.ID})
	if err != nil {
		return fmt.Errorf("lock sub-issues: %w", err)
	}
	completed := 0
	for _, kid := range kids {
		st, err := c.state(ctx, kid.StateID)
		if err != nil {
			return err
		}
		if !isTerminalState(st.Type) {
			return nil
		}
		if st.Type == "completed" {
			completed++
		}
	}
	if completed == 0 {
		return nil // every sub-issue was canceled: nothing was done
	}
	if c.atCap(depth) {
		return nil
	}
	target, err := c.q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: c.orgID, TeamID: team.ID, Type: "completed"})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("automation target state: %w", err)
	}
	moved, err := c.move(ctx, parent, from, target, team, "closeParent")
	if err != nil {
		return err
	}
	return c.after(ctx, moved, target, dirUp, depth+1)
}

// atCap tells whether one more move at this depth would pass a cap, and notes
// it: the events then carry "capped": true.
func (c *subIssueCascade) atCap(depth int) bool {
	if depth >= MaxCascadeDepth || len(c.evs) >= MaxCascadeMoves {
		c.capped = true
		return true
	}
	return false
}

// move writes one automation move and records its event.
func (c *subIssueCascade) move(ctx context.Context, cur dbq.Issue, from, to dbq.WorkflowState, team dbq.Team, rule string) (dbq.Issue, error) {
	c.seen[cur.ID] = true
	started, completed, canceled := stateTimestamps(to.Type, c.now, cur.StartedAt, cur.CompletedAt, cur.CanceledAt)
	rank, err := topRank(ctx, c.q, c.orgID, cur.TeamID, to.ID)
	if err != nil {
		return dbq.Issue{}, err
	}
	if err := holdActiveState(ctx, c.q, c.orgID, to.ID); err != nil {
		return dbq.Issue{}, err
	}
	updated, err := c.q.UpdateIssue(ctx, dbq.UpdateIssueParams{
		OrgID: c.orgID, ID: cur.ID, Title: cur.Title, Description: cur.Description, StateID: to.ID,
		Priority: cur.Priority, Estimate: cur.Estimate, AssigneeID: cur.AssigneeID, ParentID: cur.ParentID,
		ProjectID: cur.ProjectID, MilestoneID: cur.MilestoneID, CycleID: cur.CycleID, DueDate: cur.DueDate,
		StartedAt: started, CompletedAt: completed, CanceledAt: canceled, SortOrder: rank,
	})
	if err != nil {
		return dbq.Issue{}, fmt.Errorf("automation move: %w", err)
	}
	if err := c.q.InsertStateChange(ctx, dbq.InsertStateChangeParams{
		OrgID: c.orgID, IssueID: cur.ID, FromStateID: &from.ID, ToStateID: to.ID, Source: "system",
	}); err != nil {
		return dbq.Issue{}, fmt.Errorf("insert state change: %w", err)
	}
	pl := map[string]any{
		"id": cur.ID, "identifier": Identifier(team.Key, cur.Number), "changes": []string{"state", "sortOrder"},
		"version": updated.Version, "sortOrder": rank, "stateId": to.ID,
		"fromStateId": from.ID, "toStateId": to.ID, "source": "system", "automation": rule,
		"teamId": cur.TeamID, "assigneeId": cur.AssigneeID,
	}
	c.pls = append(c.pls, pl)
	c.evs = append(c.evs, events.Event{Type: events.IssueUpdated, EntityType: "issue", EntityID: cur.ID, Payload: pl})
	return updated, nil
}
