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
	"devops/internal/events"
	"devops/internal/httpx"
)

// Document templates (LAUN-383, decisions-T144-document-templates.md). A template
// is DATA: a name, a title and a body that the create-document dialog starts
// from, and that POST /documents applies to an empty body. It is an org
// template (no team) or a team template. Writes are admin scope; members read.
// The shape follows the issue templates (decisions-T79), without a default,
// labels or sub-templates.

const (
	// maxDocumentTemplatesPerScope caps the org templates, and the templates of each team.
	maxDocumentTemplatesPerScope = 50
	maxDocumentTemplateContent   = 20000
)

// DocumentTemplate is one template as the API shows it.
type DocumentTemplate struct {
	ID        uuid.UUID  `json:"id"`
	TeamID    *uuid.UUID `json:"teamId"`
	TeamKey   *string    `json:"teamKey"`
	Name      string     `json:"name"`
	Title     string     `json:"title"`
	Content   string     `json:"content"`
	CreatedAt time.Time  `json:"createdAt"`
	UpdatedAt time.Time  `json:"updatedAt"`
}

// DocumentTemplateInput is the POST body. Team is a key or id; empty makes an org template.
type DocumentTemplateInput struct {
	Team    string `json:"team"`
	Name    string `json:"name"`
	Title   string `json:"title"`
	Content string `json:"content"`
}

// UpdateDocumentTemplateInput is the PATCH body: an absent field stays. The
// scope (team) never changes.
type UpdateDocumentTemplateInput struct {
	Name    httpx.Opt[string] `json:"name"`
	Title   httpx.Opt[string] `json:"title"`
	Content httpx.Opt[string] `json:"content"`
}

func docTemplateText(title, content string) error {
	if strings.ContainsRune(title, 0) || strings.ContainsRune(content, 0) {
		return httpx.Invalid("a template must not hold a NUL character")
	}
	if utf8.RuneCountInString(title) > 255 {
		return httpx.Invalid("title must be at most 255 characters")
	}
	if utf8.RuneCountInString(content) > maxDocumentTemplateContent {
		return httpx.Invalid("content must be at most %d characters", maxDocumentTemplateContent)
	}
	return nil
}

func docTemplateFromRow(r dbq.ListDocumentTemplatesRow) DocumentTemplate {
	return DocumentTemplate{ID: r.ID, TeamID: r.TeamID, TeamKey: r.TeamKey, Name: r.Name, Title: r.Title,
		Content: r.Content, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func docTemplateLock(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, teamID *uuid.UUID) error {
	key := "document_templates:" + orgID.String()
	if teamID != nil {
		key += ":" + teamID.String()
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		return fmt.Errorf("lock document templates: %w", err)
	}
	return nil
}

// docTemplateEvent carries the template id and its team id only (null for an
// org template): never the name, title or text (decisions-T144 #7).
func docTemplateEvent(typ string, id uuid.UUID, teamID *uuid.UUID, actor uuid.UUID) (events.Event, events.Scope) {
	sc := events.ScopeOrg()
	if teamID != nil {
		sc = events.ScopeTeams(*teamID)
	}
	return events.Event{Type: typ, EntityType: "document_template", EntityID: id, ActorID: &actor,
		Payload: map[string]any{"id": id, "teamId": teamID}}, sc
}

// ListDocumentTemplates lists the org templates and the templates of the teams
// the caller sees. team (key or id) narrows to the org templates plus that
// team's; a hidden or unknown team is 404.
func (s *Service) ListDocumentTemplates(ctx context.Context, org *auth.Org, team string) ([]DocumentTemplate, error) {
	all, ids := org.Access.Args()
	var teamID *uuid.UUID
	if strings.TrimSpace(team) != "" {
		t, err := resolveTeam(ctx, s.q, org, team)
		if err != nil {
			return nil, notFound(err, "team")
		}
		teamID = &t.ID
	}
	rows, err := s.q.ListDocumentTemplates(ctx, dbq.ListDocumentTemplatesParams{OrgID: org.ID, TeamID: teamID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list document templates: %w", err)
	}
	out := make([]DocumentTemplate, 0, len(rows))
	for _, r := range rows {
		out = append(out, docTemplateFromRow(r))
	}
	return out, nil
}

// GetDocumentTemplate reads one template. A template of a hidden team and one
// of another org are 404.
func (s *Service) GetDocumentTemplate(ctx context.Context, org *auth.Org, id uuid.UUID) (DocumentTemplate, error) {
	all, ids := org.Access.Args()
	r, err := s.q.GetDocumentTemplate(ctx, dbq.GetDocumentTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return DocumentTemplate{}, notFound(err, "document template")
	}
	return docTemplateFromRow(dbq.ListDocumentTemplatesRow(r)), nil
}

// CreateDocumentTemplate makes a template (admin scope, checked by the route).
// Names are unique in a scope, ignoring case (409).
func (s *Service) CreateDocumentTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, in DocumentTemplateInput) (DocumentTemplate, error) {
	name, err := templateName(in.Name)
	if err != nil {
		return DocumentTemplate{}, err
	}
	if err := docTemplateText(in.Title, in.Content); err != nil {
		return DocumentTemplate{}, err
	}
	var id uuid.UUID
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var teamID *uuid.UUID
		if strings.TrimSpace(in.Team) != "" {
			t, err := resolveTeam(ctx, q, org, in.Team)
			if err != nil {
				return invalidRef(err, "unknown team %q", in.Team)
			}
			teamID = &t.ID
		}
		if err := docTemplateLock(ctx, tx, org.ID, teamID); err != nil {
			return err
		}
		n, err := q.CountDocumentTemplates(ctx, dbq.CountDocumentTemplatesParams{OrgID: org.ID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("count document templates: %w", err)
		}
		if n >= maxDocumentTemplatesPerScope {
			return httpx.Invalid("a scope holds at most %d templates", maxDocumentTemplatesPerScope)
		}
		row, err := q.InsertDocumentTemplate(ctx, dbq.InsertDocumentTemplateParams{OrgID: org.ID, TeamID: teamID, Name: name, Title: in.Title, Content: in.Content})
		if err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("a template named %q already exists in this scope", name)
			}
			return fmt.Errorf("insert document template: %w", err)
		}
		id = row.ID
		ev, sc := docTemplateEvent(events.DocumentTemplateCreated, id, teamID, p.UserID)
		_, err = events.Emit(ctx, q, org.ID, ev, sc)
		return err
	})
	if err != nil {
		return DocumentTemplate{}, err
	}
	return s.GetDocumentTemplate(ctx, org, id)
}

