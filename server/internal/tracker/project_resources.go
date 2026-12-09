package tracker

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Project resources (LAUN-276, decisions-T69): external links on a project.
// The server only stores them. It never fetches a URL (no preview, no
// netguard: LAUN-319 is the preview ticket).

const (
	// MaxProjectResources is the cap per project.
	MaxProjectResources   = 20
	maxResourceLabelRunes = 100
	projectResourceNoun   = "project resource"
	projectResourceEntity = "project_resource"
)

// ProjectResource is one link on a project.
type ProjectResource struct {
	ID        uuid.UUID `json:"id"`
	ProjectID uuid.UUID `json:"projectId"`
	Label     string    `json:"label"`
	URL       string    `json:"url"`
	SortOrder int       `json:"sortOrder"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// CreateProjectResourceInput is the POST body.
type CreateProjectResourceInput struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

// UpdateProjectResourceInput is the PATCH body; an absent field is kept.
type UpdateProjectResourceInput struct {
	Label *string `json:"label"`
	URL   *string `json:"url"`
}

// ReorderProjectResourcesInput is the PUT .../resources/order body: every
// resource id of the project, in the new order.
type ReorderProjectResourcesInput struct {
	IDs []uuid.UUID `json:"ids"`
}

func projectResourceOf(r dbq.ProjectResource) ProjectResource {
	return ProjectResource{ID: r.ID, ProjectID: r.ProjectID, Label: r.Label, URL: r.Url,
		SortOrder: int(r.SortOrder), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func validateResourceLabel(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	if t == "" || utf8.RuneCountInString(t) > maxResourceLabelRunes || !utf8.ValidString(t) || hasControl(t) || hasInvisibleFormat(t) {
		return "", httpx.Invalid("label must be 1 to %d characters, with no control or invisible formatting characters", maxResourceLabelRunes)
	}
	return t, nil
}

// hasInvisibleFormat reports a character that can hide or reorder text: unicode
// category Cf (bidi overrides and isolates, zero-width characters, the byte
// order mark, soft hyphen) and the line and paragraph separators (Zl, Zp).
// hasControl covers Cc only, so "Design <RLO>gpj.exe" passed it. The link
// attachment rule is left as it was (T69 #15).
func hasInvisibleFormat(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool {
		return unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Zl, r) || unicode.Is(unicode.Zp, r)
	})
}

// validateResourceURL trims, then applies the link rule shared with link
// attachments (absolute http(s), no user info, at most 2048 bytes) and adds:
// a non-empty hostname (so http://:80/ fails), no whitespace anywhere, and no
// invisible formatting character. The attachment rule is unchanged.
func validateResourceURL(raw string) (string, error) {
	t := strings.TrimSpace(raw)
	v, err := validateLinkURL(t)
	if err != nil {
		return "", err
	}
	u, perr := url.Parse(v)
	if perr != nil || u.Hostname() == "" || !utf8.ValidString(v) || hasInvisibleFormat(v) ||
		strings.ContainsFunc(v, unicode.IsSpace) {
		return "", httpx.Invalid("url must be an absolute http or https URL with a host, at most 2048 bytes, with no user info, spaces or invisible characters")
	}
	return v, nil
}

func (s *Service) projectVisible(ctx context.Context, q *dbq.Queries, org *auth.Org, projectID uuid.UUID) error {
	all, ids := org.Access.Args()
	_, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: ids})
	return notFound(err, "project")
}

// ListProjectResources returns the project's links in order. Not paged: the
// cap is 20.
func (s *Service) ListProjectResources(ctx context.Context, org *auth.Org, projectID uuid.UUID) ([]ProjectResource, error) {
	if err := s.projectVisible(ctx, s.q, org, projectID); err != nil {
		return nil, err
	}
	rows, err := s.q.ListProjectResources(ctx, dbq.ListProjectResourcesParams{OrgID: org.ID, ProjectID: projectID})
	if err != nil {
		return nil, fmt.Errorf("list project resources: %w", err)
	}
	out := make([]ProjectResource, 0, len(rows))
	for _, r := range rows {
		out = append(out, projectResourceOf(r))
	}
	return out, nil
}

// CreateProjectResource appends a link. The event is the last statement.
func (s *Service) CreateProjectResource(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, in CreateProjectResourceInput) (ProjectResource, error) {
	label, err := validateResourceLabel(in.Label)
	if err != nil {
		return ProjectResource{}, err
	}
	u, err := validateResourceURL(in.URL)
	if err != nil {
		return ProjectResource{}, err
	}
	var out ProjectResource
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.projectVisible(ctx, q, org, projectID); err != nil {
			return err
		}
		if _, err := q.LockProjectForResources(ctx, dbq.LockProjectForResourcesParams{OrgID: org.ID, ID: projectID}); err != nil {
			return notFound(err, "project")
		}
		n, err := q.CountProjectResources(ctx, dbq.CountProjectResourcesParams{OrgID: org.ID, ProjectID: projectID})
		if err != nil {
			return fmt.Errorf("count project resources: %w", err)
		}
		if n >= MaxProjectResources {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "a project holds at most %d resources", MaxProjectResources)
		}
		row, err := q.InsertProjectResource(ctx, dbq.InsertProjectResourceParams{OrgID: org.ID, ProjectID: projectID,
			Label: label, Url: u, CreatedBy: &p.UserID})
		if err != nil {
			return fmt.Errorf("insert project resource: %w", err)
		}
		out = projectResourceOf(row)
		return s.emitProjectResource(ctx, q, org.ID, p, events.ProjectResourceCreated, projectResourceEntity, row.ID, projectID)
	})
	return out, err
}

// UpdateProjectResource changes the label and/or the URL.
func (s *Service) UpdateProjectResource(ctx context.Context, org *auth.Org, p *auth.Principal, projectID, id uuid.UUID, in UpdateProjectResourceInput) (ProjectResource, error) {
	var label, u *string
	if in.Label != nil {
		l, err := validateResourceLabel(*in.Label)
		if err != nil {
			return ProjectResource{}, err
		}
		label = &l
	}
	if in.URL != nil {
		v, err := validateResourceURL(*in.URL)
		if err != nil {
			return ProjectResource{}, err
		}
		u = &v
	}
	if label == nil && u == nil {
		return ProjectResource{}, httpx.Invalid("label or url is required")
	}
	var out ProjectResource
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.projectVisible(ctx, q, org, projectID); err != nil {
			return err
		}
		row, err := q.UpdateProjectResource(ctx, dbq.UpdateProjectResourceParams{OrgID: org.ID, ProjectID: projectID, ID: id, Label: label, Url: u})
		if err != nil {
			return notFound(err, projectResourceNoun)
		}
		out = projectResourceOf(row)
		return s.emitProjectResource(ctx, q, org.ID, p, events.ProjectResourceUpdated, projectResourceEntity, id, projectID)
	})
	return out, err
}

// DeleteProjectResource removes one link.
func (s *Service) DeleteProjectResource(ctx context.Context, org *auth.Org, p *auth.Principal, projectID, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.projectVisible(ctx, q, org, projectID); err != nil {
			return err
		}
		if _, err := q.DeleteProjectResource(ctx, dbq.DeleteProjectResourceParams{OrgID: org.ID, ProjectID: projectID, ID: id}); err != nil {
			return notFound(err, projectResourceNoun)
		}
		return s.emitProjectResource(ctx, q, org.ID, p, events.ProjectResourceDeleted, projectResourceEntity, id, projectID)
	})
}

// ReorderProjectResources sets the order: ids must be exactly the project's
// resource ids (no missing, no extra, no repeat). A PUT of the whole order, so
// a repeat changes nothing more.
func (s *Service) ReorderProjectResources(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, in ReorderProjectResourcesInput) ([]ProjectResource, error) {
	var out []ProjectResource
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.projectVisible(ctx, q, org, projectID); err != nil {
			return err
		}
		if _, err := q.LockProjectForResources(ctx, dbq.LockProjectForResourcesParams{OrgID: org.ID, ID: projectID}); err != nil {
			return notFound(err, "project")
		}
		rows, err := q.ListProjectResources(ctx, dbq.ListProjectResourcesParams{OrgID: org.ID, ProjectID: projectID})
		if err != nil {
			return fmt.Errorf("list project resources: %w", err)
		}
		have := make([]uuid.UUID, 0, len(rows))
		for _, r := range rows {
			have = append(have, r.ID)
		}
		want := slices.Clone(in.IDs)
		less := func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) }
		slices.SortFunc(have, less)
		slices.SortFunc(want, less)
		if !slices.Equal(have, want) {
			return httpx.Invalid("ids must list every resource of the project exactly once")
		}
		for i, id := range in.IDs {
			if err := q.SetProjectResourceOrder(ctx, dbq.SetProjectResourceOrderParams{OrgID: org.ID, ProjectID: projectID, ID: id, SortOrder: int32(i)}); err != nil {
				return fmt.Errorf("set project resource order: %w", err)
			}
		}
		rows, err = q.ListProjectResources(ctx, dbq.ListProjectResourcesParams{OrgID: org.ID, ProjectID: projectID})
		if err != nil {
			return fmt.Errorf("list project resources: %w", err)
		}
		out = make([]ProjectResource, 0, len(rows))
		for _, r := range rows {
			out = append(out, projectResourceOf(r))
		}
		return s.emitProjectResource(ctx, q, org.ID, p, events.ProjectResourceReordered, "project", projectID, projectID)
	})
	return out, err
}

// emitProjectResource is the LAST statement of every write: ids only, never
// the URL or the label. Scope is the project's.
func (s *Service) emitProjectResource(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, p *auth.Principal, typ, entityType string, entityID, projectID uuid.UUID) error {
	scope, err := projectEventScope(ctx, q, orgID, projectID)
	if err != nil {
		return err
	}
	payload := map[string]any{"projectId": projectID}
	if entityType == projectResourceEntity {
		payload["id"] = entityID
	}
	_, err = events.Emit(ctx, q, orgID, events.Event{Type: typ, EntityType: entityType, EntityID: entityID,
		ActorID: &p.UserID, Payload: payload}, scope)
	return err
}
