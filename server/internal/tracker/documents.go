package tracker

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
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

// Documents (T3). A document has a stable slug, made once from its first
// title plus a random suffix, so its URL survives a rename. GET accepts the
// id or the slug.

func validateDocTitle(t string) (string, error) {
	t = strings.TrimSpace(t)
	if l := utf8.RuneCountInString(t); l < 1 || l > 255 {
		return "", httpx.Invalid("title must be 1-255 characters")
	}
	if strings.ContainsRune(t, 0) {
		return "", httpx.Invalid("title must not contain a NUL character")
	}
	return t, nil
}

// docSlug is slug(title, 50) + "-" + 12 random hex characters.
// validateDocContent bounds the text and refuses a NUL byte (history copies it).
func validateDocContent(c string) error {
	if strings.ContainsRune(c, 0) {
		return httpx.Invalid("content must not contain a NUL character")
	}
	return validateLongText("content", c)
}

func docSlug(title string) (string, error) {
	b := make([]byte, 6)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("slug suffix: %w", err)
	}
	base := Slug(title, 50)
	if base == "" {
		base = "doc"
	}
	return base + "-" + hex.EncodeToString(b), nil
}

// resolveDocumentID turns an id or a slug into the document id, within org and
// the projects org.Access can see (T20 #14, #38).
func resolveDocumentID(ctx context.Context, q *dbq.Queries, org *auth.Org, ref string) (uuid.UUID, error) {
	all, ids := org.Access.Args()
	if id, err := uuid.Parse(ref); err == nil {
		d, err := q.GetDocument(ctx, dbq.GetDocumentParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err == nil {
			return d.ID, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, fmt.Errorf("document lookup: %w", err)
		}
		// Not an id: a title such as "deadbeef cafe babe ..." can slug to
		// something uuid.Parse accepts, so try the slug too.
	}
	d, err := q.GetDocumentBySlug(ctx, dbq.GetDocumentBySlugParams{OrgID: org.ID, Slug: ref, AllTeams: all, TeamIds: ids})
	return d.ID, notFound(err, "document")
}

// CreateDocumentInput is the POST /documents body.
type CreateDocumentInput struct {
	Title        string     `json:"title"`
	Content      string     `json:"content"`
	ProjectID    *uuid.UUID `json:"projectId"`
	TeamID       *uuid.UUID `json:"teamId"`
	IssueID      *uuid.UUID `json:"issueId"`
	CycleID      *uuid.UUID `json:"cycleId"`
	InitiativeID *uuid.UUID `json:"initiativeId"`
	// TemplateID (LAUN-383, decisions-T144 #4) fills an empty content from the template; the title is never taken.
	TemplateID *uuid.UUID `json:"templateId"`
}

// docParents are the four parent columns of a document; at most one is set
// (decisions-T100 #1, #3).
type docParents struct {
	Project, Team, Issue, Cycle, Initiative *uuid.UUID
}

func (d docParents) count() int {
	n := 0
	for _, p := range []*uuid.UUID{d.Project, d.Team, d.Issue, d.Cycle, d.Initiative} {
		if p != nil {
			n++
		}
	}
	return n
}

func errTwoParents() error {
	return httpx.Invalid("a document has one parent: set only one of projectId, teamId, issueId, cycleId and initiativeId (send null to clear the others)")
}

// check refuses two parents, then proves every named parent exists in org and
// is visible to the caller: a hidden or other-org id is 400, as a made-up one.
func (d docParents) check(ctx context.Context, q *dbq.Queries, org *auth.Org) error {
	if d.count() > 1 {
		return errTwoParents()
	}
	all, ids := org.Access.Args()
	switch {
	case d.Project != nil:
		_, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: *d.Project, AllTeams: all, TeamIds: ids})
		return invalidRef(err, "unknown projectId")
	case d.Team != nil:
		_, err := q.GetTeamByID(ctx, dbq.GetTeamByIDParams{OrgID: org.ID, ID: *d.Team, AllTeams: all, TeamIds: ids})
		return invalidRef(err, "unknown teamId")
	case d.Issue != nil:
		_, err := q.IssueExists(ctx, dbq.IssueExistsParams{OrgID: org.ID, ID: *d.Issue, AllTeams: all, TeamIds: ids})
		return invalidRef(err, "unknown issueId")
	case d.Cycle != nil:
		_, err := q.CycleExists(ctx, dbq.CycleExistsParams{OrgID: org.ID, ID: *d.Cycle, AllTeams: all, TeamIds: ids})
		return invalidRef(err, "unknown cycleId")
	case d.Initiative != nil:
		_, err := q.InitiativeExists(ctx, dbq.InitiativeExistsParams{OrgID: org.ID, ID: *d.Initiative, AllTeams: all, TeamIds: ids})
		return invalidRef(err, "unknown initiativeId")
	}
	return nil
}

