package tracker

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Emoji reactions (LAUN-260, decisions-T48-reactions.md) on an issue, a comment
// (of an issue or a document) and a project update. A member adds or removes
// their own reaction; a repeat of either is a no-op that writes no event.

// maxReactionEmoji is the most distinct emoji one target holds.
const maxReactionEmoji = 20

// ReactionGroup is the reactions of one emoji on one target: who reacted,
// oldest first. Count is len(Users).
type ReactionGroup struct {
	Emoji string    `json:"emoji"`
	Count int       `json:"count"`
	Users []UserRef `json:"users"`
}

// normalizeReactionEmoji is the T41 emoji rule (normalizeProjectEmoji) for a
// value that must be present.
func normalizeReactionEmoji(v string) (string, error) {
	e, err := normalizeProjectEmoji(v)
	if err != nil {
		return "", err
	}
	if e == nil {
		return "", httpx.Invalid("emoji is required")
	}
	return canonicalReactionEmoji(*e), nil
}

// canonicalReactionEmoji is the ONE form a reaction is stored in (decisions-T48
// #4): the emoji with every variation selector (U+FE0E text, U+FE0F emoji)
// removed, so "\u2764", "\u2764\uFE0F" and "\u2764\uFE0E" are the same reaction and
// use one place of the cap. The web adds U+FE0F back to show it as an emoji.
// It runs after the T41 check, which is unchanged.
func canonicalReactionEmoji(v string) string {
	return strings.Map(func(r rune) rune {
		if r == 0xFE0E || r == 0xFE0F {
			return -1
		}
		return r
	}, v)
}

// reactionSet is the reactions of many targets, read in one query.
type reactionSet struct {
	issue, comment, update map[uuid.UUID][]ReactionGroup
}

func (r reactionSet) forIssue(id uuid.UUID) []ReactionGroup   { return nonNilGroups(r.issue[id]) }
func (r reactionSet) forComment(id uuid.UUID) []ReactionGroup { return nonNilGroups(r.comment[id]) }
func (r reactionSet) forUpdate(id uuid.UUID) []ReactionGroup  { return nonNilGroups(r.update[id]) }

func nonNilGroups(g []ReactionGroup) []ReactionGroup {
	if g == nil {
		return []ReactionGroup{}
	}
	return g
}

// loadReactions reads the reactions of targets the caller already read with
// its own scope.
func loadReactions(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, issueIDs, commentIDs, updateIDs []uuid.UUID) (reactionSet, error) {
	out := reactionSet{issue: map[uuid.UUID][]ReactionGroup{}, comment: map[uuid.UUID][]ReactionGroup{}, update: map[uuid.UUID][]ReactionGroup{}}
	if len(issueIDs)+len(commentIDs)+len(updateIDs) == 0 {
		return out, nil
	}
	nz := func(v []uuid.UUID) []uuid.UUID {
		if v == nil {
			return []uuid.UUID{}
		}
		return v
	}
	rows, err := q.ListReactionRows(ctx, dbq.ListReactionRowsParams{
		OrgID: orgID, IssueIds: nz(issueIDs), CommentIds: nz(commentIDs), ProjectUpdateIds: nz(updateIDs)})
	if err != nil {
		return out, fmt.Errorf("list reactions: %w", err)
	}
	add := func(m map[uuid.UUID][]ReactionGroup, target uuid.UUID, emoji string, u UserRef) {
		groups := m[target]
		for i := range groups {
			if groups[i].Emoji == emoji {
				groups[i].Users = append(groups[i].Users, u)
				groups[i].Count++
				return
			}
		}
		m[target] = append(groups, ReactionGroup{Emoji: emoji, Count: 1, Users: []UserRef{u}})
	}
	for _, r := range rows {
		u := UserRef{ID: r.UserID, Username: r.Username, Name: r.Name}
		switch {
		case r.IssueID != nil:
			add(out.issue, *r.IssueID, r.Emoji, u)
		case r.CommentID != nil:
			add(out.comment, *r.CommentID, r.Emoji, u)
		case r.ProjectUpdateID != nil:
			add(out.update, *r.ProjectUpdateID, r.Emoji, u)
		}
	}
	return out, nil
}

