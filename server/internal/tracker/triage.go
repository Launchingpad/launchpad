package tracker

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"slices"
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

// The Triage inbox (LAUN-281, decisions-T94-triage-inbox.md): accept, decline
// and mark as duplicate move an issue out of a Triage state in one
// transaction; the triage snooze is a member's private "hide for now".

// Triage actions.
const (
	TriageAccept    = "accept"
	TriageDecline   = "decline"
	TriageDuplicate = "duplicate"
)

const (
	// maxTriageSnoozes is the most triage snoozes one member holds per org.
	maxTriageSnoozes = 500
	// maxSnoozeAhead is the furthest `until` may be (decisions-T94 #13).
	maxSnoozeAhead = 366 * 24 * time.Hour
)

// TriageInput is the POST /issues/{issue}/triage body.
type TriageInput struct {
	Action      string `json:"action"`      // accept | decline | duplicate
	Comment     string `json:"comment"`     // optional; posted as a comment before the move
	DuplicateOf string `json:"duplicateOf"` // duplicate only: identifier or id of the original
	Version     *int32 `json:"version"`     // optional compare-and-swap
	// CarryOver (duplicate only): comments, attachments, relations and/or followers
	// to COPY to the original (decisions-T121 #1).
	CarryOver []string `json:"carryOver"`
}

// pickAcceptState is the team's default state, or (when it is missing, closed
// to us or itself a Triage state) the first backlog, else the first unstarted
// state by position (decisions-T94 #3). states is the team's active states by
// position.
func pickAcceptState(defaultID *uuid.UUID, states []dbq.WorkflowState) (dbq.WorkflowState, bool) {
	if defaultID != nil {
		for _, st := range states {
			if st.ID == *defaultID && st.Type != "triage" {
				return st, true
			}
		}
	}
	for _, kind := range []string{"backlog", "unstarted"} {
		for _, st := range states {
			if st.Type == kind {
				return st, true
			}
		}
	}
	return dbq.WorkflowState{}, false
}

// pickCanceledState is the active canceled-kind state named name (any case),
// else the first canceled-kind state by position that is not named avoid
// (decisions-T94 #4, #6). A decline passes "Duplicate" as avoid, so it never
// lands in the Duplicate state by position.
func pickCanceledState(name, avoid string, states []dbq.WorkflowState) (dbq.WorkflowState, bool) {
	var first *dbq.WorkflowState
	for i, st := range states {
		if st.Type != "canceled" {
			continue
		}
		if strings.EqualFold(st.Name, name) {
			return st, true
		}
		if first == nil && (avoid == "" || !strings.EqualFold(st.Name, avoid)) {
			first = &states[i]
		}
	}
	if first == nil {
		return dbq.WorkflowState{}, false
	}
	return *first, true
}