// CreateDocument creates a document and emits document.created.
func (s *Service) CreateDocument(ctx context.Context, org *auth.Org, p *auth.Principal, in CreateDocumentInput) (Document, error) {
	title, err := validateDocTitle(in.Title)
	if err != nil {
		return Document{}, err
	}
	if err := validateDocContent(in.Content); err != nil {
		return Document{}, err
	}
	var id uuid.UUID
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		parents := docParents{Project: in.ProjectID, Team: in.TeamID, Issue: in.IssueID, Cycle: in.CycleID, Initiative: in.InitiativeID}
		if err := parents.check(ctx, q, org); err != nil {
			return err
		}
		in, err = s.applyDocumentTemplate(ctx, q, org, in)
		if err != nil {
			return err
		}
		if err := validateDocContent(in.Content); err != nil {
			return err
		}
		slug, err := docSlug(title)
		if err != nil {
			return err
		}
		// 48 random bits make a clash practically impossible; if one ever
		// happens the unique constraint refuses it and the caller retries.
		row, err := q.InsertDocument(ctx, dbq.InsertDocumentParams{OrgID: org.ID, ProjectID: in.ProjectID, TeamID: in.TeamID, IssueID: in.IssueID, CycleID: in.CycleID, InitiativeID: in.InitiativeID, Title: title,
			Content: in.Content, Slug: slug, CreatorID: &p.UserID})
		if err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("document slug clash; retry the request")
			}
			return fmt.Errorf("insert document: %w", err)
		}
		id = row.ID
		if err := s.recordDocumentVersion(ctx, q, org.ID, id, &p.UserID, title, in.Content, false, false, "", "", time.Time{}); err != nil {
			return err
		}
		scope, err := documentEventScope(ctx, q, org.ID, id)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.DocumentCreated, EntityType: "document", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "slug": slug, "projectId": in.ProjectID, "teamId": in.TeamID,
				"issueId": in.IssueID, "cycleId": in.CycleID, "initiativeId": in.InitiativeID}}, scope)
		return err
	})
	if err != nil {
		return Document{}, err
	}
	return s.getDocument(ctx, org, id)
}

// UpdateDocumentInput is the PATCH /documents/{id} body.
type UpdateDocumentInput struct {
	Version      *int32               `json:"version"`
	Title        httpx.Opt[string]    `json:"title"`
	Content      httpx.Opt[string]    `json:"content"`
	ProjectID    httpx.Opt[uuid.UUID] `json:"projectId"`
	TeamID       httpx.Opt[uuid.UUID] `json:"teamId"`
	IssueID      httpx.Opt[uuid.UUID] `json:"issueId"`
	CycleID      httpx.Opt[uuid.UUID] `json:"cycleId"`
	InitiativeID httpx.Opt[uuid.UUID] `json:"initiativeId"`

	noFoldVersion bool // a restore always adds a history row
}

