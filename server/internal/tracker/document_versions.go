package tracker

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Document history and inline comment threads (LAUN-303,
// decisions-T117-document-history.md). The text of a version and the quote of
// a thread are never put in an event or a log line: those carry ids only.
const (
	// documentFoldWindow: an edit by the same author this soon after the
	// newest version's first edit replaces its text instead of adding a row.
	documentFoldWindow = 3 * time.Minute
	// maxDocumentVersions and maxDocumentVersionBytes bound one document.
	// The newest row is never pruned.
	maxDocumentVersions     = 50
	maxDocumentVersionBytes = 2 << 20
	// maxQuoteRunes is the longest passage a comment thread can quote.
	maxQuoteRunes = 2000
)

// DocumentVersion is one stored version. Content is set by the single read
// only. Author is null when the author is not known (the text that was already
// there when history began) or the user was deleted.
type DocumentVersion struct {
	ID        uuid.UUID `json:"id"`
	Author    *UserRef  `json:"author"`
	CreatedAt time.Time `json:"createdAt"`
	Title     string    `json:"title"`
	SizeBytes int       `json:"sizeBytes"`
	Content   *string   `json:"content,omitempty"`
}

// recordDocumentVersion stores the title and content as the newest version of
// the document, in the caller's transaction, with the document row already
// locked. priorTitle, priorContent and priorAt are the text being replaced
// (empty for a create); they are stored first when the newest row is not that
// text (no history yet, or a direct writer changed the document). fold false
// (a restore, a create) always adds a row.
func (s *Service) recordDocumentVersion(ctx context.Context, q *dbq.Queries, orgID, docID uuid.UUID, author *uuid.UUID,
	title, content string, fold bool, hasPrior bool, priorTitle, priorContent string, priorAt time.Time) error {
	now := s.now()
	latest, err := q.LatestDocumentVersion(ctx, dbq.LatestDocumentVersionParams{OrgID: orgID, DocumentID: docID})
	have := err == nil
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return wrapDocVersion(err)
	}
	stale := hasPrior && (!have || latest.Title != priorTitle || latest.Content != priorContent)
	// Rows are ordered by created_at: a new row is never older than the newest one.
	floor := time.Time{}
	if have {
		floor = latest.CreatedAt
	}
	later := func(t time.Time) time.Time {
		if !t.After(floor) {
			t = floor.Add(time.Microsecond)
		}
		floor = t
		return t
	}
	if stale {
		if err := q.InsertDocumentVersion(ctx, dbq.InsertDocumentVersionParams{
			OrgID: orgID, DocumentID: docID, Title: priorTitle, Content: priorContent, CreatedAt: later(priorAt),
		}); err != nil {
			return wrapDocVersion(err)
		}
	}
	if !stale && have && fold && latest.AuthorID != nil && author != nil && *latest.AuthorID == *author &&
		now.Sub(latest.CreatedAt) < documentFoldWindow {
		if err := q.FoldDocumentVersion(ctx, dbq.FoldDocumentVersionParams{OrgID: orgID, ID: latest.ID, Title: title, Content: content}); err != nil {
			return wrapDocVersion(err)
		}
	} else if err := q.InsertDocumentVersion(ctx, dbq.InsertDocumentVersionParams{
		OrgID: orgID, DocumentID: docID, AuthorID: author, Title: title, Content: content, CreatedAt: later(now),
	}); err != nil {
		return wrapDocVersion(err)
	}
	// A fold can swap a small row for a large one: prune after both.
	return wrapDocVersion(q.PruneDocumentVersions(ctx, dbq.PruneDocumentVersionsParams{
		OrgID: orgID, DocumentID: docID, MaxCount: maxDocumentVersions, MaxBytes: maxDocumentVersionBytes,
	}))
}

func wrapDocVersion(err error) error {
	if err != nil {
		return fmt.Errorf("document version: %w", err)
	}
	return nil
}

