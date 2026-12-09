package tracker

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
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

// Initiative updates (LAUN-272, docs/internal/decisions-T136-initiative-updates.md):
// a status post with a health word on an initiative, following the project
// update rules (T30, T71). Visibility is the initiative's (T99 #12): a hidden
// initiative is 404 on every route. The health of an initiative is the health
// of its latest update.

const maxInitiativeUpdateBodyRunes = 50_000

// InitiativeUpdate is one posted update.
type InitiativeUpdate struct {
	ID           uuid.UUID  `json:"id"`
	InitiativeID uuid.UUID  `json:"initiativeId"`
	Author       *UserRef   `json:"author"`
	Health       string     `json:"health"`
	Body         string     `json:"body"`
	CreatedAt    time.Time  `json:"createdAt"`
	EditedAt     *time.Time `json:"editedAt"`
	// EditedHealthChanged is true once an edit changed the health word.
	EditedHealthChanged bool `json:"editedHealthChanged"`
}

// CreateInitiativeUpdateInput is the POST /initiatives/{initiative}/updates body.
type CreateInitiativeUpdateInput struct {
	Health string `json:"health"`
	Body   string `json:"body"`
}

// EditInitiativeUpdateInput is the PATCH body. Absent fields are left alone.
type EditInitiativeUpdateInput struct {
	Health *string `json:"health"`
	Body   *string `json:"body"`
}

const initiativeUpdateSelect = `/* scope: resolved */ SELECT iu.id, iu.initiative_id, iu.health, iu.body, iu.created_at, iu.edited_at, iu.edited_health_changed, u.id, u.username, u.name
	FROM initiative_updates iu LEFT JOIN users u ON u.id = iu.author_id `

func scanInitiativeUpdate(row pgx.Row) (InitiativeUpdate, error) {
	var iu InitiativeUpdate
	var uid *uuid.UUID
	var un, nm *string
	if err := row.Scan(&iu.ID, &iu.InitiativeID, &iu.Health, &iu.Body, &iu.CreatedAt, &iu.EditedAt, &iu.EditedHealthChanged, &uid, &un, &nm); err != nil {
		return InitiativeUpdate{}, err
	}
	iu.Author = userRef(uid, un, nm)
	return iu, nil
}

// initiativeLead is the visibility check and the event scope in one read: the
// lead team of an initiative the caller sees (nil: org-level), else 404.
func initiativeLead(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID) (*uuid.UUID, error) {
	team, _, err := initiativeLeadState(ctx, q, org, id)
	return team, err
}

// initiativeLeadState is initiativeLead plus whether the initiative is archived.
func initiativeLeadState(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID) (*uuid.UUID, bool, error) {
	all, ids := org.Access.Args()
	row, err := q.InitiativeVisibleTeam(ctx, dbq.InitiativeVisibleTeamParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, false, notFound(err, "initiative")
	}
	return row.TeamID, row.ArchivedAt != nil, nil
}

// initiativeLeadWritable is the check of a write: the initiative is visible (404
// otherwise) and not archived (409: an archived initiative is read-only, so
// its updates are too; restore it first, as T80 #20 for an issue; T136 #9).
func initiativeLeadWritable(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID) (*uuid.UUID, error) {
	team, archived, err := initiativeLeadState(ctx, q, org, id)
	if err != nil {
		return nil, err
	}
	if archived {
		return nil, httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the initiative is archived: restore it first")
	}
	return team, nil
}

func validateInitiativeUpdateHealth(h string) error {
	if !slices.Contains(projectUpdateHealths, h) {
		return httpx.Invalid("health must be one of %s", strings.Join(projectUpdateHealths, ", "))
	}
	return nil
}

// CreateInitiativeUpdate posts an update. Ids and the health word go in the
// event, never the body; the event is the last statement.
func (s *Service) CreateInitiativeUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, initiativeID uuid.UUID, in CreateInitiativeUpdateInput) (InitiativeUpdate, error) {
	if err := validateInitiativeUpdateHealth(in.Health); err != nil {
		return InitiativeUpdate{}, err
	}
	if err := validateUpdateBody(in.Body, maxInitiativeUpdateBodyRunes); err != nil {
		return InitiativeUpdate{}, err
	}
	var id uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		team, err := initiativeLeadWritable(ctx, q, org, initiativeID)
		if err != nil {
			return err
		}
		row, err := q.InsertInitiativeUpdate(ctx, dbq.InsertInitiativeUpdateParams{OrgID: org.ID, InitiativeID: initiativeID,
			AuthorID: &p.UserID, Health: in.Health, Body: in.Body})
		if err != nil {
			return fmt.Errorf("insert initiative update: %w", err)
		}
		id = row.ID
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeUpdateCreated, EntityType: "initiative_update", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "initiativeId": initiativeID, "health": in.Health}}, initiativeEventScope(team))
		return err
	})
	if err != nil {
		return InitiativeUpdate{}, err
	}
	return scanInitiativeUpdate(s.pool.QueryRow(ctx, initiativeUpdateSelect+"WHERE iu.org_id = $1 AND iu.id = $2", org.ID, id))
}

// GetInitiativeUpdate reads one update; the initiative is checked first.
func (s *Service) GetInitiativeUpdate(ctx context.Context, org *auth.Org, initiativeID, id uuid.UUID) (InitiativeUpdate, error) {
	if _, err := initiativeLead(ctx, s.q, org, initiativeID); err != nil {
		return InitiativeUpdate{}, err
	}
	iu, err := scanInitiativeUpdate(s.pool.QueryRow(ctx,
		initiativeUpdateSelect+"WHERE iu.org_id = $1 AND iu.initiative_id = $2 AND iu.id = $3", org.ID, initiativeID, id))
	return iu, notFound(err, "initiative update")
}