// UpdateDocument applies a partial update under the row lock, with
// optional compare-and-swap on version. The slug never changes.
func (s *Service) UpdateDocument(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, in UpdateDocumentInput) (Document, error) {
	scopeAll, scopeIDs := org.Access.Args()
	var id uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var err error
		if id, err = resolveDocumentID(ctx, q, org, ref); err != nil {
			return err
		}
		cur, err := q.LockDocument(ctx, dbq.LockDocumentParams{OrgID: org.ID, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return notFound(err, "document")
		}
		before, err := documentEventScope(ctx, q, org.ID, id) // the event goes to the readers before and after
		if err != nil {
			return err
		}
		if in.Version != nil && *in.Version != cur.Version {
			return httpx.Errorf(http.StatusConflict, httpx.CodeVersionConflict,
				"document is at version %d, not %d; re-read it and retry", cur.Version, *in.Version)
		}
		next := dbq.UpdateDocumentParams{OrgID: org.ID, ID: id, Title: cur.Title, Content: cur.Content, ProjectID: cur.ProjectID,
			TeamID: cur.TeamID, IssueID: cur.IssueID, CycleID: cur.CycleID, InitiativeID: cur.InitiativeID}
		var changes []string
		if in.Title.Set {
			if in.Title.Null {
				return httpx.Invalid("title cannot be null")
			}
			t, err := validateDocTitle(in.Title.V)
			if err != nil {
				return err
			}
			if t != cur.Title {
				next.Title, changes = t, append(changes, "title")
			}
		}
		if in.Content.Set {
			c := ""
			if !in.Content.Null {
				c = in.Content.V
			}
			if err := validateDocContent(c); err != nil {
				return err
			}
			if c != cur.Content {
				next.Content, changes = c, append(changes, "content")
			}
		}
		// Each parent field: absent keeps, null clears, a value sets. Two parents
		// after the change are refused by check (T100 #3). Only a changed or
		// newly set parent is looked up, so a document whose parent the caller
		// can no longer see stays editable by those who can read it.
		parentOpt := func(o httpx.Opt[uuid.UUID], cur *uuid.UUID, name string, dst **uuid.UUID) {
			if !o.Set {
				return
			}
			var v *uuid.UUID
			if !o.Null {
				x := o.V
				v = &x
			}
			if !eqPtr(v, cur) {
				*dst, changes = v, append(changes, name)
			}
		}
		parentOpt(in.ProjectID, cur.ProjectID, "projectId", &next.ProjectID)
		parentOpt(in.TeamID, cur.TeamID, "teamId", &next.TeamID)
		parentOpt(in.IssueID, cur.IssueID, "issueId", &next.IssueID)
		parentOpt(in.CycleID, cur.CycleID, "cycleId", &next.CycleID)
		parentOpt(in.InitiativeID, cur.InitiativeID, "initiativeId", &next.InitiativeID)
		// Detach to org-level (decisions-T100 #16): a document that had a team,
		// issue or cycle parent becomes visible to the whole org, so only a viewer
		// who sees all teams may do it. Moving between parents stays open.
		if cur.ProjectID == nil && (cur.TeamID != nil || cur.IssueID != nil || cur.CycleID != nil || cur.InitiativeID != nil) &&
			next.ProjectID == nil && next.TeamID == nil && next.IssueID == nil && next.CycleID == nil && next.InitiativeID == nil && !scopeAll {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only a member who sees all teams can make a document org-level")
		}
		if len(changes) > 0 {
			np := docParents{Project: next.ProjectID, Team: next.TeamID, Issue: next.IssueID, Cycle: next.CycleID, Initiative: next.InitiativeID}
			// Only the parents that changed are looked up; the unchanged one was
			// visible when the lock found the document.
			chk := docParents{}
			if !eqPtr(np.Project, cur.ProjectID) {
				chk.Project = np.Project
			}
			if !eqPtr(np.Team, cur.TeamID) {
				chk.Team = np.Team
			}
			if !eqPtr(np.Issue, cur.IssueID) {
				chk.Issue = np.Issue
			}
			if !eqPtr(np.Cycle, cur.CycleID) {
				chk.Cycle = np.Cycle
			}
			if !eqPtr(np.Initiative, cur.InitiativeID) {
				chk.Initiative = np.Initiative
			}
			// One parent in total, then each new one exists and is visible.
			if np.count() > 1 {
				return errTwoParents()
			}
			if err := chk.check(ctx, q, org); err != nil {
				return err
			}
		}
		if len(changes) == 0 {
			return nil
		}
		updated, err := q.UpdateDocument(ctx, next)
		if err != nil {
			return fmt.Errorf("update document: %w", err)
		}
		if slices.Contains(changes, "title") || slices.Contains(changes, "content") {
			if err := s.recordDocumentVersion(ctx, q, org.ID, id, &p.UserID, updated.Title, updated.Content, !in.noFoldVersion,
				true, cur.Title, cur.Content, cur.UpdatedAt); err != nil {
				return err
			}
		}
		after, err := documentEventScope(ctx, q, org.ID, id)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.DocumentUpdated, EntityType: "document", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "changes": changes, "version": updated.Version}},
			eitherScope(before, after))
		return err
	})
	if err != nil {
		return Document{}, err
	}
	return s.getDocument(ctx, org, id)
}