// ListDocumentVersions returns the versions of a document, newest first,
// without text. A hidden or other-org document is 404.
func (s *Service) ListDocumentVersions(ctx context.Context, org *auth.Org, ref string) ([]DocumentVersion, error) {
	id, err := resolveDocumentID(ctx, s.q, org, ref)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListDocumentVersions(ctx, dbq.ListDocumentVersionsParams{OrgID: org.ID, DocumentID: id})
	if err != nil {
		return nil, fmt.Errorf("list document versions: %w", err)
	}
	out := make([]DocumentVersion, 0, len(rows))
	for _, r := range rows {
		out = append(out, DocumentVersion{
			ID: r.ID, Author: userRef(r.AuthorID, r.AuthorUsername, r.AuthorName),
			CreatedAt: r.CreatedAt, Title: r.Title, SizeBytes: int(r.SizeBytes),
		})
	}
	return out, nil
}

// GetDocumentVersion returns one version with its text.
func (s *Service) GetDocumentVersion(ctx context.Context, org *auth.Org, ref string, versionID uuid.UUID) (DocumentVersion, error) {
	id, err := resolveDocumentID(ctx, s.q, org, ref)
	if err != nil {
		return DocumentVersion{}, err
	}
	r, err := s.q.GetDocumentVersion(ctx, dbq.GetDocumentVersionParams{OrgID: org.ID, DocumentID: id, ID: versionID})
	if err != nil {
		return DocumentVersion{}, notFound(err, "document version")
	}
	text := r.Content
	return DocumentVersion{
		ID: r.ID, Author: userRef(r.AuthorID, r.AuthorUsername, r.AuthorName),
		CreatedAt: r.CreatedAt, Title: r.Title, SizeBytes: int(r.SizeBytes), Content: &text,
	}, nil
}

// RestoreDocumentVersion sets the title and content of the document to those
// of an earlier version. It is a normal document update (the same event and
// version bump) and it always adds a NEW version; nothing is rewritten.
func (s *Service) RestoreDocumentVersion(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, versionID uuid.UUID) (Document, error) {
	v, err := s.GetDocumentVersion(ctx, org, ref, versionID)
	if err != nil {
		return Document{}, err
	}
	in := UpdateDocumentInput{noFoldVersion: true}
	in.Title.Set, in.Title.V = true, v.Title
	in.Content.Set, in.Content.V = true, *v.Content
	return s.UpdateDocument(ctx, org, p, ref, in)
}

// ClearDocumentVersions deletes the history of a document except its newest
// version, which is the live text (admin scope; decisions-T117 #11). No event:
// the document itself does not change. A hidden or other-org document is 404.
func (s *Service) ClearDocumentVersions(ctx context.Context, org *auth.Org, ref string) error {
	scopeAll, scopeIDs := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		id, err := resolveDocumentID(ctx, q, org, ref)
		if err != nil {
			return err
		}
		cur, err := q.LockDocument(ctx, dbq.LockDocumentParams{OrgID: org.ID, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return notFound(err, "document")
		}
		latest, err := q.LatestDocumentVersion(ctx, dbq.LatestDocumentVersionParams{OrgID: org.ID, DocumentID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return wrapDocVersion(err)
		}
		if err := q.ClearDocumentVersions(ctx, dbq.ClearDocumentVersionsParams{OrgID: org.ID, DocumentID: id, KeepID: latest.ID}); err != nil {
			return wrapDocVersion(err)
		}
		if latest.Title != cur.Title || latest.Content != cur.Content { // stale after a direct writer: the kept row is the live text
			return wrapDocVersion(q.FoldDocumentVersion(ctx, dbq.FoldDocumentVersionParams{OrgID: org.ID, ID: latest.ID, Title: cur.Title, Content: cur.Content}))
		}
		return nil
	})
}

// validateQuote checks the passage a thread quotes.
func validateQuote(q string) error {
	if strings.TrimSpace(q) == "" || utf8.RuneCountInString(q) > maxQuoteRunes {
		return httpx.Invalid("quote must be 1-2000 characters")
	}
	if strings.ContainsRune(q, 0) {
		return httpx.Invalid("quote must not contain a NUL character")
	}
	return nil
}

// attachDocumentThreads sets Quote, ResolvedAt and ResolvedBy on the comments
// of one document.
func attachDocumentThreads(ctx context.Context, q *dbq.Queries, orgID, docID uuid.UUID, cs []Comment) error {
	rows, err := q.ListDocumentThreads(ctx, dbq.ListDocumentThreadsParams{OrgID: orgID, DocumentID: &docID})
	if err != nil {
		return fmt.Errorf("list document threads: %w", err)
	}
	for i := range rows {
		applyThread(cs, rows[i].CommentID, rows[i].Quote, rows[i].ResolvedAt, rows[i].ResolvedBy, rows[i].ResolverUsername, rows[i].ResolverName)
	}
	return nil
}