// TriageIssue is POST /issues/{issue}/triage. See decisions-T94 #1 to #11.
func (s *Service) TriageIssue(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, in TriageInput) (Issue, error) {
	switch in.Action {
	case TriageAccept, TriageDecline, TriageDuplicate:
	case TriageUndo:
		if in.DuplicateOf != "" || in.Comment != "" || len(in.CarryOver) > 0 {
			return Issue{}, httpx.Invalid("undo takes no comment, duplicateOf or carryOver")
		}
		return s.undoTriage(ctx, org, p, ref, in.Version)
	default:
		return Issue{}, httpx.Invalid("action must be accept, decline, duplicate or undo")
	}
	carry, err := validateCarryOver(in.Action, in.CarryOver)
	if err != nil {
		return Issue{}, err
	}
	if in.Action == TriageDuplicate && in.DuplicateOf == "" {
		return Issue{}, httpx.Invalid("duplicateOf is required for the duplicate action")
	}
	if in.Action != TriageDuplicate && in.DuplicateOf != "" {
		return Issue{}, httpx.Invalid("duplicateOf is only for the duplicate action")
	}
	comment := ""
	if strings.TrimSpace(in.Comment) != "" {
		var err error
		if comment, err = validateBody(in.Comment); err != nil {
			return Issue{}, httpx.Invalid("comment must be 1-100000 characters")
		}
	}
	var id uuid.UUID
	// File objects are copied BEFORE the transaction (decisions-T121 #4); they are removed when the decision fails.
	var files map[uuid.UUID]copiedFile
	if slices.Contains(carry, CarryAttachments) {
		var perr error
		if files, perr = s.precopyFiles(ctx, org, ref); perr != nil {
			if len(files) > 0 {
				s.removeCopies(ctx, files)
			}
			return Issue{}, perr
		}
	}
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if id, err = resolveIssueID(ctx, q, org, ref); err != nil {
			return err
		}
		var teamID uuid.UUID
		if err := tx.QueryRow(ctx, `/* scope: resolved */ SELECT team_id FROM issues WHERE org_id = $1 AND id = $2`, org.ID, id).Scan(&teamID); err != nil {
			return notFound(err, "issue")
		}
		// Lock order (decisions-T94 #8, T14 #10): the team rank lock, then the
		// issue row. The move below puts the issue on top of its new column.
		// The original is resolved before any lock (a read): a hidden original and a
		// made-up one answer alike (the body-reference rule, T20 #10).
		var target uuid.UUID
		if in.Action == TriageDuplicate {
			target, err = resolveIssueID(ctx, q, org, in.DuplicateOf)
			if err != nil {
				return asInvalid(err, "unknown issue %q", in.DuplicateOf)
			}
			if target == id {
				return httpx.Invalid("an issue cannot be a duplicate of itself")
			}
		}
		if err := rankLock(ctx, tx, teamID); err != nil {
			return err
		}
		// Both rows are locked in id order, so A -> B and B -> A cannot deadlock each other and
		// the chain checks below read rows nobody else can change (decisions-T94 #6, #8).
		var cur dbq.Issue
		order := []uuid.UUID{id}
		if in.Action == TriageDuplicate {
			order = append(order, target)
			if bytes.Compare(target[:], id[:]) < 0 {
				order[0], order[1] = target, id
			}
		}
		for _, lid := range order {
			row, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: org.ID, ID: lid})
			if err != nil {
				if lid == id {
					return notFound(err, "issue")
				}
				return asInvalid(notFound(err, "issue"), "unknown issue %q", in.DuplicateOf)
			}
			if lid == id {
				cur = row
			}
		}
		if cur.ArchivedAt != nil {
			return conflict("the issue is archived: restore it first")
		}
		if in.Version != nil && *in.Version != cur.Version {
			return httpx.Errorf(http.StatusConflict, httpx.CodeVersionConflict,
				"issue is at version %d, not %d; re-read it and retry", cur.Version, *in.Version)
		}
		if in.Action == TriageDuplicate {
			tinfo, err := q.GetIssueTriageInfo(ctx, dbq.GetIssueTriageInfoParams{OrgID: org.ID, IssueID: target})
			if err != nil {
				return asInvalid(notFound(err, "issue"), "unknown issue %q", in.DuplicateOf)
			}
			if tinfo.ArchivedAt != nil {
				return httpx.Invalid("duplicateOf is archived")
			}
			dup, err := q.IssueIsMarkedDuplicate(ctx, dbq.IssueIsMarkedDuplicateParams{OrgID: org.ID, IssueID: target})
			if err != nil {
				return fmt.Errorf("target duplicate check: %w", err)
			}
			if dup {
				return httpx.Invalid("duplicateOf is itself marked as a duplicate: name the original")
			}
			// Duplicates of this issue are re-pointed to the new original below (decisions-T121 #8).
		}
		info, err := q.GetIssueTriageInfo(ctx, dbq.GetIssueTriageInfoParams{OrgID: org.ID, IssueID: id})
		if err != nil {
			return notFound(err, "issue")
		}
		if info.StateType != "triage" {
			return conflict("the issue is not in Triage")
		}
		team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: org.ID, ID: teamID})
		if err != nil {
			return fmt.Errorf("issue team: %w", err)
		}
		states, err := q.ListTeamStates(ctx, dbq.ListTeamStatesParams{OrgID: org.ID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("list team states: %w", err)
		}
		var dest dbq.WorkflowState
		var ok bool
		var of *uuid.UUID
		from := triageFrom{StateID: cur.StateID}
		switch in.Action {
		case TriageAccept:
			if dest, ok = pickAcceptState(team.DefaultStateID, states); !ok {
				return conflict("the team has no state to accept the issue into")
			}
		case TriageDecline:
			if dest, ok = pickCanceledState("Canceled", "Duplicate", states); !ok {
				return conflict("the team has no canceled state")
			}
		case TriageDuplicate:
			if dest, ok = pickCanceledState("Duplicate", "", states); !ok {
				return conflict("the team has no canceled state")
			}
			for _, pair := range [][2]uuid.UUID{{id, target}, {target, id}} {
				found, err := q.RelationExists(ctx, dbq.RelationExistsParams{OrgID: org.ID, IssueID: pair[0], RelatedIssueID: pair[1], Type: "duplicate_of"})
				if err != nil {
					return fmt.Errorf("relation exists: %w", err)
				}
				if found {
					return conflict("a duplicate relation between these issues already exists")
				}
			}
			if from.Repointed, err = s.repointDuplicates(ctx, q, org, p, id, target); err != nil {
				return err
			}
			row, err := q.InsertRelation(ctx, dbq.InsertRelationParams{OrgID: org.ID, Type: "duplicate_of", IssueID: id, RelatedIssueID: target, CreatedBy: &p.UserID})
			if err != nil {
				if database.IsPgCode(err, database.CodeUniqueViolation) {
					return conflict("a duplicate relation between these issues already exists")
				}
				return fmt.Errorf("insert relation: %w", err)
			}
			scope, err := relationEventScope(ctx, q, org.ID, id, target)
			if err != nil {
				return err
			}
			if _, err = events.Emit(ctx, q, org.ID, events.Event{
				Type: events.RelationCreated, EntityType: "relation", EntityID: row.ID, ActorID: &p.UserID,
				Payload: map[string]any{"id": row.ID, "type": "duplicate_of", "issueId": id, "relatedIssueId": target},
			}, scope); err != nil {
				return err
			}
			from.RelationID = &row.ID
			if len(carry) > 0 {
				if err := s.carryOver(ctx, tx, org, p, id, target, carry, files); err != nil {
					return err
				}
				from.Carried = carry
			}
			of = &target
		}
		if comment != "" {
			c, err := q.InsertComment(ctx, dbq.InsertCommentParams{OrgID: org.ID, IssueID: &id, AuthorID: &p.UserID, Body: comment})
			if err != nil {
				return fmt.Errorf("insert comment: %w", err)
			}
			scope, err := commentEventScope(ctx, q, org.ID, c.IssueID, c.DocumentID)
			if err != nil {
				return err
			}
			if _, err = events.Emit(ctx, q, org.ID, events.Event{
				Type: events.CommentCreated, EntityType: "comment", EntityID: c.ID, ActorID: &p.UserID,
				Payload: commentPayload(c.ID, c.IssueID, c.DocumentID),
			}, scope); err != nil {
				return err
			}
		}
		snap, err := snapIssue(ctx, s, q, org.ID, of)
		if err != nil {
			return err
		}
		to := map[string]any{"action": map[string]string{TriageAccept: "accepted", TriageDecline: "declined", TriageDuplicate: "duplicate"}[in.Action]}
		if snap != nil {
			to["of"] = snap
		}
		if err := insertActivity(ctx, q, org.ID, id, &p.UserID, "api", activityRow{kind: ActTriage, from: from, to: to}); err != nil {
			return err
		}
		// The move is the last statement: its issue.updated event is the last
		// event of the transaction.
		_, _, err = s.updateIssueTx(ctx, tx, org, p, id.String(), UpdateIssueInput{
			State: httpx.Opt[string]{Set: true, V: dest.ID.String()},
		}, placement{})
		return err
	})
	if err != nil {
		// The rows rolled back; so the copied objects must go too (best effort).
		if len(files) > 0 {
			s.removeCopies(ctx, files)
		}
		return Issue{}, err
	}
	return s.getIssueByID(ctx, org, p, id, Includes{})
}