const documentSelectTmpl = `/* scope: project */
SELECT d.id, d.title, %s, d.slug, d.project_id, d.team_id, d.issue_id, d.cycle_id, d.initiative_id, d.creator_id, u.username, u.name, d.version,
       d.created_at, d.updated_at, d.archived_at
FROM documents d
LEFT JOIN users u ON u.id = d.creator_id
`

var (
	documentSelectFull = fmt.Sprintf(documentSelectTmpl, "d.content")
	documentSelectList = fmt.Sprintf(documentSelectTmpl, fmt.Sprintf("left(d.content, %d)", listDescriptionRunes+1))
)

func scanDocument(row pgx.Row, truncate bool) (Document, error) {
	var d Document
	var creatorID *uuid.UUID
	var creatorUser, creatorName *string
	err := row.Scan(&d.ID, &d.Title, &d.Content, &d.Slug, &d.ProjectID, &d.TeamID, &d.IssueID, &d.CycleID, &d.InitiativeID, &creatorID, &creatorUser, &creatorName,
		&d.Version, &d.CreatedAt, &d.UpdatedAt, &d.ArchivedAt)
	if err != nil {
		return d, err
	}
	if truncate {
		d.Content, d.ContentTruncated = truncateRunes(d.Content, listDescriptionRunes)
	}
	d.Creator = userRef(creatorID, creatorUser, creatorName)
	return d, nil
}

func (s *Service) getDocument(ctx context.Context, org *auth.Org, id uuid.UUID) (Document, error) {
	args := []any{org.ID, id}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	d, err := scanDocument(s.pool.QueryRow(ctx, documentSelectFull+" WHERE d.org_id = $1 AND d.id = $2 AND "+documentScope(org, "d", arg), args...), false)
	return d, notFound(err, "document")
}

// GetDocument reads one document by id or slug.
func (s *Service) GetDocument(ctx context.Context, org *auth.Org, ref string) (Document, error) {
	id, err := resolveDocumentID(ctx, s.q, org, ref)
	if err != nil {
		return Document{}, err
	}
	return s.getDocument(ctx, org, id)
}

// DocumentFilter is a parsed GET /documents query.
type DocumentFilter struct {
	listQuery
	Project    *uuid.UUID
	Team       *uuid.UUID
	Issue      *uuid.UUID
	Cycle      *uuid.UUID
	Initiative *uuid.UUID
	Query      string
	Full       bool
}

// ParseDocumentFilter validates the GET /documents query string.
func ParseDocumentFilter(v url.Values) (DocumentFilter, error) {
	lq, err := parseListQuery(v, "documents", "project", "team", "issue", "cycle", "initiative", "query", "full")
	if err != nil {
		return DocumentFilter{}, err
	}
	f := DocumentFilter{listQuery: lq, Query: strings.TrimSpace(v.Get("query"))}
	if f.Project, err = parseUUIDParam(v, "project"); err != nil {
		return f, err
	}
	if f.Team, err = parseUUIDParam(v, "team"); err != nil {
		return f, err
	}
	if f.Issue, err = parseUUIDParam(v, "issue"); err != nil {
		return f, err
	}
	if f.Cycle, err = parseUUIDParam(v, "cycle"); err != nil {
		return f, err
	}
	if f.Initiative, err = parseUUIDParam(v, "initiative"); err != nil {
		return f, err
	}
	if f.Full, err = parseBool(v.Get("full")); err != nil {
		return f, httpx.Invalid("full must be true or false")
	}
	return f, nil
}

