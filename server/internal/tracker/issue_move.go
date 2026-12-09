package tracker

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Move an issue to another team (LAUN-256, docs/internal/decisions-T93-move-issue-team.md).

// MoveIssueInput is the POST /issues/{issue}/move body. Team is the target
// (key or id). State, Labels and CycleID override the mapping (the undo sends
// them); each is checked against the target team.
type MoveIssueInput struct {
	Team    string     `json:"team"`
	Version *int32     `json:"version"` // optional compare-and-swap
	State   string     `json:"state"`   // name or id of a state of the target team
	Labels  *[]string  `json:"labels"`  // names or ids; absent: map by name
	CycleID *uuid.UUID `json:"cycleId"` // a cycle of the target team
}

// MoveDroppedLabel is a label the target team has no match for.
type MoveDroppedLabel struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// MoveDroppedCycle is the cycle the issue left (a cycle belongs to one team).
type MoveDroppedCycle struct {
	ID     uuid.UUID `json:"id"`
	Number int32     `json:"number"`
	Name   *string   `json:"name"`
}

// MoveDropped says what the move did not carry over.
type MoveDropped struct {
	Labels      []MoveDroppedLabel `json:"labels"`
	Cycle       *MoveDroppedCycle  `json:"cycle"`
	Subscribers int                `json:"subscribers"`
}

// MovePrevious is what an undo needs: the team, state, labels and cycle the
// issue had before the move.
type MovePrevious struct {
	TeamID   uuid.UUID   `json:"teamId"`
	StateID  uuid.UUID   `json:"stateId"`
	LabelIDs []uuid.UUID `json:"labelIds"`
	CycleID  *uuid.UUID  `json:"cycleId"`
}

// MoveResult is the answer of a move.
type MoveResult struct {
	Issue          Issue        `json:"issue"`
	Moved          bool         `json:"moved"` // false: the issue was in that team already
	FromIdentifier string       `json:"fromIdentifier"`
	Dropped        MoveDropped  `json:"dropped"`
	Previous       MovePrevious `json:"previous"`
}

