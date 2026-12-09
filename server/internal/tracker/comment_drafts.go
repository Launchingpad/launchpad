package tracker

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Comment drafts (LAUN-351; docs/internal/decisions-T113-comment-drafts.md): a
// person's own unsent top-level comment on an issue, one per issue, saved on
// the server so it follows the person to another device. Private rows of one
// member of one org: no event, agents refused at the route, never read by
// anyone else. The text is never logged.

// MaxCommentDrafts is the cap per person and org. The expiry is IssueDraftTTL.
const MaxCommentDrafts = 50

// CommentDraft is one saved comment draft. Issue is the identifier.
type CommentDraft struct {
	IssueID    uuid.UUID `json:"issueId"`
	Issue      string    `json:"issue"`
	IssueTitle string    `json:"issueTitle"`
	Body       string    `json:"body"`
	CreatedAt  time.Time `json:"createdAt"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// CommentDraftList is the GET /me/comment-drafts body, newest save first.
type CommentDraftList struct {
	Items []CommentDraft `json:"items"`
}

// CommentDraftInput is the PUT body.
type CommentDraftInput struct {
	Body string `json:"body"`
}

// ListCommentDrafts lists the caller's own comment drafts. A draft older than
// the TTL is not read, and a draft whose issue the caller cannot see any more
// is left out (T20): it comes back with the access.
func (s *Service) ListCommentDrafts(ctx context.Context, org *auth.Org, p *auth.Principal) (CommentDraftList, error) {
	all, ids := org.Access.Args()
	rows, err := s.q.ListMyCommentDrafts(ctx, dbq.ListMyCommentDraftsParams{
		OrgID: org.ID, UserID: p.UserID, Cutoff: s.now().Add(-IssueDraftTTL), AllTeams: all, TeamIds: ids})
	if err != nil {
		return CommentDraftList{}, fmt.Errorf("list comment drafts: %w", err)
	}
	out := CommentDraftList{Items: make([]CommentDraft, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, CommentDraft{IssueID: r.IssueID, Issue: Identifier(r.TeamKey, r.IssueNumber),
			IssueTitle: r.IssueTitle, Body: r.Body, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// PutCommentDraft saves (creates or replaces) the caller's draft on an issue.
// An issue the caller cannot see is 404, like a missing one. Empty text is
// refused (the client deletes the draft). No event.
func (s *Service) PutCommentDraft(ctx context.Context, org *auth.Org, p *auth.Principal, issueRef string, in CommentDraftInput) (CommentDraft, error) {
	if strings.ContainsRune(in.Body, 0) || !utf8.ValidString(in.Body) {
		return CommentDraft{}, httpx.Invalid("body must be valid text without NUL characters")
	}
	if strings.TrimSpace(in.Body) == "" || utf8.RuneCountInString(in.Body) > 100_000 {
		return CommentDraft{}, httpx.Invalid("body must be 1-100000 characters; to remove a draft use DELETE")
	}
	var out CommentDraft
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.LockMemberForCommentDraft(ctx, dbq.LockMemberForCommentDraftParams{OrgID: org.ID, UserID: p.UserID}); err != nil {
			return notFound(err, "issue")
		}
		issueID, err := resolveIssueID(ctx, q, org, issueRef)
		if err != nil {
			return err
		}
		all, ids := org.Access.Args()
		ref, err := q.GetIssueRefForDraft(ctx, dbq.GetIssueRefForDraftParams{OrgID: org.ID, ID: issueID, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "issue")
		}
		cutoff := s.now().Add(-IssueDraftTTL)
		if _, err := q.DeleteMyExpiredCommentDrafts(ctx, dbq.DeleteMyExpiredCommentDraftsParams{OrgID: org.ID, UserID: p.UserID, UpdatedAt: cutoff}); err != nil {
			return fmt.Errorf("expire comment drafts: %w", err)
		}
		n, err := q.CountMyCommentDrafts(ctx, dbq.CountMyCommentDraftsParams{OrgID: org.ID, UserID: p.UserID, UpdatedAt: cutoff})
		if err != nil {
			return fmt.Errorf("count comment drafts: %w", err)
		}
		// At the cap only a replace of the draft on the same issue is allowed.
		if n >= MaxCommentDrafts {
			has, err := q.HasMyCommentDraft(ctx, dbq.HasMyCommentDraftParams{OrgID: org.ID, UserID: p.UserID, IssueID: issueID})
			if err != nil {
				return fmt.Errorf("comment draft lookup: %w", err)
			}
			if !has {
				return httpx.Invalid("at most %d comment drafts; delete one first", MaxCommentDrafts)
			}
		}
		row, err := q.UpsertMyCommentDraft(ctx, dbq.UpsertMyCommentDraftParams{ID: uuid.Must(uuid.NewV7()), OrgID: org.ID,
			UserID: p.UserID, IssueID: issueID, Body: in.Body})
		if err != nil {
			return fmt.Errorf("save comment draft: %w", err)
		}
		out = CommentDraft{IssueID: issueID, Issue: Identifier(ref.TeamKey, ref.Number), IssueTitle: ref.Title,
			Body: row.Body, CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt}
		return nil
	})
	return out, err
}

// DeleteCommentDraft removes the caller's draft on an issue. No draft, or an
// issue the caller cannot see, is 404. No event.
func (s *Service) DeleteCommentDraft(ctx context.Context, org *auth.Org, p *auth.Principal, issueRef string) error {
	issueID, err := resolveIssueID(ctx, s.q, org, issueRef)
	if err != nil {
		return err
	}
	n, err := s.q.DeleteMyCommentDraft(ctx, dbq.DeleteMyCommentDraftParams{OrgID: org.ID, UserID: p.UserID, IssueID: issueID})
	if err != nil {
		return fmt.Errorf("delete comment draft: %w", err)
	}
	if n == 0 {
		return httpx.NotFound("draft")
	}
	return nil
}
