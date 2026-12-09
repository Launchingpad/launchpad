package tracker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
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
	"devops/internal/viewdisplay"
)

// Saved issue views (LAUN-253, decisions-T58-views.md). A view is a name and a
// versioned JSON config of the remembered-view object. It holds no issue: the
// web re-runs the filters as the viewer, so team access (T20) always applies.

const (
	// SavedViewVersion is the one config version the server accepts today. A
	// later version (typed filters LAUN-288, display options LAUN-289) adds a
	// number and a migration of the stored blobs.
	SavedViewVersion = 1
	// maxSavedViewsPerMember caps the views one member owns in an org.
	maxSavedViewsPerMember = 200
	maxViewNameRunes       = 100
	maxViewDescRunes       = 2000
	maxViewConfigBytes     = 32 * 1024

	ViewScopePersonal  = "personal"
	ViewScopeWorkspace = "workspace"
)

var (
	viewLayouts  = map[string]bool{"list": true, "board": true}
	viewSorts    = map[string]bool{"updated": true, "created": true, "priority": true, "manual": true}
	viewGroupBys = map[string]bool{"state": true, "assignee": true, "priority": true, "label": true, "project": true}
)

// SavedViewConfig is the stored blob. filters is opaque to the server (an
// object); the display keys belong to a personal view only: a workspace view
// keeps filters only, so the server drops the rest.
type SavedViewConfig struct {
	Version       int             `json:"version"`
	Filters       json.RawMessage `json:"filters,omitempty"`
	Layout        string          `json:"layout,omitempty"`
	Sort          string          `json:"sort,omitempty"`
	GroupBy       string          `json:"groupBy,omitempty"`
	HideEmpty     bool            `json:"hideEmpty,omitempty"`
	HiddenColumns []string        `json:"hiddenColumns,omitempty"`
	// Display is the display options of the page (LAUN-365). A personal view only. Read strictly: an
	// unknown key or value is 400. Version 1 holds it as an optional key, so no config version changes.
	Display json.RawMessage `json:"display,omitempty"`
}

// SavedView is one view as the API shows it.
type SavedView struct {
	ID          uuid.UUID       `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Scope       string          `json:"scope"`
	OwnerID     uuid.UUID       `json:"ownerId"`
	Config      SavedViewConfig `json:"config"`
	// CanEdit says whether the caller may change or delete the view.
	CanEdit   bool      `json:"canEdit"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// SavedViewList is the list answer.
type SavedViewList struct {
	Items []SavedView `json:"items"`
}

// SavedViewInput is the POST body.
type SavedViewInput struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Scope       string          `json:"scope"`
	Config      SavedViewConfig `json:"config"`
}

// SavedViewPatch is the PATCH body: an absent field stays as it is.
type SavedViewPatch struct {
	Name        *string          `json:"name"`
	Description *string          `json:"description"`
	Scope       *string          `json:"scope"`
	Config      *SavedViewConfig `json:"config"`
}

func isOrgAdmin(org *auth.Org, p *auth.Principal) bool {
	return org.Role == "admin" && p.HasScope(auth.ScopeAdmin)
}

func canEditView(org *auth.Org, p *auth.Principal, scope string, owner uuid.UUID) bool {
	return owner == p.UserID || (scope == ViewScopeWorkspace && isOrgAdmin(org, p))
}

func viewRow(org *auth.Org, p *auth.Principal, r dbq.SavedView) (SavedView, error) {
	var cfg SavedViewConfig
	if err := json.Unmarshal(r.Config, &cfg); err != nil {
		return SavedView{}, fmt.Errorf("decode saved view config: %w", err)
	}
	return SavedView{ID: r.ID, Name: r.Name, Description: r.Description, Scope: r.Scope, OwnerID: r.OwnerID,
		Config: cfg, CanEdit: canEditView(org, p, r.Scope, r.OwnerID), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}, nil
}