// InitiativeUpdateFilter is a parsed GET /initiatives/{initiative}/updates query.
type InitiativeUpdateFilter struct{ listQuery }

// ParseInitiativeUpdateFilter validates the query string (limit and cursor).
func ParseInitiativeUpdateFilter(v url.Values) (InitiativeUpdateFilter, error) {
	if v.Has("includeArchived") {
		return InitiativeUpdateFilter{}, httpx.Invalid("unknown query parameter %q", "includeArchived")
	}
	lq, err := parseListQuery(v, "initiative_updates")
	return InitiativeUpdateFilter{lq}, err
}

// ListInitiativeUpdates returns one keyset page, newest first. A hidden
// initiative is 404.
func (s *Service) ListInitiativeUpdates(ctx context.Context, org *auth.Org, initiativeID uuid.UUID, f InitiativeUpdateFilter) (httpx.Page[InitiativeUpdate], error) {
	if _, err := initiativeLead(ctx, s.q, org, initiativeID); err != nil {
		return httpx.Page[InitiativeUpdate]{}, err
	}
	args := []any{org.ID, initiativeID}
	where := "iu.org_id = $1 AND iu.initiative_id = $2"
	if f.Cursor != nil {
		args = append(args, f.Cursor.At, f.Cursor.ID)
		where += " AND (iu.created_at, iu.id) < ($3, $4)"
	}
	args = append(args, f.Limit+1)
	rows, err := s.pool.Query(ctx, initiativeUpdateSelect+"WHERE "+where+
		fmt.Sprintf(" ORDER BY iu.created_at DESC, iu.id DESC LIMIT $%d", len(args)), args...)
	if err != nil {
		return httpx.Page[InitiativeUpdate]{}, fmt.Errorf("list initiative updates: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (InitiativeUpdate, error) { return scanInitiativeUpdate(r) })
	if err != nil {
		return httpx.Page[InitiativeUpdate]{}, fmt.Errorf("scan initiative updates: %w", err)
	}
	return pageOf(items, f.Limit, "initiative_updates", func(u InitiativeUpdate) (time.Time, uuid.UUID) { return u.CreatedAt, u.ID }), nil
}

// EditInitiativeUpdate changes the health or the body. Only the author may. A
// change that alters nothing writes and emits nothing; otherwise
// initiative_update.updated (ids and changed field names) is the last statement.
func (s *Service) EditInitiativeUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, initiativeID, id uuid.UUID, in EditInitiativeUpdateInput) (InitiativeUpdate, error) {
	if in.Health == nil && in.Body == nil {
		return InitiativeUpdate{}, httpx.Invalid("health or body is required")
	}
	if in.Health != nil {
		if err := validateInitiativeUpdateHealth(*in.Health); err != nil {
			return InitiativeUpdate{}, err
		}
	}
	if in.Body != nil {
		if err := validateUpdateBody(*in.Body, maxInitiativeUpdateBodyRunes); err != nil {
			return InitiativeUpdate{}, err
		}
	}
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		team, err := initiativeLeadWritable(ctx, q, org, initiativeID)
		if err != nil {
			return err
		}
		cur, err := q.GetInitiativeUpdateForUpdate(ctx, dbq.GetInitiativeUpdateForUpdateParams{OrgID: org.ID, InitiativeID: initiativeID, ID: id})
		if err != nil {
			return notFound(err, "initiative update")
		}
		if cur.AuthorID == nil || *cur.AuthorID != p.UserID {
			return forbiddenUpdate("only the author of an initiative update can edit it")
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
		if err := q.EditInitiativeUpdate(ctx, dbq.EditInitiativeUpdateParams{OrgID: org.ID, InitiativeID: initiativeID, ID: id,
			Health: health, Body: body, EditedAt: &now, HealthChanged: slices.Contains(changes, "health")}); err != nil {
			return fmt.Errorf("edit initiative update: %w", err)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeUpdateEdited, EntityType: "initiative_update", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "initiativeId": initiativeID, "changes": changes}}, initiativeEventScope(team))
		return err
	})
	if err != nil {
		return InitiativeUpdate{}, err
	}
	return s.GetInitiativeUpdate(ctx, org, initiativeID, id)
}

// DeleteInitiativeUpdate removes an update. The author may, and so may an org
// admin with an admin-scoped token (as T71 #2). The event holds ids only.
func (s *Service) DeleteInitiativeUpdate(ctx context.Context, org *auth.Org, p *auth.Principal, initiativeID, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		team, err := initiativeLeadWritable(ctx, q, org, initiativeID)
		if err != nil {
			return err
		}
		cur, err := q.GetInitiativeUpdateForUpdate(ctx, dbq.GetInitiativeUpdateForUpdateParams{OrgID: org.ID, InitiativeID: initiativeID, ID: id})
		if err != nil {
			return notFound(err, "initiative update")
		}
		moderator := org.Role == "admin" && p.HasScope(auth.ScopeAdmin)
		if !moderator && (cur.AuthorID == nil || *cur.AuthorID != p.UserID) {
			return forbiddenUpdate("only the author of an initiative update, or an org admin with an admin-scoped token, can delete it")
		}
		if err := q.DeleteInitiativeUpdate(ctx, dbq.DeleteInitiativeUpdateParams{OrgID: org.ID, InitiativeID: initiativeID, ID: id}); err != nil {
			return fmt.Errorf("delete initiative update: %w", err)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeUpdateDeleted, EntityType: "initiative_update", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "initiativeId": initiativeID}}, initiativeEventScope(team))
		return err
	})
}
