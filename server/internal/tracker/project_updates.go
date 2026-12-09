package tracker

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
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

// Project updates (LAUN-196, decisions-T30): a status post on a project with a
// health value. Create, list and read (T30); edit and delete (LAUN-280, T71).

// ProjectUpdateHealth values.
var projectUpdateHealths = []string{"on_track", "at_risk", "off_track"}

const maxProjectUpdateBodyRunes = 50_000

// validateUpdateBody is the body check of a project and an initiative update:
// at most max characters and no NUL (Postgres text refuses it, 22021, which
// would be a 500). One helper for both (LAUN-272, T136 #14).
func validateUpdateBody(body string, max int) error {
	if utf8.RuneCountInString(body) > max {
		return httpx.Invalid("body must be at most %d characters", max)
	}
	if strings.ContainsRune(body, 0) {
		return httpx.Invalid("body must not contain a NUL character")
	}
	return nil
}

// ProjectUpdate is one posted update.
type ProjectUpdate struct {
	ID        uuid.UUID `json:"id"`
	ProjectID uuid.UUID `json:"projectId"`
	Author    *UserRef  `json:"author"`
	Health    string    `json:"health"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
	// EditedAt is the time of the last edit; null when never edited (T71).
	EditedAt *time.Time `json:"editedAt"`
	// EditedHealthChanged is true once an edit changed the health word (T71 #3).
	EditedHealthChanged bool `json:"editedHealthChanged"`
	// Reactions are the emoji reactions on the update (LAUN-260); never nil.
	Reactions []ReactionGroup `json:"reactions"`
}

// CreateProjectUpdateInput is the POST /projects/{project}/updates body.
type CreateProjectUpdateInput struct {
	Health string `json:"health"`
	Body   string `json:"body"`
}

const projectUpdateSelect = `/* scope: resolved */ SELECT pu.id, pu.project_id, pu.health, pu.body, pu.created_at, pu.edited_at, pu.edited_health_changed, u.id, u.username, u.name
	FROM project_updates pu LEFT JOIN users u ON u.id = pu.author_id `

func scanProjectUpdate(row pgx.Row) (ProjectUpdate, error) {
	var pu ProjectUpdate
	var uid *uuid.UUID
	var un, nm *string
	if err := row.Scan(&pu.ID, &pu.ProjectID, &pu.Health, &pu.Body, &pu.CreatedAt, &pu.EditedAt, &pu.EditedHealthChanged, &uid, &un, &nm); err != nil {
		return ProjectUpdate{}, err
	}
	pu.Author = userRef(uid, un, nm)
	pu.Reactions = []ReactionGroup{}
	return pu, nil
}

// CreateProjectUpdate posts an update on a project of this org. The event is
// the last statement of the transaction.
func (s *Service) CreateProjectUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, in CreateProjectUpdateInput) (ProjectUpdate, error) {
	scopeAll, scopeIDs := org.Access.Args()
	if !slices.Contains(projectUpdateHealths, in.Health) {
		return ProjectUpdate{}, httpx.Invalid("health must be one of %s", strings.Join(projectUpdateHealths, ", "))
	}
	if err := validateUpdateBody(in.Body, maxProjectUpdateBodyRunes); err != nil {
		return ProjectUpdate{}, err
	}
	var id uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return notFound(err, "project")
		}
		row, err := q.InsertProjectUpdate(ctx, dbq.InsertProjectUpdateParams{OrgID: org.ID, ProjectID: projectID,
			AuthorID: &p.UserID, Health: in.Health, Body: in.Body})
		if err != nil {
			return fmt.Errorf("insert project update: %w", err)
		}
		id = row.ID
		scope, err := projectEventScope(ctx, q, org.ID, projectID)
		if err != nil {
			return err
		}
		// ids and the health word only: no body in the feed.
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectUpdateCreated, EntityType: "project_update", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "projectId": projectID, "health": in.Health}}, scope)
		return err
	})
	if err != nil {
		return ProjectUpdate{}, err
	}
	return scanProjectUpdate(s.pool.QueryRow(ctx, projectUpdateSelect+"WHERE pu.org_id = $1 AND pu.id = $2", org.ID, id))
}

// GetProjectUpdate reads one update of a project.
func (s *Service) GetProjectUpdate(ctx context.Context, org *auth.Org, projectID, id uuid.UUID) (ProjectUpdate, error) {
	// The project is checked first, as in create and list: a hidden project is
	// the 404 of an unknown one (T20 #36).
	all, ids := org.Access.Args()
	if _, err := s.q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: ids}); err != nil {
		return ProjectUpdate{}, notFound(err, "project")
	}
	pu, err := scanProjectUpdate(s.pool.QueryRow(ctx,
		projectUpdateSelect+"WHERE pu.org_id = $1 AND pu.project_id = $2 AND pu.id = $3", org.ID, projectID, id))
	if err != nil {
		return pu, notFound(err, "project update")
	}
	set, err := loadReactions(ctx, s.q, org.ID, nil, nil, []uuid.UUID{pu.ID})
	if err != nil {
		return ProjectUpdate{}, err
	}
	pu.Reactions = set.forUpdate(pu.ID)
	return pu, nil
}

// ProjectUpdateFilter is a parsed GET /projects/{project}/updates query.
type ProjectUpdateFilter struct{ listQuery }

// ParseProjectUpdateFilter validates the query string (limit and cursor).
func ParseProjectUpdateFilter(v url.Values) (ProjectUpdateFilter, error) {
	if v.Has("includeArchived") {
		return ProjectUpdateFilter{}, httpx.Invalid("unknown query parameter %q", "includeArchived")
	}
	lq, err := parseListQuery(v, "project_updates")
	return ProjectUpdateFilter{lq}, err
}

// ListProjectUpdates returns one keyset page, newest first. An unknown project
// (or one of another org) is 404.
func (s *Service) ListProjectUpdates(ctx context.Context, org *auth.Org, projectID uuid.UUID, f ProjectUpdateFilter) (httpx.Page[ProjectUpdate], error) {
	scopeAll, scopeIDs := org.Access.Args()
	if _, err := s.q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
		return httpx.Page[ProjectUpdate]{}, notFound(err, "project")
	}
	args := []any{org.ID, projectID}
	where := "pu.org_id = $1 AND pu.project_id = $2"
	if f.Cursor != nil {
		args = append(args, f.Cursor.At, f.Cursor.ID)
		where += " AND (pu.created_at, pu.id) < ($3, $4)"
	}
	args = append(args, f.Limit+1)
	rows, err := s.pool.Query(ctx, projectUpdateSelect+"WHERE "+where+
		fmt.Sprintf(" ORDER BY pu.created_at DESC, pu.id DESC LIMIT $%d", len(args)), args...)
	if err != nil {
		return httpx.Page[ProjectUpdate]{}, fmt.Errorf("list project updates: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProjectUpdate, error) { return scanProjectUpdate(r) })
	if err != nil {
		return httpx.Page[ProjectUpdate]{}, fmt.Errorf("scan project updates: %w", err)
	}
	ids := make([]uuid.UUID, 0, len(items))
	for _, u := range items {
		ids = append(ids, u.ID)
	}
	set, err := loadReactions(ctx, s.q, org.ID, nil, nil, ids)
	if err != nil {
		return httpx.Page[ProjectUpdate]{}, err
	}
	for i := range items {
		items[i].Reactions = set.forUpdate(items[i].ID)
	}
	return pageOf(items, f.Limit, "project_updates", func(u ProjectUpdate) (time.Time, uuid.UUID) { return u.CreatedAt, u.ID }), nil
}

// EditProjectUpdateInput is the PATCH /projects/{project}/updates/{update}
// body. Absent fields are left alone.
type EditProjectUpdateInput struct {
	Health *string `json:"health"`
	Body   *string `json:"body"`
}

func forbiddenUpdate(msg string) error {
	return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "%s", msg)
}

// EditProjectUpdate changes the health or the body of an update. Only its
// author may (T71 #1). A change that alters nothing writes nothing and emits
// nothing; otherwise edited_at is set and project_update.updated (ids and the
// changed field names, never the text) is the last statement.
func (s *Service) EditProjectUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, projectID, id uuid.UUID, in EditProjectUpdateInput) (ProjectUpdate, error) {
	if in.Health == nil && in.Body == nil {
		return ProjectUpdate{}, httpx.Invalid("health or body is required")
	}
	if in.Health != nil && !slices.Contains(projectUpdateHealths, *in.Health) {
		return ProjectUpdate{}, httpx.Invalid("health must be one of %s", strings.Join(projectUpdateHealths, ", "))
	}
	if in.Body != nil {
		if err := validateUpdateBody(*in.Body, maxProjectUpdateBodyRunes); err != nil {
			return ProjectUpdate{}, err
		}
	}
	scopeAll, scopeIDs := org.Access.Args()
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return notFound(err, "project")
		}
		cur, err := q.GetProjectUpdateForUpdate(ctx, dbq.GetProjectUpdateForUpdateParams{OrgID: org.ID, ProjectID: projectID, ID: id})
		if err != nil {
			return notFound(err, "project update")
		}
		if cur.AuthorID == nil || *cur.AuthorID != p.UserID {
			return forbiddenUpdate("only the author of a project update can edit it")
		}
		health, body := cur.Health, cur.Body
		changes := []string{}
		if in.Health != nil && *in.Health != health {
			health = *in.Health
			changes = append(changes, "health")
		}
		if in.Body != nil && *in.Body != body {
			body = *in.Body
			changes = append(changes, "body")
		}
		if len(changes) == 0 {
			return nil
		}
		now := s.now()
		if err := q.EditProjectUpdate(ctx, dbq.EditProjectUpdateParams{OrgID: org.ID, ProjectID: projectID, ID: id,
			Health: health, Body: body, EditedAt: &now, HealthChanged: slices.Contains(changes, "health")}); err != nil {
			return fmt.Errorf("edit project update: %w", err)
		}
		scope, err := projectEventScope(ctx, q, org.ID, projectID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectUpdateEdited, EntityType: "project_update", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "projectId": projectID, "changes": changes}}, scope)
		return err
	})
	if err != nil {
		return ProjectUpdate{}, err
	}
	return s.GetProjectUpdate(ctx, org, projectID, id)
}

// DeleteProjectUpdate removes an update and its reactions. The author may, and
// so may an org admin with an admin-scoped token (T71 #2, as for a comment).
// project_update.deleted holds ids only.
func (s *Service) DeleteProjectUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, projectID, id uuid.UUID) error {
	scopeAll, scopeIDs := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: scopeAll, TeamIds: scopeIDs}); err != nil {
			return notFound(err, "project")
		}
		cur, err := q.GetProjectUpdateForUpdate(ctx, dbq.GetProjectUpdateForUpdateParams{OrgID: org.ID, ProjectID: projectID, ID: id})
		if err != nil {
			return notFound(err, "project update")
		}
		moderator := org.Role == "admin" && p.HasScope(auth.ScopeAdmin)
		if !moderator && (cur.AuthorID == nil || *cur.AuthorID != p.UserID) {
			return forbiddenUpdate("only the author of a project update, or an org admin with an admin-scoped token, can delete it")
		}
		if err := q.DeleteProjectUpdate(ctx, dbq.DeleteProjectUpdateParams{OrgID: org.ID, ProjectID: projectID, ID: id}); err != nil {
			return fmt.Errorf("delete project update: %w", err)
		}
		scope, err := projectEventScope(ctx, q, org.ID, projectID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectUpdateDeleted, EntityType: "project_update", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "projectId": projectID}}, scope)
		return err
	})
}