// reactionTarget is the one row a reaction is on, resolved with the caller's
// team access, and the scope of its event.
type reactionTarget struct {
	kind               string // issue | comment | project_update
	issueID, commentID *uuid.UUID
	updateID           *uuid.UUID
	scope              events.Scope
}

func (t reactionTarget) id() uuid.UUID {
	switch {
	case t.issueID != nil:
		return *t.issueID
	case t.commentID != nil:
		return *t.commentID
	}
	return *t.updateID
}

// react adds or removes the caller's reaction. resolve finds the target inside
// the transaction with the caller's access: a hidden or other-org target is
// the 404 of a missing one. The event is the last statement of the transaction
// and holds ids and the emoji only.
func (s *Service) react(ctx context.Context, org *auth.Org, p *auth.Principal, add bool, emoji string,
	resolve func(q *dbq.Queries) (reactionTarget, error)) ([]ReactionGroup, error) {
	emoji, err := normalizeReactionEmoji(emoji)
	if err != nil {
		return nil, err
	}
	var target reactionTarget
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if target, err = resolve(q); err != nil {
			return err
		}
		var rid uuid.UUID
		typ := events.ReactionRemoved
		if add {
			typ = events.ReactionAdded
			// One writer at a time per target, so the cap below holds under
			// concurrency (two adds of new emoji at 19 cannot both pass). The
			// lock ends with the transaction.
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "reaction:"+target.id().String()); err != nil {
				return fmt.Errorf("lock reaction target: %w", err)
			}
			rid, err = q.InsertReaction(ctx, dbq.InsertReactionParams{OrgID: org.ID, UserID: p.UserID, Emoji: emoji,
				IssueID: target.issueID, CommentID: target.commentID, ProjectUpdateID: target.updateID})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // already reacted: nothing changed, no event
			}
			if err != nil {
				return fmt.Errorf("insert reaction: %w", err)
			}
			// The cap counts after the insert, so a repeat of an emoji that
			// is already there never trips it; the rollback undoes the row.
			n, err := countReactionEmoji(ctx, q, org.ID, target)
			if err != nil {
				return fmt.Errorf("count reaction emoji: %w", err)
			}
			if n > maxReactionEmoji {
				return httpx.Invalid("a target holds at most %d different emoji", maxReactionEmoji)
			}
		} else {
			rid, err = deleteReaction(ctx, q, org.ID, p.UserID, emoji, target)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // nothing to remove
			}
			if err != nil {
				return fmt.Errorf("delete reaction: %w", err)
			}
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: typ, EntityType: "reaction", EntityID: rid, ActorID: &p.UserID,
			Payload: map[string]any{"id": rid, "targetType": target.kind, "targetId": target.id(), "emoji": emoji}}, target.scope)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.targetReactions(ctx, org.ID, target)
}

func (s *Service) targetReactions(ctx context.Context, orgID uuid.UUID, t reactionTarget) ([]ReactionGroup, error) {
	var issues, comments, updates []uuid.UUID
	switch {
	case t.issueID != nil:
		issues = []uuid.UUID{*t.issueID}
	case t.commentID != nil:
		comments = []uuid.UUID{*t.commentID}
	default:
		updates = []uuid.UUID{*t.updateID}
	}
	set, err := loadReactions(ctx, s.q, orgID, issues, comments, updates)
	if err != nil {
		return nil, err
	}
	switch {
	case t.issueID != nil:
		return set.forIssue(*t.issueID), nil
	case t.commentID != nil:
		return set.forComment(*t.commentID), nil
	}
	return set.forUpdate(*t.updateID), nil
}