// TriageSnooze is a member's private snooze of one Triage issue.
type TriageSnooze struct {
	SnoozedAt     time.Time  `json:"snoozedAt"`
	Until         *time.Time `json:"until"`
	UntilActivity bool       `json:"untilActivity"`
}

// TriageSnoozeInput is the PUT /issues/{issue}/triage/snooze body.
type TriageSnoozeInput struct {
	Until         *time.Time `json:"until"`
	UntilActivity bool       `json:"untilActivity"`
}

// SnoozeTriageIssue sets (replaces) the caller's snooze of an issue in a Triage
// state. It writes no event; the route refuses agents (decisions-T94 #12, #13).
func (s *Service) SnoozeTriageIssue(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, in TriageSnoozeInput) (TriageSnooze, error) {
	now := s.now()
	if in.Until == nil && !in.UntilActivity {
		return TriageSnooze{}, httpx.Invalid("set until, untilActivity or both")
	}
	if in.Until != nil {
		if !in.Until.After(now) {
			return TriageSnooze{}, httpx.Invalid("until must be in the future")
		}
		if in.Until.After(now.Add(maxSnoozeAhead)) {
			return TriageSnooze{}, httpx.Invalid("until must be at most 366 days ahead")
		}
	}
	var out TriageSnooze
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		id, err := resolveIssueID(ctx, q, org, ref)
		if err != nil {
			return err
		}
		info, err := q.GetIssueTriageInfo(ctx, dbq.GetIssueTriageInfoParams{OrgID: org.ID, IssueID: id})
		if err != nil {
			return notFound(err, "issue")
		}
		if info.StateType != "triage" {
			return conflict("the issue is not in Triage")
		}
		// One writer per member, so the cap holds under concurrency.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "triage-snooze:"+p.UserID.String()); err != nil {
			return fmt.Errorf("lock triage snoozes: %w", err)
		}
		has, err := q.HasTriageSnooze(ctx, dbq.HasTriageSnoozeParams{OrgID: org.ID, UserID: p.UserID, IssueID: id})
		if err != nil {
			return fmt.Errorf("has triage snooze: %w", err)
		}
		if !has {
			n, err := q.CountTriageSnoozes(ctx, dbq.CountTriageSnoozesParams{OrgID: org.ID, UserID: p.UserID})
			if err != nil {
				return fmt.Errorf("count triage snoozes: %w", err)
			}
			if n >= maxTriageSnoozes {
				return httpx.Invalid("you can snooze at most %d issues", maxTriageSnoozes)
			}
		}
		row, err := q.UpsertTriageSnooze(ctx, dbq.UpsertTriageSnoozeParams{
			OrgID: org.ID, UserID: p.UserID, IssueID: id, Until: in.Until, UntilActivity: in.UntilActivity})
		if err != nil {
			return fmt.Errorf("upsert triage snooze: %w", err)
		}
		out = TriageSnooze{SnoozedAt: row.SnoozedAt, Until: row.Until, UntilActivity: row.UntilActivity}
		return nil
	})
	return out, err
}