// normalizeViewConfig checks the envelope and returns the blob to store.
func normalizeViewConfig(c SavedViewConfig, scope string) (SavedViewConfig, error) {
	if c.Version != SavedViewVersion {
		return c, httpx.Invalid("config.version must be %d", SavedViewVersion)
	}
	// Postgres text and jsonb cannot hold a NUL; refuse it as a 400, not a 500.
	if bytes.Contains(c.Filters, []byte(`\u0000`)) {
		return c, httpx.Invalid("config.filters must not hold a NUL character")
	}
	if len(c.Filters) > 0 {
		t := bytes.TrimSpace(c.Filters)
		if len(t) == 0 || t[0] != '{' {
			return c, httpx.Invalid("config.filters must be an object")
		}
	}
	if c.Layout != "" && !viewLayouts[c.Layout] {
		return c, httpx.Invalid("config.layout must be list or board")
	}
	if c.Sort != "" && !viewSorts[c.Sort] {
		return c, httpx.Invalid("config.sort must be updated, created, priority or manual")
	}
	if c.GroupBy != "" && !viewGroupBys[c.GroupBy] {
		return c, httpx.Invalid("config.groupBy must be state, assignee, priority, label or project")
	}
	if len(c.HiddenColumns) > 30 {
		return c, httpx.Invalid("config.hiddenColumns holds at most 30 entries")
	}
	for _, h := range c.HiddenColumns {
		if n := utf8.RuneCountInString(h); n < 1 || n > 120 || strings.ContainsAny(h, ",\x00") {
			return c, httpx.Invalid("config.hiddenColumns holds an invalid entry")
		}
	}
	if len(c.Display) > 0 {
		d, err := viewdisplay.Parse(c.Display)
		if err != nil {
			return c, err
		}
		if d.IsDefault() {
			c.Display = nil
		} else if c.Display, err = d.Marshal(); err != nil {
			return c, httpx.Invalid("config.display is not valid JSON")
		}
	}
	if scope == ViewScopeWorkspace {
		c = SavedViewConfig{Version: c.Version, Filters: c.Filters}
	}
	return c, nil
}

func normalizeViewName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("name must not hold a NUL character")
	}
	if n := utf8.RuneCountInString(v); n < 1 || n > maxViewNameRunes {
		return "", httpx.Invalid("name must be 1 to %d characters", maxViewNameRunes)
	}
	return v, nil
}

func normalizeViewDescription(v string) (string, error) {
	v = strings.TrimSpace(v)
	if strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("description must not hold a NUL character")
	}
	if utf8.RuneCountInString(v) > maxViewDescRunes {
		return "", httpx.Invalid("description must be at most %d characters", maxViewDescRunes)
	}
	return v, nil
}

func normalizeViewScope(v string) (string, error) {
	switch v {
	case "":
		return ViewScopePersonal, nil
	case ViewScopePersonal, ViewScopeWorkspace:
		return v, nil
	}
	return "", httpx.Invalid("scope must be personal or workspace")
}

func marshalViewConfig(c SavedViewConfig) ([]byte, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return nil, httpx.Invalid("config is not valid JSON")
	}
	// The database CHECK measures the jsonb text form, which adds a space after
	// every ":" and ",". Count those as if all were outside a string: an upper
	// bound, so the answer is a 400 and never a CHECK failure.
	bound := len(b) + bytes.Count(b, []byte(":")) + bytes.Count(b, []byte(","))
	if bound > maxViewConfigBytes {
		return nil, httpx.Invalid("config is larger than %d bytes", maxViewConfigBytes)
	}
	return b, nil
}

// ListSavedViews returns the caller's personal views and every workspace view.
func (s *Service) ListSavedViews(ctx context.Context, org *auth.Org, p *auth.Principal) (SavedViewList, error) {
	rows, err := s.q.ListSavedViews(ctx, dbq.ListSavedViewsParams{OrgID: org.ID, OwnerID: p.UserID})
	if err != nil {
		return SavedViewList{}, fmt.Errorf("list saved views: %w", err)
	}
	out := SavedViewList{Items: make([]SavedView, 0, len(rows))}
	for _, r := range rows {
		v, err := viewRow(org, p, r)
		if err != nil {
			return out, err
		}
		out.Items = append(out.Items, v)
	}
	return out, nil
}

// GetSavedView reads one view. Another member's personal view and another
// org's view are 404.
func (s *Service) GetSavedView(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) (SavedView, error) {
	r, err := s.q.GetSavedView(ctx, dbq.GetSavedViewParams{OrgID: org.ID, ID: id, OwnerID: p.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return SavedView{}, httpx.NotFound("view")
	}
	if err != nil {
		return SavedView{}, fmt.Errorf("get saved view: %w", err)
	}
	return viewRow(org, p, r)
}

func viewEvent(typ string, id uuid.UUID, actor uuid.UUID) events.Event {
	return events.Event{Type: typ, EntityType: "view", EntityID: id, ActorID: &actor, Payload: map[string]any{"id": id}}
}

// CreateSavedView makes a view owned by the caller. A workspace view emits
// view.created (the last statement); a personal one emits nothing.
func (s *Service) CreateSavedView(ctx context.Context, org *auth.Org, p *auth.Principal, in SavedViewInput) (SavedView, error) {
	name, err := normalizeViewName(in.Name)
	if err != nil {
		return SavedView{}, err
	}
	desc, err := normalizeViewDescription(in.Description)
	if err != nil {
		return SavedView{}, err
	}
	scope, err := normalizeViewScope(in.Scope)
	if err != nil {
		return SavedView{}, err
	}
	cfg, err := normalizeViewConfig(in.Config, scope)
	if err != nil {
		return SavedView{}, err
	}
	blob, err := marshalViewConfig(cfg)
	if err != nil {
		return SavedView{}, err
	}
	var row dbq.SavedView
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "saved_views:"+org.ID.String()+":"+p.UserID.String()); err != nil {
			return fmt.Errorf("lock saved views: %w", err)
		}
		n, err := q.CountSavedViews(ctx, dbq.CountSavedViewsParams{OrgID: org.ID, OwnerID: p.UserID})
		if err != nil {
			return fmt.Errorf("count saved views: %w", err)
		}
		if n >= maxSavedViewsPerMember {
			return httpx.Invalid("you can own at most %d views", maxSavedViewsPerMember)
		}
		r, err := q.InsertSavedView(ctx, dbq.InsertSavedViewParams{OrgID: org.ID, OwnerID: p.UserID, Scope: scope,
			Name: name, Description: desc, Version: int32(cfg.Version), Config: blob})
		if err != nil {
			return fmt.Errorf("insert saved view: %w", err)
		}
		row = r
		if scope == ViewScopeWorkspace {
			_, err = events.Emit(ctx, q, org.ID, viewEvent(events.ViewCreated, row.ID, p.UserID), events.ScopeOrg())
			return err
		}
		return nil
	})
	if err != nil {
		return SavedView{}, err
	}
	return viewRow(org, p, row)
}