// MoveIssue moves one issue to another team, in one transaction: the new
// number (a move back reuses the old one), the mapped state, labels and cycle,
// the alias for the old identifier, the history rows and the two issue.moved
// events (the LAST statements).
func (s *Service) MoveIssue(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, in MoveIssueInput) (MoveResult, error) {
	if strings.TrimSpace(in.Team) == "" {
		return MoveResult{}, httpx.Invalid("team is required")
	}
	scopeAll, scopeIDs := org.Access.Args()
	var (
		id  uuid.UUID
		res MoveResult
	)
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		res = MoveResult{Dropped: MoveDropped{Labels: []MoveDroppedLabel{}}}
		var err error
		if id, err = resolveIssueID(ctx, q, org, ref); err != nil {
			return err
		}
		target, err := resolveTeam(ctx, q, org, in.Team)
		if err != nil {
			// A hidden team reads as an unknown one (decisions-T93 #5).
			return invalidRef(err, "unknown team %q", in.Team)
		}
		// The overrides are checked first, so a hidden or unknown reference is
		// the same 400 whether or not the issue is already in the team.
		var (
			overState  *dbq.WorkflowState
			overLabels []uuid.UUID
			overCycle  *uuid.UUID
		)
		if in.State != "" {
			st, err := resolveState(ctx, q, org, target.ID, in.State)
			if err != nil {
				return err
			}
			overState = &st
		}
		if in.Labels != nil {
			if overLabels, err = resolveLabels(ctx, q, org.ID, target.ID, *in.Labels); err != nil {
				return err
			}
		}
		if in.CycleID != nil {
			cid, err := cycleRef(ctx, q, org, in.CycleID)
			if err != nil {
				return err
			}
			tid, err := q.GetCycleTeamID(ctx, dbq.GetCycleTeamIDParams{OrgID: org.ID, ID: *cid, AllTeams: scopeAll, TeamIds: scopeIDs})
			if err != nil {
				return invalidRef(err, "unknown cycleId")
			}
			if tid != target.ID {
				return httpx.Invalid("cycleId is not a cycle of team %s", target.Key)
			}
			overCycle = cid
		}
		var fromTeamID uuid.UUID
		if err := tx.QueryRow(ctx, `/* scope: resolved */ SELECT team_id FROM issues WHERE org_id = $1 AND id = $2`, org.ID, id).Scan(&fromTeamID); err != nil {
			return notFound(err, "issue")
		}
		// Lock order (decisions-T93 #16): both rank locks in team id order,
		// then the counter row (inside NextIssueNumber), then the issue row.
		lockIDs := []uuid.UUID{fromTeamID, target.ID}
		slices.SortFunc(lockIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		for i, tid := range lockIDs {
			if i > 0 && tid == lockIDs[i-1] {
				continue
			}
			if err := rankLock(ctx, tx, tid); err != nil {
				return err
			}
		}
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "issue")
		}
		if cur.TeamID != fromTeamID {
			return conflict("the issue moved while this request ran; re-read it and retry")
		}
		from, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: org.ID, ID: cur.TeamID})
		if err != nil {
			return fmt.Errorf("issue team: %w", err)
		}
		curLabels, err := q.ListIssueLabelTeams(ctx, dbq.ListIssueLabelTeamsParams{OrgID: org.ID, IssueID: id})
		if err != nil {
			return fmt.Errorf("issue labels: %w", err)
		}
		res.FromIdentifier = Identifier(from.Key, cur.Number)
		res.Previous = MovePrevious{TeamID: cur.TeamID, StateID: cur.StateID, LabelIDs: make([]uuid.UUID, 0, len(curLabels)), CycleID: cur.CycleID}
		for _, l := range curLabels {
			res.Previous.LabelIDs = append(res.Previous.LabelIDs, l.ID)
		}
		if cur.TeamID == target.ID {
			return nil // already there: no write, no event (#10)
		}
		if cur.ArchivedAt != nil {
			return conflict("the issue is archived: restore it first")
		}
		if in.Version != nil && *in.Version != cur.Version {
			return httpx.Errorf(http.StatusConflict, httpx.CodeVersionConflict,
				"issue is at version %d, not %d; re-read it and retry", cur.Version, *in.Version)
		}
		if target.ArchivedAt != nil {
			return httpx.Invalid("team %s is archived", target.Key)
		}

		// State (#17).
		fromState, err := q.GetStateByIDSystem(ctx, dbq.GetStateByIDSystemParams{OrgID: org.ID, ID: cur.StateID})
		if err != nil {
			return fmt.Errorf("issue state: %w", err)
		}
		state, err := mapMoveState(ctx, q, org, target, fromState, overState)
		if err != nil {
			return err
		}

		// Labels (#18).
		labelsAdded, labelsRemoved, err := mapMoveLabels(ctx, q, org.ID, target.ID, curLabels, in.Labels != nil, overLabels, &res.Dropped)
		if err != nil {
			return err
		}

		// Cycle (#19): dropped unless the caller names one of the target team.
		newCycle := overCycle
		if cur.CycleID != nil && (newCycle == nil || *newCycle != *cur.CycleID) {
			c, err := q.GetCycleSystem(ctx, dbq.GetCycleSystemParams{OrgID: org.ID, ID: *cur.CycleID})
			switch {
			case err == nil:
				res.Dropped.Cycle = &MoveDroppedCycle{ID: c.ID, Number: c.Number, Name: c.Name}
			case errors.Is(err, pgx.ErrNoRows):
				res.Dropped.Cycle = &MoveDroppedCycle{ID: *cur.CycleID}
			default:
				return fmt.Errorf("issue cycle: %w", err)
			}
		}

		// Number (#15): a move back reuses the old one, else the counter.
		number, err := q.TakeIssueAliasNumber(ctx, dbq.TakeIssueAliasNumberParams{OrgID: org.ID, TeamID: target.ID, IssueID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			number, err = q.NextIssueNumber(ctx, dbq.NextIssueNumberParams{OrgID: org.ID, TeamID: target.ID})
			if errors.Is(err, pgx.ErrNoRows) {
				return httpx.Invalid("unknown team %q", in.Team) // deleted between the lookup and the lock
			}
		}
		if err != nil {
			return fmt.Errorf("next issue number: %w", err)
		}
		if err := q.InsertIssueAlias(ctx, dbq.InsertIssueAliasParams{OrgID: org.ID, TeamID: cur.TeamID, Number: cur.Number, IssueID: id}); err != nil {
			return fmt.Errorf("insert issue alias: %w", err)
		}

		// Rank (#22) and timestamps (#17).
		rank, err := topRank(ctx, q, org.ID, target.ID, state.ID)
		if err != nil {
			return err
		}
		// Triage rules of the TARGET team (LAUN-390, decisions-T105 #34): an issue that
		// lands in a triage state meets that team's rules, in this transaction, with
		// the values of a move into triage (fill empty fields only; the mover set none).
		var triage *triagePlan
		if state.Type == "triage" && target.TriageEnabled {
			rules, err := loadTriageRules(ctx, q, org.ID, target.ID)
			if err != nil {
				return err
			}
			labelNow := make([]uuid.UUID, 0, len(curLabels)+len(labelsAdded))
			for _, l := range curLabels {
				if !slices.Contains(labelsRemoved, l.ID) {
					labelNow = append(labelNow, l.ID)
				}
			}
			labelNow = append(labelNow, labelsAdded...)
			if triage, err = planTriage(ctx, q, org.ID, target.ID, rules, target.TriageRulesMode, triageFacts{
				labelIDs: labelNow, priority: cur.Priority, assigneeID: cur.AssigneeID, projectID: cur.ProjectID,
				milestoneID: cur.MilestoneID, fillOnly: true,
			}); err != nil {
				return err
			}
		}
		started, completed, canceled := stateTimestamps(state.Type, s.now(), cur.StartedAt, cur.CompletedAt, cur.CanceledAt)
		if err := holdActiveState(ctx, q, org.ID, state.ID); err != nil {
			return err
		}
		mp := dbq.MoveIssueParams{
			OrgID: org.ID, ID: id, TeamID: target.ID, Number: number, StateID: state.ID, CycleID: newCycle,
			StartedAt: started, CompletedAt: completed, CanceledAt: canceled, SortOrder: rank,
		}
		if triage != nil {
			mp.TriageAssignee, mp.TriageProject, mp.TriagePriority = triage.assignee, triage.project, triage.priority
		}
		updated, err := q.MoveIssue(ctx, mp)
		if err != nil {
			return fmt.Errorf("move issue: %w", err)
		}
		for _, l := range labelsRemoved {
			if err := q.DeleteIssueLabel(ctx, dbq.DeleteIssueLabelParams{OrgID: org.ID, IssueID: id, LabelID: l}); err != nil {
				return fmt.Errorf("remove label: %w", err)
			}
		}
		for _, l := range labelsAdded {
			if err := q.InsertIssueLabel(ctx, dbq.InsertIssueLabelParams{OrgID: org.ID, IssueID: id, LabelID: l}); err != nil {
				return fmt.Errorf("add label: %w", err)
			}
		}
		if triage != nil {
			for _, l := range triage.addLabels {
				if err := q.InsertIssueLabel(ctx, dbq.InsertIssueLabelParams{OrgID: org.ID, IssueID: id, LabelID: l}); err != nil {
					return fmt.Errorf("triage add label: %w", err)
				}
			}
		}
		gone, err := q.DeleteSubscriptionsWithoutTeamAccess(ctx, dbq.DeleteSubscriptionsWithoutTeamAccessParams{OrgID: org.ID, IssueID: id, TeamID: target.ID})
		if err != nil {
			return fmt.Errorf("drop subscriptions: %w", err)
		}
		res.Dropped.Subscribers = len(gone)
		if err := q.InsertStateChange(ctx, dbq.InsertStateChangeParams{
			OrgID: org.ID, IssueID: id, FromStateID: &fromState.ID, ToStateID: state.ID, ActorID: &p.UserID, Source: "api",
		}); err != nil {
			return fmt.Errorf("insert state change: %w", err)
		}

		// Activity (#31).
		rows := []activityRow{{ActTeam,
			teamSnap{ID: from.ID, Key: from.Key, Name: from.Name, Identifier: res.FromIdentifier},
			teamSnap{ID: target.ID, Key: target.Key, Name: target.Name, Identifier: Identifier(target.Key, number)}}}
		if cur.CycleID != nil && (newCycle == nil || *newCycle != *cur.CycleID) {
			fromSnap, err := snapCycle(ctx, q, org.ID, cur.CycleID)
			if err != nil {
				return err
			}
			rows = append(rows, activityRow{ActCycle, fromSnap, nil})
		}
		if newCycle != nil && (cur.CycleID == nil || *newCycle != *cur.CycleID) {
			toSnap, err := snapCycle(ctx, q, org.ID, newCycle)
			if err != nil {
				return err
			}
			rows = append(rows, activityRow{ActCycle, nil, toSnap})
		}
		for _, l := range []struct {
			kind string
			ids  []uuid.UUID
		}{{ActLabelRemoved, labelsRemoved}, {ActLabelAdded, labelsAdded}} {
			snaps, err := labelSnaps(ctx, q, org.ID, l.ids)
			if err != nil {
				return err
			}
			for _, sn := range snaps {
				if l.kind == ActLabelAdded {
					rows = append(rows, activityRow{kind: l.kind, to: sn})
				} else {
					rows = append(rows, activityRow{kind: l.kind, from: sn})
				}
			}
		}
		// LAUN-389: the delegate must see the new team (T104 #2, #13).
		if cur.DelegateID != nil && updated.DelegateID == nil {
			from, err := snapUser(ctx, q, cur.DelegateID)
			if err != nil {
				return err
			}
			rows = append(rows, activityRow{ActDelegate, from, nil})
		}
		if err := insertActivity(ctx, q, org.ID, id, &p.UserID, "api", rows...); err != nil {
			return err
		}
		if triage != nil && len(triage.changes()) > 0 {
			if err := triage.writeActivity(ctx, q, org.ID, id); err != nil {
				return err
			}
		}

		// Events (#28): one per team, ids and the identifier only, the LAST
		// statements. A viewer of one team never reads the other team's id.
		res.Moved = true
		for _, e := range []struct {
			team      uuid.UUID
			ident     string
			direction string
		}{
			{from.ID, res.FromIdentifier, "out"},
			{target.ID, Identifier(target.Key, number), "in"},
		} {
			payload := map[string]any{"id": id, "identifier": e.ident, "teamId": e.team, "version": updated.Version, "direction": e.direction}
			if e.direction == "in" && triage != nil {
				triage.eventFields(payload) // ids only (LAUN-390)
			}
			if _, err := events.Emit(ctx, q, org.ID, events.Event{
				Type: events.IssueMoved, EntityType: "issue", EntityID: id, ActorID: &p.UserID,
				Payload: payload,
			}, events.ScopeTeams(e.team)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return MoveResult{}, err
	}
	res.Issue, err = s.getIssueByID(ctx, org, p, id, Includes{})
	if err != nil {
		return MoveResult{}, err
	}
	return res, nil
}

// teamSnap is the stored snapshot of a team in a "team" activity row.
type teamSnap struct {
	ID         uuid.UUID `json:"id"`
	Key        string    `json:"key"`
	Name       string    `json:"name"`
	Identifier string    `json:"identifier"`
}

// mapMoveState picks the target team's state (decisions-T93 #17).
func mapMoveState(ctx context.Context, q *dbq.Queries, org *auth.Org, target dbq.Team, from dbq.WorkflowState, override *dbq.WorkflowState) (dbq.WorkflowState, error) {
	if override != nil {
		return *override, nil
	}
	st, err := q.FindStateByNameAndType(ctx, dbq.FindStateByNameAndTypeParams{OrgID: org.ID, TeamID: target.ID, Type: from.Type, Name: from.Name})
	if err == nil {
		return st, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return st, fmt.Errorf("map state: %w", err)
	}
	st, err = q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: org.ID, TeamID: target.ID, Type: from.Type})
	if err == nil {
		return st, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return st, fmt.Errorf("map state: %w", err)
	}
	if target.DefaultStateID != nil {
		st, err = q.GetStateByIDSystem(ctx, dbq.GetStateByIDSystemParams{OrgID: org.ID, ID: *target.DefaultStateID})
		if err == nil && st.ArchivedAt == nil {
			return st, nil
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return st, fmt.Errorf("map state: %w", err)
		}
	}
	st, err = q.FirstStateOfType(ctx, dbq.FirstStateOfTypeParams{OrgID: org.ID, TeamID: target.ID, Type: "backlog"})
	if err != nil {
		return st, invalidRef(err, "team %s has no state to move the issue to", target.Key)
	}
	return st, nil
}

