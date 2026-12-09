package tracker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
	"devops/internal/storage"
)

// LAUN-377 (decisions-T121-triage-follow-ups.md): the carry-over of a duplicate,
// the re-point of a duplicate chain and the undo of a triage action.

// The things a duplicate action may carry over to the original (T121 #1).
const (
	CarryComments    = "comments"
	CarryAttachments = "attachments"
	CarryRelations   = "relations"
	CarryFollowers   = "followers"
)

const (
	// maxCarryComments is the most comments one carry-over copies.
	maxCarryComments = 500
	// maxCarryFiles is the most file attachments one carry-over copies (each is
	// streamed through the server, so the cost is bounded).
	maxCarryFiles = 20
	// maxCarryBytes is the most bytes all the files of one carry-over may hold in total.
	maxCarryBytes int64 = 100 << 20
	// TriageUndo is the action that reverses the caller's own last Triage action.
	TriageUndo = "undo"
)

// triageFrom is the "from" of a triage activity row: what an undo needs. It
// holds ids and flags only.
type triageFrom struct {
	StateID    uuid.UUID   `json:"stateId"`
	RelationID *uuid.UUID  `json:"relationId,omitempty"`
	Carried    []string    `json:"carried,omitempty"`
	Repointed  []uuid.UUID `json:"repointed,omitempty"`
}