// ListDocuments returns one keyset page, most recently updated first.
// query is a case-insensitive substring of the title or the content.
func (s *Service) ListDocuments(ctx context.Context, org *auth.Org, f DocumentFilter) (httpx.Page[Document], error) {
	scopeAll, scopeIDs := org.Access.Args()
	args := []any{org.ID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := []string{"d.org_id = $1", documentScope(org, "d", arg)}
	if !f.IncludeArchived {
		where = append(where, "d.archived_at IS NULL")
	}
	if f.Project != nil {
		if _, err := s.q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: *f.Project, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return httpx.Page[Document]{}, invalidRef(err, "unknown project")
		}
		where = append(where, "d.project_id = "+arg(*f.Project))
	}
	// A hidden or made-up team, issue or cycle is the same 400 (T100 #6).
	if f.Team != nil {
		if _, err := s.q.GetTeamByID(ctx, dbq.GetTeamByIDParams{OrgID: org.ID, ID: *f.Team, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return httpx.Page[Document]{}, invalidRef(err, "unknown team")
		}
		where = append(where, "d.team_id = "+arg(*f.Team))
	}
	if f.Issue != nil {
		if _, err := s.q.IssueExists(ctx, dbq.IssueExistsParams{OrgID: org.ID, ID: *f.Issue, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return httpx.Page[Document]{}, invalidRef(err, "unknown issue")
		}
		where = append(where, "d.issue_id = "+arg(*f.Issue))
	}
	if f.Cycle != nil {
		if _, err := s.q.CycleExists(ctx, dbq.CycleExistsParams{OrgID: org.ID, ID: *f.Cycle, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return httpx.Page[Document]{}, invalidRef(err, "unknown cycle")
		}
		where = append(where, "d.cycle_id = "+arg(*f.Cycle))
	}
	if f.Initiative != nil {
		if _, err := s.q.InitiativeExists(ctx, dbq.InitiativeExistsParams{OrgID: org.ID, ID: *f.Initiative, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return httpx.Page[Document]{}, invalidRef(err, "unknown initiative")
		}
		where = append(where, "d.initiative_id = "+arg(*f.Initiative))
	}
	if f.Query != "" {
		where = append(where, fmt.Sprintf("(d.title ILIKE %s OR d.content ILIKE %[1]s)", arg(likePattern(f.Query))))
	}
	if f.Cursor != nil {
		where = append(where, fmt.Sprintf("(d.updated_at, d.id) < (%s, %s)", arg(f.Cursor.At), arg(f.Cursor.ID)))
	}
	sel := documentSelectList
	if f.Full {
		sel = documentSelectFull
	}
	sql := sel + " WHERE " + strings.Join(where, " AND ") + " ORDER BY d.updated_at DESC, d.id DESC LIMIT " + arg(f.Limit+1)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return httpx.Page[Document]{}, fmt.Errorf("list documents: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Document, error) { return scanDocument(r, !f.Full) })
	if err != nil {
		return httpx.Page[Document]{}, fmt.Errorf("scan documents: %w", err)
	}
	return pageOf(items, f.Limit, "documents", func(d Document) (time.Time, uuid.UUID) { return d.UpdatedAt, d.ID }), nil
}

// ListDocumentComments lists a document's comments, oldest first, with the
// quote and resolved state of each thread.
func (s *Service) ListDocumentComments(ctx context.Context, org *auth.Org, ref string) ([]Comment, error) {
	id, err := resolveDocumentID(ctx, s.q, org, ref)
	if err != nil {
		return nil, err
	}
	return s.documentComments(ctx, s.q, org.ID, id)
}

func (s *Service) documentComments(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID) ([]Comment, error) {
	rows, err := q.ListDocumentComments(ctx, dbq.ListDocumentCommentsParams{OrgID: orgID, DocumentID: &id})
	if err != nil {
		return nil, fmt.Errorf("list document comments: %w", err)
	}
	out := make([]Comment, 0, len(rows))
	for _, r := range rows {
		out = append(out, Comment{ID: r.ID, DocumentID: &id, ParentID: r.ParentID, Body: r.Body,
			Author:    userRef(r.AuthorID, r.AuthorUsername, r.AuthorName),
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt, EditedAt: r.EditedAt})
	}
	if err := attachDocumentThreads(ctx, q, orgID, id, out); err != nil {
		return nil, err
	}
	return out, attachCommentReactions(ctx, q, orgID, out)
}

// CreateDocumentComment adds a comment to a document and emits
// comment.created. Edit and delete are the shared /comments/{id} routes.
func (s *Service) CreateDocumentComment(ctx context.Context, org *auth.Org, p *auth.Principal, ref string, in CommentInput) (Comment, error) {
	return s.createComment(ctx, org, p, in, func(q *dbq.Queries) (commentTarget, error) {
		id, err := resolveDocumentID(ctx, q, org, ref)
		return commentTarget{documentID: &id}, err
	})
}