// mapMoveLabels decides the issue's labels in the target team (decisions-T93
// #18). It returns the label ids to add and to remove, and fills dropped.
func mapMoveLabels(ctx context.Context, q *dbq.Queries, orgID, targetID uuid.UUID, cur []dbq.ListIssueLabelTeamsRow,
	explicit bool, want []uuid.UUID, dropped *MoveDropped) (added, removed []uuid.UUID, err error) {
	have := make(map[uuid.UUID]bool, len(cur))
	for _, l := range cur {
		have[l.ID] = true
	}
	if explicit {
		wantSet := make(map[uuid.UUID]bool, len(want))
		for _, w := range want {
			wantSet[w] = true
			if !have[w] {
				added = append(added, w)
			}
		}
		for _, l := range cur {
			if !wantSet[l.ID] {
				removed = append(removed, l.ID)
			}
		}
		return added, removed, nil
	}
	var foreign []dbq.ListIssueLabelTeamsRow // labels of another team
	names := []string{}
	for _, l := range cur {
		if l.TeamID != nil && *l.TeamID != targetID {
			foreign = append(foreign, l)
			names = append(names, strings.ToLower(l.Name))
		}
	}
	if len(foreign) == 0 {
		return nil, nil, nil
	}
	found, err := q.FindLabels(ctx, dbq.FindLabelsParams{OrgID: orgID, TeamID: &targetID, Ids: []uuid.UUID{}, Names: names})
	if err != nil {
		return nil, nil, fmt.Errorf("find labels: %w", err)
	}
	byName := map[string]uuid.UUID{}
	for _, l := range found {
		// The target's own label wins over an org label of the same name (T21 #4).
		if k := strings.ToLower(l.Name); l.TeamID != nil || byName[k] == uuid.Nil {
			byName[k] = l.ID
		}
	}
	for _, l := range foreign {
		removed = append(removed, l.ID)
		if id, ok := byName[strings.ToLower(l.Name)]; ok {
			if !have[id] && !slices.Contains(added, id) {
				added = append(added, id)
			}
			continue
		}
		dropped.Labels = append(dropped.Labels, MoveDroppedLabel{ID: l.ID, Name: l.Name})
	}
	return added, removed, nil
}