// UpdateSavedView changes a view the caller may edit: the owner, or an org
// admin for a workspace view. Only the owner changes the scope.
func (s *Service) UpdateSavedView(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in SavedViewPatch) (SavedView, error) {
	var row dbq.SavedView
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetSavedViewForUpdate(ctx, dbq.GetSavedViewForUpdateParams{OrgID: org.ID, ID: id, OwnerID: p.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("view")
		}
		if err != nil {
			return fmt.Errorf("get saved view: %w", err)
		}
		if !canEditView(org, p, cur.Scope, cur.OwnerID) {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the owner or an org admin may change this view")
		}
		name, desc, scope := cur.Name, cur.Description, cur.Scope
		var cfg SavedViewConfig
		if err := json.Unmarshal(cur.Config, &cfg); err != nil {
			return fmt.Errorf("decode saved view config: %w", err)
		}
		if in.Name != nil {
			if name, err = normalizeViewName(*in.Name); err != nil {
				return err
			}
		}
		if in.Description != nil {
			if desc, err = normalizeViewDescription(*in.Description); err != nil {
				return err
			}
		}
		if in.Scope != nil {
			if *in.Scope == "" {
				return httpx.Invalid("scope must be personal or workspace")
			}
			ns, err := normalizeViewScope(*in.Scope)
			if err != nil {
				return err
			}
			if ns != scope && cur.OwnerID != p.UserID {
				return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the owner changes the scope of a view")
			}
			scope = ns
		}
		if in.Config != nil {
			cfg = *in.Config
		}
		if cfg, err = normalizeViewConfig(cfg, scope); err != nil {
			return err
		}
		blob, err := marshalViewConfig(cfg)
		if err != nil {
			return err
		}
		r, err := q.UpdateSavedView(ctx, dbq.UpdateSavedViewParams{OrgID: org.ID, ID: id, Scope: scope, Name: name,
			Description: desc, Version: int32(cfg.Version), Config: blob})
		if err != nil {
			return fmt.Errorf("update saved view: %w", err)
		}
		row = r
		// An org view that appears, changes or disappears is on the feed; a
		// personal view that stays personal is not.
		typ := ""
		switch {
		case cur.Scope == ViewScopePersonal && scope == ViewScopeWorkspace:
			typ = events.ViewCreated
		case cur.Scope == ViewScopeWorkspace && scope == ViewScopePersonal:
			typ = events.ViewDeleted
		case scope == ViewScopeWorkspace:
			typ = events.ViewUpdated
		}
		if typ == "" {
			return nil
		}
		_, err = events.Emit(ctx, q, org.ID, viewEvent(typ, id, p.UserID), events.ScopeOrg())
		return err
	})
	if err != nil {
		return SavedView{}, err
	}
	return viewRow(org, p, row)
}

// DeleteSavedView removes a view the caller may edit.
func (s *Service) DeleteSavedView(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.GetSavedViewForUpdate(ctx, dbq.GetSavedViewForUpdateParams{OrgID: org.ID, ID: id, OwnerID: p.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("view")
		}
		if err != nil {
			return fmt.Errorf("get saved view: %w", err)
		}
		if !canEditView(org, p, cur.Scope, cur.OwnerID) {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the owner or an org admin may delete this view")
		}
		if err := q.DeleteSavedView(ctx, dbq.DeleteSavedViewParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete saved view: %w", err)
		}
		if cur.Scope != ViewScopeWorkspace {
			return nil
		}
		_, err = events.Emit(ctx, q, org.ID, viewEvent(events.ViewDeleted, id, p.UserID), events.ScopeOrg())
		return err
	})
}