// UpdateDocumentTemplate changes a template under its row lock. Lock order
// (as decisions-T79 #16): the scope lock first, then the row.
func (s *Service) UpdateDocumentTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in UpdateDocumentTemplateInput) (DocumentTemplate, error) {
	all, ids := org.Access.Args()
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		peek, err := q.GetDocumentTemplate(ctx, dbq.GetDocumentTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "document template")
		}
		if err := docTemplateLock(ctx, tx, org.ID, peek.TeamID); err != nil {
			return err
		}
		cur, err := q.LockDocumentTemplate(ctx, dbq.LockDocumentTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "document template")
		}
		name, title, content := cur.Name, cur.Title, cur.Content
		if in.Name.Set {
			if in.Name.Null {
				return httpx.Invalid("name cannot be null")
			}
			if name, err = templateName(in.Name.V); err != nil {
				return err
			}
		}
		if in.Title.Set {
			if in.Title.Null {
				return httpx.Invalid("title cannot be null")
			}
			title = in.Title.V
		}
		if in.Content.Set {
			if in.Content.Null {
				return httpx.Invalid("content cannot be null")
			}
			content = in.Content.V
		}
		if err := docTemplateText(title, content); err != nil {
			return err
		}
		if _, err := q.UpdateDocumentTemplate(ctx, dbq.UpdateDocumentTemplateParams{OrgID: org.ID, ID: id, Name: name, Title: title, Content: content}); err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("a template named %q already exists in this scope", name)
			}
			return fmt.Errorf("update document template: %w", err)
		}
		ev, sc := docTemplateEvent(events.DocumentTemplateUpdated, id, cur.TeamID, p.UserID)
		_, err = events.Emit(ctx, q, org.ID, ev, sc)
		return err
	})
	if err != nil {
		return DocumentTemplate{}, err
	}
	return s.GetDocumentTemplate(ctx, org, id)
}

// DeleteDocumentTemplate removes a template. Documents made from it keep their
// own text: a document holds no link to its template.
func (s *Service) DeleteDocumentTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	all, ids := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		peek, err := q.GetDocumentTemplate(ctx, dbq.GetDocumentTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "document template")
		}
		if err := docTemplateLock(ctx, tx, org.ID, peek.TeamID); err != nil {
			return err
		}
		cur, err := q.LockDocumentTemplate(ctx, dbq.LockDocumentTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "document template")
		}
		if err := q.DeleteDocumentTemplate(ctx, dbq.DeleteDocumentTemplateParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete document template: %w", err)
		}
		ev, sc := docTemplateEvent(events.DocumentTemplateDeleted, id, cur.TeamID, p.UserID)
		_, err = events.Emit(ctx, q, org.ID, ev, sc)
		return err
	})
}

// applyDocumentTemplate fills the body of a create request that left it empty
// from the template (decisions-T144 #4). An explicit body always wins. The title
// is never taken from a template on the server. An unknown, hidden or other-org
// template is 400 (a body reference).
func (s *Service) applyDocumentTemplate(ctx context.Context, q *dbq.Queries, org *auth.Org, in CreateDocumentInput) (CreateDocumentInput, error) {
	if in.TemplateID == nil {
		return in, nil
	}
	all, ids := org.Access.Args()
	t, err := q.GetDocumentTemplate(ctx, dbq.GetDocumentTemplateParams{OrgID: org.ID, ID: *in.TemplateID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return in, invalidRef(err, "unknown templateId")
	}
	if in.Content == "" {
		in.Content = t.Content
	}
	return in, nil
}