// MoveIssues bulk move

// BulkMoveInput is the POST /issues/bulk-move body.
type BulkMoveInput struct {
	Issues []string `json:"issues"` // identifiers or ids, 1 to MaxBatchIssues
	Team   string   `json:"team"`
}

// Bulk move statuses.
const (
	BatchMoved     = "moved"
	BatchUnchanged = "unchanged"
)

// BulkMoveItem is the answer for one issue of a bulk move, in request order.
type BulkMoveItem struct {
	Ref    string      `json:"ref"`
	Status string      `json:"status"` // moved | unchanged | failed
	Result *MoveResult `json:"result,omitempty"`
	Error  string      `json:"error,omitempty"`
	Code   string      `json:"code,omitempty"`
}

// BulkMoveResult is the answer of a bulk move.
type BulkMoveResult struct {
	Items []BulkMoveItem `json:"items"`
}

// BulkMoveIssues moves several issues to one team. Each goes through
// MoveIssue in its own transaction: one failure leaves the others alone. A
// malformed request is refused whole, and so is an unknown target team.
func (s *Service) BulkMoveIssues(ctx context.Context, org *auth.Org, p *auth.Principal, in BulkMoveInput) (BulkMoveResult, error) {
	if len(in.Issues) == 0 {
		return BulkMoveResult{}, httpx.Invalid("issues must name at least one issue")
	}
	if len(in.Issues) > MaxBatchIssues {
		return BulkMoveResult{}, httpx.Invalid("issues holds at most %d issues", MaxBatchIssues)
	}
	for _, ref := range in.Issues {
		if ref == "" {
			return BulkMoveResult{}, httpx.Invalid("issues must not hold an empty reference")
		}
	}
	if strings.TrimSpace(in.Team) == "" {
		return BulkMoveResult{}, httpx.Invalid("team is required")
	}
	if _, err := resolveTeam(ctx, s.q, org, in.Team); err != nil {
		return BulkMoveResult{}, invalidRef(err, "unknown team %q", in.Team)
	}
	out := BulkMoveResult{Items: make([]BulkMoveItem, 0, len(in.Issues))}
	for _, ref := range in.Issues {
		if err := ctx.Err(); err != nil {
			return BulkMoveResult{}, err
		}
		res, err := s.MoveIssue(ctx, org, p, ref, MoveIssueInput{Team: in.Team})
		var apiErr *httpx.Error
		switch {
		case err == nil:
			status := BatchMoved
			if !res.Moved {
				status = BatchUnchanged
			}
			r := res
			out.Items = append(out.Items, BulkMoveItem{Ref: ref, Status: status, Result: &r})
		case errors.As(err, &apiErr):
			out.Items = append(out.Items, BulkMoveItem{Ref: ref, Status: BatchFailed, Error: apiErr.Msg, Code: string(apiErr.Code)})
		default:
			if ctx.Err() != nil {
				return BulkMoveResult{}, ctx.Err()
			}
			slog.ErrorContext(ctx, "bulk move: issue failed", "err", err)
			out.Items = append(out.Items, BulkMoveItem{Ref: ref, Status: BatchFailed, Error: "internal error", Code: string(httpx.CodeInternal)})
		}
	}
	return out, nil
}