// UnsnoozeTriageIssue removes the caller's snooze of an issue; none is no error.
func (s *Service) UnsnoozeTriageIssue(ctx context.Context, org *auth.Org, p *auth.Principal, ref string) error {
	id, err := resolveIssueID(ctx, s.q, org, ref)
	if err != nil {
		return err
	}
	if err := s.q.DeleteTriageSnooze(ctx, dbq.DeleteTriageSnoozeParams{OrgID: org.ID, UserID: p.UserID, IssueID: id}); err != nil {
		return fmt.Errorf("delete triage snooze: %w", err)
	}
	return nil
}

// triageSnoozeActive is the condition "the caller has an active triage snooze
// on the issue aliased i" (decisions-T94 #14). Both arguments are placeholders
// already added to the query.
func triageSnoozeActive(userArg, nowArg string) string {
	return fmt.Sprintf(`/* scope: own */ EXISTS (SELECT 1 FROM triage_snoozes sn WHERE sn.org_id = i.org_id AND sn.issue_id = i.id
		AND sn.user_id = %[1]s
		AND EXISTS (SELECT 1 FROM workflow_states ws WHERE ws.org_id = i.org_id AND ws.id = i.state_id AND ws.type = 'triage')
		AND (sn.until IS NULL OR sn.until > %[2]s)
		AND (NOT sn.until_activity OR NOT (
			EXISTS (SELECT 1 FROM comments cm WHERE cm.org_id = sn.org_id AND cm.issue_id = sn.issue_id
				AND cm.created_at > sn.snoozed_at AND cm.author_id IS DISTINCT FROM sn.user_id)
			OR EXISTS (SELECT 1 FROM issue_activity ia WHERE ia.org_id = sn.org_id AND ia.issue_id = sn.issue_id
				AND ia.created_at > sn.snoozed_at AND ia.actor_id IS DISTINCT FROM sn.user_id))))`, userArg, nowArg)
}