// validateCarryOver checks the carryOver list: only for a duplicate, known
// words, no repeat.
func validateCarryOver(action string, in []string) ([]string, error) {
	if len(in) == 0 {
		return nil, nil
	}
	if action != TriageDuplicate {
		return nil, httpx.Invalid("carryOver is only for the duplicate action")
	}
	out := []string{}
	for _, k := range in {
		switch k {
		case CarryComments, CarryAttachments, CarryRelations, CarryFollowers:
		default:
			return nil, httpx.Invalid("carryOver holds comments, attachments, relations or followers")
		}
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

// repointDuplicates names the new original for every issue that was marked a
// duplicate of id (decisions-T121 #8): the chain A to id to target becomes A to
// target and id to target. The caller must see every one of those issues.
// Nothing is deleted: each row keeps its id and gets another related issue.
func (s *Service) repointDuplicates(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal, id, target uuid.UUID) ([]uuid.UUID, error) {
	scopeAll, scopeIDs := org.Access.Args()
	rows, err := q.ListIssueDuplicateRelations(ctx, dbq.ListIssueDuplicateRelationsParams{
		OrgID: org.ID, IssueID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
	if err != nil {
		return nil, fmt.Errorf("list duplicates: %w", err)
	}
	for _, r := range rows {
		if !r.Visible {
			return nil, conflict("an issue marked as a duplicate of this one is in a team you cannot see: ask an admin to name its original first")
		}
		if r.IssueID == target {
			return nil, conflict("the original is already a duplicate of this issue")
		}
		for _, pair := range [][2]uuid.UUID{{r.IssueID, target}, {target, r.IssueID}} {
			found, err := q.RelationExists(ctx, dbq.RelationExistsParams{OrgID: org.ID, IssueID: pair[0], RelatedIssueID: pair[1], Type: "duplicate_of"})
			if err != nil {
				return nil, fmt.Errorf("relation exists: %w", err)
			}
			if found {
				return nil, conflict("a duplicate of this issue already has a duplicate relation with the original")
			}
		}
	}
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		old := dbq.IssueRelation{ID: r.ID, OrgID: r.OrgID, Type: r.Type, IssueID: r.IssueID, RelatedIssueID: r.RelatedIssueID}
		if err := recordRelationRemoved(ctx, s, q, org.ID, p, old); err != nil {
			return nil, err
		}
		if err := q.RepointRelation(ctx, dbq.RepointRelationParams{OrgID: org.ID, ID: r.ID, RelatedIssueID: target}); err != nil {
			return nil, fmt.Errorf("re-point relation: %w", err)
		}
		oldScope, err := relationEventScope(ctx, q, org.ID, r.IssueID, id)
		if err != nil {
			return nil, err
		}
		if _, err := events.Emit(ctx, q, org.ID, events.Event{
			Type: events.RelationDeleted, EntityType: "relation", EntityID: r.ID, ActorID: &p.UserID,
			Payload: map[string]any{"id": r.ID, "type": "duplicate_of", "issueId": r.IssueID, "relatedIssueId": id},
		}, oldScope); err != nil {
			return nil, err
		}
		newScope, err := relationEventScope(ctx, q, org.ID, r.IssueID, target)
		if err != nil {
			return nil, err
		}
		if _, err := events.Emit(ctx, q, org.ID, events.Event{
			Type: events.RelationCreated, EntityType: "relation", EntityID: r.ID, ActorID: &p.UserID,
			Payload: map[string]any{"id": r.ID, "type": "duplicate_of", "issueId": r.IssueID, "relatedIssueId": target},
		}, newScope); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
	}
	return ids, nil
}

// carryOver COPIES the chosen things from the duplicate (from) to the original
// (to), inside the caller's transaction. Nothing is moved or deleted on the
// duplicate. The file objects were copied before the transaction (files), so no
// store traffic happens here. It emits no comment or attachment event (a
// copy is not news, decisions-T121 #5): one issue.updated of the original tells
// the web to refetch.
func (s *Service) carryOver(ctx context.Context, tx pgx.Tx, org *auth.Org, p *auth.Principal, from, to uuid.UUID, kinds []string, files map[uuid.UUID]copiedFile) error {
	q := s.q.WithTx(tx)
	scopeAll, scopeIDs := org.Access.Args()
	var toTeam uuid.UUID
	if err := tx.QueryRow(ctx, `/* scope: resolved */ SELECT team_id FROM issues WHERE org_id = $1 AND id = $2`, org.ID, to).Scan(&toTeam); err != nil {
		return notFound(err, "issue")
	}
	for _, kind := range kinds {
		switch kind {
		case CarryComments:
			rows, err := q.ListIssueCommentsForCarry(ctx, dbq.ListIssueCommentsForCarryParams{OrgID: org.ID, IssueID: &from})
			if err != nil {
				return fmt.Errorf("list comments: %w", err)
			}
			if len(rows) > maxCarryComments {
				return httpx.Invalid("the issue has more than %d comments: carry over fewer things", maxCarryComments)
			}
			ids := map[uuid.UUID]uuid.UUID{}
			for _, c := range rows {
				var parent *uuid.UUID
				if c.ParentID != nil {
					if np, ok := ids[*c.ParentID]; ok {
						parent = &np
					}
				}
				nid, err := q.InsertCarriedComment(ctx, dbq.InsertCarriedCommentParams{
					OrgID: org.ID, IssueID: &to, ParentID: parent, AuthorID: c.AuthorID, Body: c.Body,
					CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt, EditedAt: c.EditedAt})
				if err != nil {
					return fmt.Errorf("copy comment: %w", err)
				}
				ids[c.ID] = nid
			}
		case CarryAttachments:
			if err := s.carryAttachments(ctx, q, org, from, to, files); err != nil {
				return err
			}
		case CarryRelations:
			rels, err := q.ListRelationsForIssue(ctx, dbq.ListRelationsForIssueParams{OrgID: org.ID, IssueID: from, AllTeams: scopeAll, TeamIds: scopeIDs})
			if err != nil {
				return fmt.Errorf("list relations: %w", err)
			}
			for _, r := range rels {
				if r.Type == "duplicate_of" {
					continue
				}
				other := otherSide(r, from)
				if other == to {
					continue
				}
				a, b := to, other // the same direction as on the duplicate
				if r.RelatedIssueID == from {
					a, b = other, to
				}
				exists := false
				for _, pair := range [][2]uuid.UUID{{a, b}, {b, a}} {
					found, err := q.RelationExists(ctx, dbq.RelationExistsParams{OrgID: org.ID, IssueID: pair[0], RelatedIssueID: pair[1], Type: r.Type})
					if err != nil {
						return fmt.Errorf("relation exists: %w", err)
					}
					exists = exists || found
				}
				if exists {
					continue
				}
				row, err := q.InsertRelation(ctx, dbq.InsertRelationParams{OrgID: org.ID, Type: r.Type, IssueID: a, RelatedIssueID: b, CreatedBy: &p.UserID})
				if err != nil {
					return fmt.Errorf("copy relation: %w", err)
				}
				scope, err := relationEventScope(ctx, q, org.ID, a, b)
				if err != nil {
					return err
				}
				if _, err := events.Emit(ctx, q, org.ID, events.Event{
					Type: events.RelationCreated, EntityType: "relation", EntityID: row.ID, ActorID: &p.UserID,
					Payload: map[string]any{"id": row.ID, "type": r.Type, "issueId": a, "relatedIssueId": b},
				}, scope); err != nil {
					return err
				}
			}
		case CarryFollowers:
			users, err := q.ListSubscribedUserIDs(ctx, dbq.ListSubscribedUserIDsParams{OrgID: org.ID, IssueID: from})
			if err != nil {
				return fmt.Errorf("list followers: %w", err)
			}
			if len(users) == 0 {
				continue
			}
			// Only a person who sees the original's team (and is an active human) follows it.
			eligible, err := q.ListNotifyEligibleUsers(ctx, dbq.ListNotifyEligibleUsersParams{OrgID: org.ID, UserIds: users, TeamID: toTeam})
			if err != nil {
				return fmt.Errorf("eligible followers: %w", err)
			}
			for _, u := range eligible {
				if err := q.InsertCarriedSubscription(ctx, dbq.InsertCarriedSubscriptionParams{OrgID: org.ID, IssueID: to, UserID: u}); err != nil {
					return fmt.Errorf("copy follower: %w", err)
				}
			}
		}
	}
	team, err := q.GetTeamByIDSystem(ctx, dbq.GetTeamByIDSystemParams{OrgID: org.ID, ID: toTeam})
	if err != nil {
		return fmt.Errorf("original team: %w", err)
	}
	var number int32
	var assignee *uuid.UUID
	if err := tx.QueryRow(ctx, `/* scope: resolved */ SELECT number, assignee_id FROM issues WHERE org_id = $1 AND id = $2`, org.ID, to).Scan(&number, &assignee); err != nil {
		return notFound(err, "issue")
	}
	_, err = events.Emit(ctx, q, org.ID, events.Event{
		Type: events.IssueUpdated, EntityType: "issue", EntityID: to, ActorID: &p.UserID,
		Payload: map[string]any{"id": to, "changes": []string{"carryOver"}, "identifier": Identifier(team.Key, number),
			"teamId": toTeam, "assigneeId": assignee},
	}, events.ScopeTeams(toTeam))
	return err
}

// copiedFile is a file object already copied to a key of its own, before the
// decision transaction starts.
type copiedFile struct {
	ID   uuid.UUID
	Key  string
	Size int64
}

// precopyFiles copies the file objects of the duplicate to NEW keys BEFORE the
// decision transaction, so the store traffic holds neither the team rank lock
// nor a database connection (decisions-T121 #4). Limits: 20 files and 100 MiB in
// total. The caller removes every returned key when the decision fails, and the
// transaction uses the copies by source attachment id. Only reads happen on
// the database here, scoped like the transaction's own reads.
func (s *Service) precopyFiles(ctx context.Context, org *auth.Org, ref string) (map[uuid.UUID]copiedFile, error) {
	from, err := resolveIssueID(ctx, s.q, org, ref)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListIssueAttachments(ctx, dbq.ListIssueAttachmentsParams{OrgID: org.ID, IssueID: from})
	if err != nil {
		return nil, fmt.Errorf("list attachments: %w", err)
	}
	var count int
	var total int64
	for _, a := range rows {
		if a.Kind != "file" || a.SizeBytes == nil {
			continue
		}
		count++
		total += *a.SizeBytes
	}
	if count > maxCarryFiles {
		return nil, httpx.Invalid("the issue has more than %d files: carry over fewer things", maxCarryFiles)
	}
	if total > maxCarryBytes {
		return nil, httpx.Invalid("the files of the issue hold more than %d MiB: carry over fewer things", maxCarryBytes>>20)
	}
	out := map[uuid.UUID]copiedFile{}
	if count == 0 {
		return out, nil
	}
	if s.store == nil {
		return nil, errAttachmentsOff
	}
	for _, a := range rows {
		if a.Kind != "file" || a.ObjectKey == nil || a.Filename == nil || a.ContentType == nil || a.SizeBytes == nil {
			continue
		}
		nid := uuid.Must(uuid.NewV7())
		key := AttachmentObjectKey(org.ID, time.Now().UTC().Year(), nid, *a.Filename)
		body, info, err := s.store.Get(ctx, *a.ObjectKey)
		if errors.Is(err, storage.ErrNotFound) {
			return out, conflict("a file of the issue is missing from the store: carry over without attachments")
		}
		if err != nil {
			return out, fmt.Errorf("read attachment object: %w", err)
		}
		size := *a.SizeBytes
		if info.Size > 0 {
			size = info.Size
		}
		out[a.ID] = copiedFile{ID: nid, Key: key, Size: size}
		putErr := s.store.Put(ctx, key, *a.ContentType, size, io.Reader(body))
		_ = body.Close()
		if putErr != nil {
			return out, fmt.Errorf("copy attachment object: %w", putErr)
		}
	}
	return out, nil
}

// removeCopies deletes pre-copied objects (best effort).
func (s *Service) removeCopies(ctx context.Context, files map[uuid.UUID]copiedFile) {
	for _, f := range files {
		_ = s.store.Delete(context.WithoutCancel(ctx), f.Key)
	}
}

// carryAttachments copies links as rows and files as rows on the keys
// precopyFiles made, so a delete on one issue never removes the other's file
// (decisions-T121 #4). A file added since the pre-copy is a 409 (retry).
func (s *Service) carryAttachments(ctx context.Context, q *dbq.Queries, org *auth.Org, from, to uuid.UUID, files map[uuid.UUID]copiedFile) error {
	rows, err := q.ListIssueAttachments(ctx, dbq.ListIssueAttachmentsParams{OrgID: org.ID, IssueID: from})
	if err != nil {
		return fmt.Errorf("list attachments: %w", err)
	}
	for _, a := range rows {
		prm := dbq.InsertAttachmentParams{OrgID: org.ID, IssueID: to, Kind: a.Kind, Title: a.Title, Subtitle: a.Subtitle,
			Url: a.Url, CreatorID: a.CreatorID}
		if a.Kind == "file" {
			if a.ObjectKey == nil || a.Filename == nil || a.ContentType == nil || a.SizeBytes == nil {
				continue
			}
			cp, ok := files[a.ID]
			if !ok {
				return conflict("a file was added to the issue while it was copied: try again")
			}
			key, size := cp.Key, cp.Size
			prm.ID, prm.ObjectKey, prm.Filename, prm.ContentType, prm.SizeBytes = &cp.ID, &key, a.Filename, a.ContentType, &size
		}
		if _, err := q.InsertAttachment(ctx, prm); err != nil {
			return fmt.Errorf("copy attachment: %w", err)
		}
	}
	return nil
}

// undoTriage reverses the caller's own last Triage action while nothing has
// touched the state since (decisions-T121 #10 to #14). It moves the issue back
// to the state it left and removes the duplicate relation the action made. An
// action that carried things over or re-pointed a chain is refused: undoing it
// would delete copies.
func (s *Service) undoTriage(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, version *int32) (Issue, error) {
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
		if err := rankLock(ctx, tx, teamID); err != nil {
			return err
		}
		cur, err := q.LockIssue(ctx, dbq.LockIssueParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "issue")
		}
		if cur.ArchivedAt != nil {
			return conflict("the issue is archived: restore it first")
		}
		if version != nil && *version != cur.Version {
			return httpx.Errorf(http.StatusConflict, httpx.CodeVersionConflict,
				"issue is at version %d, not %d; re-read it and retry", cur.Version, *version)
		}
		act, err := q.LatestTriageActivity(ctx, dbq.LatestTriageActivityParams{OrgID: org.ID, IssueID: id})
		if err != nil {
			return conflict("there is no Triage action to undo")
		}
		var to struct {
			Action string `json:"action"`
		}
		_ = json.Unmarshal(act.ToValue, &to)
		var from triageFrom
		if json.Unmarshal(act.FromValue, &from) != nil || from.StateID == uuid.Nil {
			return conflict("there is no Triage action to undo")
		}
		switch to.Action {
		case "accepted", "declined", "duplicate":
		default:
			return conflict("there is no Triage action to undo")
		}
		if act.ActorID == nil || *act.ActorID != p.UserID {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the person who triaged the issue can undo it")
		}
		sc, err := q.LatestStateChange(ctx, dbq.LatestStateChangeParams{OrgID: org.ID, IssueID: id})
		if err != nil || sc.ToStateID != cur.StateID || sc.CreatedAt.After(act.CreatedAt) {
			return conflict("the issue changed state after the Triage action: undo it by hand")
		}
		if len(from.Carried) > 0 || len(from.Repointed) > 0 {
			return conflict("the action carried things over or re-pointed duplicates: undo it by hand")
		}
		states, err := q.ListTeamStates(ctx, dbq.ListTeamStatesParams{OrgID: org.ID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("list team states: %w", err)
		}
		if !slices.ContainsFunc(states, func(st dbq.WorkflowState) bool { return st.ID == from.StateID }) {
			return conflict("the Triage state the issue came from is gone")
		}
		if to.Action == "duplicate" && from.RelationID != nil {
			scopeAll, scopeIDs := org.Access.Args()
			row, err := q.DeleteRelation(ctx, dbq.DeleteRelationParams{OrgID: org.ID, ID: *from.RelationID, IssueID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				// Gone already (removed by hand) or its other issue is hidden from the caller now.
				if exists, e2 := tx.Exec(ctx, `/* scope: resolved */ SELECT 1 FROM issue_relations WHERE org_id = $1 AND id = $2`, org.ID, *from.RelationID); e2 == nil && exists.RowsAffected() > 0 {
					return conflict("the original is no longer visible to you: undo it by hand")
				}
			case err != nil:
				return fmt.Errorf("delete relation: %w", err)
			default:
				if err := recordRelationRemoved(ctx, s, q, org.ID, p, row); err != nil {
					return err
				}
				scope, err := relationEventScope(ctx, q, org.ID, row.IssueID, row.RelatedIssueID)
				if err != nil {
					return err
				}
				if _, err := events.Emit(ctx, q, org.ID, events.Event{
					Type: events.RelationDeleted, EntityType: "relation", EntityID: row.ID, ActorID: &p.UserID,
					Payload: map[string]any{"id": row.ID, "type": row.Type, "issueId": row.IssueID, "relatedIssueId": row.RelatedIssueID},
				}, scope); err != nil {
					return err
				}
			}
		}
		if err := insertActivity(ctx, q, org.ID, id, &p.UserID, "api",
			activityRow{kind: ActTriage, to: map[string]any{"action": "undone"}}); err != nil {
			return err
		}
		_, _, err = s.updateIssueTx(ctx, tx, org, p, id.String(), UpdateIssueInput{
			State: httpx.Opt[string]{Set: true, V: from.StateID.String()},
		}, placement{})
		return err
	})
	if err != nil {
		return Issue{}, err
	}
	return s.getIssueByID(ctx, org, p, id, Includes{})
}