// attachIssueThreads sets ResolvedAt and ResolvedBy on the comments of one
// issue (LAUN-261, decisions-T60: issue threads reuse the side table).
func attachIssueThreads(ctx context.Context, q *dbq.Queries, orgID, issueID uuid.UUID, cs []Comment) error {
	rows, err := q.ListIssueThreads(ctx, dbq.ListIssueThreadsParams{OrgID: orgID, IssueID: &issueID})
	if err != nil {
		return fmt.Errorf("list issue threads: %w", err)
	}
	for i := range rows {
		applyThread(cs, rows[i].CommentID, rows[i].Quote, rows[i].ResolvedAt, rows[i].ResolvedBy, rows[i].ResolverUsername, rows[i].ResolverName)
	}
	return nil
}

func applyThread(cs []Comment, id uuid.UUID, quote *string, at *time.Time, by *uuid.UUID, username, name *string) {
	for i := range cs {
		if cs[i].ID == id {
			cs[i].Quote = quote
			cs[i].ResolvedAt = at
			cs[i].ResolvedBy = userRef(by, username, name)
		}
	}
}

// ResolveComment resolves (resolved true) or reopens a thread: a root comment
// of a document or of an issue (LAUN-261, decisions-T60 extends T117 #15 to
// issue comments; the state sits in the same side table). Any writer who sees
// the target may do it. It emits comment.updated (ids and the flag only). A
// reply is 400; an unknown or hidden comment is 404; setting the state it
// already has is a no-op without an event.
func (s *Service) ResolveComment(ctx context.Context, org *auth.Org, p *auth.Principal, commentID uuid.UUID, resolved bool) (Comment, error) {
	scopeAll, scopeIDs := org.Access.Args()
	var target dbq.Comment
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetCommentForUpdate(ctx, dbq.GetCommentForUpdateParams{OrgID: org.ID, ID: commentID, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return notFound(err, "comment")
		}
		if cur.ParentID != nil {
			return httpx.Invalid("only the first comment of a thread can be resolved")
		}
		target = cur
		list, err := s.commentThread(ctx, q, org.ID, cur)
		if err != nil {
			return err
		}
		if (list.ResolvedAt != nil) == resolved {
			return nil
		}
		var by *uuid.UUID
		if resolved {
			by = &p.UserID
		}
		if err := q.SetCommentResolved(ctx, dbq.SetCommentResolvedParams{OrgID: org.ID, CommentID: commentID, ResolvedBy: by}); err != nil {
			return fmt.Errorf("resolve comment: %w", err)
		}
		scope, err := commentEventScope(ctx, q, org.ID, cur.IssueID, cur.DocumentID)
		if err != nil {
			return err
		}
		payload := commentPayload(commentID, cur.IssueID, cur.DocumentID)
		payload["resolved"] = resolved
		_, err = events.Emit(ctx, q, org.ID, events.Event{
			Type: events.CommentUpdated, EntityType: "comment", EntityID: commentID, ActorID: &p.UserID, Payload: payload,
		}, scope)
		return err
	})
	if err != nil {
		return Comment{}, err
	}
	var cs []Comment
	if target.DocumentID != nil {
		cs, err = s.documentComments(ctx, s.q, org.ID, *target.DocumentID)
	} else {
		cs, err = s.listComments(ctx, s.q, org.ID, *target.IssueID)
	}
	if err != nil {
		return Comment{}, err
	}
	for _, c := range cs {
		if c.ID == commentID {
			return c, nil
		}
	}
	return Comment{}, notFound(pgx.ErrNoRows, "comment")
}

// commentThread reads the thread state of one comment (document or issue).
func (s *Service) commentThread(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, c dbq.Comment) (Comment, error) {
	list := []Comment{{ID: c.ID}}
	var err error
	if c.DocumentID != nil {
		err = attachDocumentThreads(ctx, q, orgID, *c.DocumentID, list)
	} else {
		err = attachIssueThreads(ctx, q, orgID, *c.IssueID, list)
	}
	return list[0], err
}