// TriageCount is one team's open Triage issues (decisions-T94 #17).
type TriageCount struct {
	TeamID  uuid.UUID `json:"teamId"`
	Count   int       `json:"count"`   // without the caller's active snoozes
	Snoozed int       `json:"snoozed"` // the caller's active snoozes
}

// TriageCounts is GET /triage/counts: one row per visible team with an open
// Triage issue. An agent has no snoozes (snoozed is 0).
func (s *Service) TriageCounts(ctx context.Context, org *auth.Org, p *auth.Principal) ([]TriageCount, error) {
	args := []any{org.ID}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	active := "FALSE"
	if !p.IsAgent {
		u := arg(p.UserID)
		active = triageSnoozeActive(u, arg(s.now()))
	}
	sql := fmt.Sprintf(`/* scope: team */ SELECT i.team_id, count(*) FILTER (WHERE NOT %[1]s)::int, count(*) FILTER (WHERE %[1]s)::int
		FROM issues i JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
		WHERE i.org_id = $1 AND %[2]s AND i.archived_at IS NULL AND s.type = 'triage'
		GROUP BY i.team_id ORDER BY i.team_id`, active, teamScope(org, "i.team_id", arg))
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("triage counts: %w", err)
	}
	defer rows.Close()
	out := []TriageCount{}
	for rows.Next() {
		var c TriageCount
		if err := rows.Scan(&c.TeamID, &c.Count, &c.Snoozed); err != nil {
			return nil, fmt.Errorf("scan triage count: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// triageWakeKey is the sort key of a Triage list for the caller (decisions-T121
// #6): the later of updated_at and the moment the caller's own clock snooze
// ended. An issue the clock woke returns at the position of its wake time, not
// of its last edit. userArg and nowArg are placeholders already added.
func triageWakeKey(userArg, nowArg string) string {
	return fmt.Sprintf(`/* scope: own */ GREATEST(i.updated_at, COALESCE((SELECT sn.until FROM triage_snoozes sn
		WHERE sn.org_id = i.org_id AND sn.issue_id = i.id AND sn.user_id = %[1]s
		AND sn.until IS NOT NULL AND sn.until <= %[2]s), i.updated_at))`, userArg, nowArg)
}