// ReactToIssue adds (add) or removes the caller's emoji on an issue.
func (s *Service) ReactToIssue(ctx context.Context, org *auth.Org, p *auth.Principal, add bool, issueRef, emoji string) ([]ReactionGroup, error) {
	return s.react(ctx, org, p, add, emoji, func(q *dbq.Queries) (reactionTarget, error) {
		id, err := resolveIssueID(ctx, q, org, issueRef)
		if err != nil {
			return reactionTarget{}, err
		}
		scope, err := issueEventScope(ctx, q, org.ID, id)
		return reactionTarget{kind: "issue", issueID: &id, scope: scope}, err
	})
}

// ReactToComment adds or removes the caller's emoji on a comment of an issue
// or of a document.
func (s *Service) ReactToComment(ctx context.Context, org *auth.Org, p *auth.Principal, add bool, commentID uuid.UUID, emoji string) ([]ReactionGroup, error) {
	scopeAll, scopeIDs := org.Access.Args()
	return s.react(ctx, org, p, add, emoji, func(q *dbq.Queries) (reactionTarget, error) {
		c, err := q.GetComment(ctx, dbq.GetCommentParams{OrgID: org.ID, ID: commentID, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return reactionTarget{}, notFound(err, "comment")
		}
		scope, err := commentEventScope(ctx, q, org.ID, c.IssueID, c.DocumentID)
		return reactionTarget{kind: "comment", commentID: &commentID, scope: scope}, err
	})
}

// ReactToProjectUpdate adds or removes the caller's emoji on a project update.
func (s *Service) ReactToProjectUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, add bool, projectID, updateID uuid.UUID, emoji string) ([]ReactionGroup, error) {
	scopeAll, scopeIDs := org.Access.Args()
	return s.react(ctx, org, p, add, emoji, func(q *dbq.Queries) (reactionTarget, error) {
		// The project first, as the other update routes: a hidden project is
		// the 404 of an unknown one.
		if _, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return reactionTarget{}, notFound(err, "project")
		}
		if _, err := q.ProjectUpdateInProject(ctx, dbq.ProjectUpdateInProjectParams{OrgID: org.ID, ProjectID: projectID, ID: updateID}); err != nil {
			return reactionTarget{}, notFound(err, "project update")
		}
		scope, err := projectEventScope(ctx, q, org.ID, projectID)
		return reactionTarget{kind: "project_update", updateID: &updateID, scope: scope}, err
	})
}

// countReactionEmoji and deleteReaction use one query per target kind, so the
// target's partial unique index serves each.
func countReactionEmoji(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, t reactionTarget) (int32, error) {
	switch {
	case t.issueID != nil:
		return q.CountIssueReactionEmoji(ctx, dbq.CountIssueReactionEmojiParams{OrgID: orgID, TargetID: t.issueID})
	case t.commentID != nil:
		return q.CountCommentReactionEmoji(ctx, dbq.CountCommentReactionEmojiParams{OrgID: orgID, TargetID: t.commentID})
	}
	return q.CountProjectUpdateReactionEmoji(ctx, dbq.CountProjectUpdateReactionEmojiParams{OrgID: orgID, TargetID: t.updateID})
}

func deleteReaction(ctx context.Context, q *dbq.Queries, orgID, userID uuid.UUID, emoji string, t reactionTarget) (uuid.UUID, error) {
	switch {
	case t.issueID != nil:
		return q.DeleteIssueReaction(ctx, dbq.DeleteIssueReactionParams{OrgID: orgID, TargetID: t.issueID, UserID: userID, Emoji: emoji})
	case t.commentID != nil:
		return q.DeleteCommentReaction(ctx, dbq.DeleteCommentReactionParams{OrgID: orgID, TargetID: t.commentID, UserID: userID, Emoji: emoji})
	}
	return q.DeleteProjectUpdateReaction(ctx, dbq.DeleteProjectUpdateReactionParams{OrgID: orgID, TargetID: t.updateID, UserID: userID, Emoji: emoji})
}
