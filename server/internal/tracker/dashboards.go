package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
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

// Dashboards (LAUN-305, decisions-T120-dashboards.md). A dashboard is a named
// page of widgets; a widget is a saved insight, the query string of
// GET /insights. The dashboard and the widgets hold queries only: never an
// issue, never a result. The web runs each widget as the viewer.

const (
	DashScopePersonal = "personal"
	DashScopeOrg      = "org"
	DashScopeTeam     = "team"

	maxDashboardsPerMember = 200
	maxDashboardWidgets    = 24
	maxDashNameRunes       = 100
	maxDashDescRunes       = 2000
	maxDashQueryBytes      = 2000
)

var widgetKinds = map[string]bool{"chart": true, "metric": true, "table": true}

// dashboardFilterKeys are the query parameters a dashboard filter may set: the
// filters of the issue list and the date ranges of insights, never the
// measure, slice, segment or any display parameter.
var dashboardFilterKeys = map[string]bool{
	"team": true, "product": true, "state": true, "stateType": true, "assignee": true, "createdBy": true,
	"label": true, "project": true, "cycle": true, "parent": true, "priority": true, "query": true,
	"createdAt": true, "updatedAt": true, "updatedBefore": true, "includeArchived": true, "archived": true,
	"subscriber": true, "involved": true, "blocked": true,
	"createdFrom": true, "createdTo": true, "completedFrom": true, "completedTo": true,
}

// orgDashboardRefused are the filters that name a team-owned row. An org
// dashboard is read by every member, so it may not carry such a reference: the
// stored text would tell a member who cannot see the team its key or the row's
// id (decisions-T120 #6).
var orgDashboardRefused = []string{"team", "product", "project", "cycle", "parent"}

// orgDashboardRefusedIDs are filters that take a name or an id; an id is refused
// (a state and a team label belong to one team).
var orgDashboardRefusedIDs = []string{"state", "label"}

// DashboardWidget is one saved insight on a dashboard. ResolvedQuery is Query
// with the dashboard filters (and, on a team dashboard, the team) applied: the
// query string the web sends to GET /insights.
type DashboardWidget struct {
	ID            uuid.UUID `json:"id"`
	Kind          string    `json:"kind"`
	Title         string    `json:"title"`
	Query         string    `json:"query"`
	ResolvedQuery string    `json:"resolvedQuery"`
	// ResolveError is true when the dashboard filters cannot be applied to this
	// widget (the stored text no longer parses together). ResolvedQuery is then
	// empty: a widget never runs unfiltered by mistake.
	ResolveError bool      `json:"resolveError"`
	Position     int       `json:"position"`
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Dashboard is one dashboard as the API shows it. Widgets is set by the single
// read only.
type Dashboard struct {
	ID          uuid.UUID         `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Scope       string            `json:"scope"`
	TeamID      *uuid.UUID        `json:"teamId"`
	Team        *string           `json:"team"`
	OwnerID     uuid.UUID         `json:"ownerId"`
	Filters     string            `json:"filters"`
	WidgetCount int               `json:"widgetCount"`
	CanEdit     bool              `json:"canEdit"`
	Widgets     []DashboardWidget `json:"widgets,omitempty"`
	CreatedAt   time.Time         `json:"createdAt"`
	UpdatedAt   time.Time         `json:"updatedAt"`
}

// DashboardList is the list answer.
type DashboardList struct {
	Items []Dashboard `json:"items"`
}

// DashboardInput is the POST body.
type DashboardInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Scope       string `json:"scope"`
	Team        string `json:"team"`
	Filters     string `json:"filters"`
}

// DashboardPatch is the PATCH body: an absent field stays as it is. Owner is a
// username; Team a key or id.
type DashboardPatch struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Scope       *string `json:"scope"`
	Team        *string `json:"team"`
	Filters     *string `json:"filters"`
	Owner       *string `json:"owner"`
}

// WidgetInput is the POST widget body.
type WidgetInput struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Query string `json:"query"`
}

// WidgetPatch is the PATCH widget body. Position is the new 0-based place.
type WidgetPatch struct {
	Kind     *string `json:"kind"`
	Title    *string `json:"title"`
	Query    *string `json:"query"`
	Position *int    `json:"position"`
}

func canEditDashboard(org *auth.Org, p *auth.Principal, scope string, owner uuid.UUID) bool {
	return owner == p.UserID || (scope != DashScopePersonal && isOrgAdmin(org, p))
}

func dashRowToDashboard(org *auth.Org, p *auth.Principal, id, owner uuid.UUID, scope string, teamID *uuid.UUID, teamKey *string,
	name, desc, filters string, widgets int32, created, updated time.Time) Dashboard {
	return Dashboard{ID: id, Name: name, Description: desc, Scope: scope, TeamID: teamID, Team: teamKey, OwnerID: owner,
		Filters: filters, WidgetCount: int(widgets), CanEdit: canEditDashboard(org, p, scope, owner),
		CreatedAt: created, UpdatedAt: updated}
}

func dashText(field, v string, min, max int) (string, error) {
	v = strings.TrimSpace(v)
	if strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("%s must not hold a NUL character", field)
	}
	if n := utf8.RuneCountInString(v); n < min || n > max {
		if min == 0 {
			return "", httpx.Invalid("%s must be at most %d characters", field, max)
		}
		return "", httpx.Invalid("%s must be %d to %d characters", field, min, max)
	}
	return v, nil
}

func dashScope(v string) (string, error) {
	switch v {
	case "":
		return DashScopePersonal, nil
	case DashScopePersonal, DashScopeOrg, DashScopeTeam:
		return v, nil
	}
	return "", httpx.Invalid("scope must be personal, org or team")
}

// parseStoredQuery reads a stored query string. The text is stored in the
// canonical (sorted, encoded) form.
func parseStoredQuery(field, raw string) (url.Values, error) {
	if strings.ContainsRune(raw, 0) {
		return nil, httpx.Invalid("%s must not hold a NUL character", field)
	}
	raw = strings.TrimPrefix(strings.TrimSpace(raw), "?")
	v, err := url.ParseQuery(raw)
	if err != nil {
		return nil, httpx.Invalid("%s is not a valid query string", field)
	}
	// One value per key: the insights query reads the first, and a second value
	// must not carry text the checks below never see.
	for k, vals := range v {
		if len(vals) > 1 {
			return nil, httpx.Invalid("%s: %q is given more than once", field, k)
		}
	}
	return v, nil
}

func encodeStoredQuery(field string, v url.Values) (string, error) {
	s := v.Encode()
	if len(s) > maxDashQueryBytes {
		return "", httpx.Invalid("%s is longer than %d bytes", field, maxDashQueryBytes)
	}
	return s, nil
}

// normalizeDashFilters checks a dashboard filter: filter parameters only, each
// value valid as the insights query reads it.
func (s *Service) normalizeDashFilters(raw string) (string, url.Values, error) {
	v, err := parseStoredQuery("filters", raw)
	if err != nil {
		return "", nil, err
	}
	for k := range v {
		if !dashboardFilterKeys[k] {
			return "", nil, httpx.Invalid("filters: %q is not a filter parameter", k)
		}
	}
	if _, err := ParseInsightsQuery(v, s.now()); err != nil {
		return "", nil, err
	}
	enc, err := encodeStoredQuery("filters", v)
	return enc, v, err
}

// normalizeWidgetQuery checks a widget query: exactly what GET /insights reads.
func (s *Service) normalizeWidgetQuery(raw string) (string, url.Values, error) {
	v, err := parseStoredQuery("query", raw)
	if err != nil {
		return "", nil, err
	}
	if _, err := ParseInsightsQuery(v, s.now()); err != nil {
		return "", nil, err
	}
	enc, err := encodeStoredQuery("query", v)
	return enc, v, err
}

// refuseOrgRefs: an org dashboard names no team-owned row (decisions-T120 #8).
// It checks EVERY value of a key. A guard against showing a hidden team's key or
// id in stored text, not an access control: the numbers follow the viewer.
func refuseOrgRefs(field string, v url.Values) error {
	for _, k := range orgDashboardRefused {
		for _, val := range v[k] {
			if strings.TrimSpace(val) != "" {
				return httpx.Invalid("%s: an org dashboard cannot filter by %s; make it a team dashboard", field, k)
			}
		}
	}
	// A state or a label may be named by id (an id belongs to one team).
	for _, k := range orgDashboardRefusedIDs {
		for _, val := range v[k] {
			for _, one := range splitList(val) {
				if _, err := uuid.Parse(one); err == nil {
					return httpx.Invalid("%s: an org dashboard cannot filter by a %s id; use its name or make a team dashboard", field, k)
				}
			}
		}
	}
	return nil
}

// resolveWidgetQuery applies the dashboard filters to a widget query: a key the
// dashboard sets replaces the widget's, and a team dashboard is always that
// team. The result is parsed, so a clash (a date range that ends before it
// starts) is an error here and not at run time.
func (s *Service) resolveWidgetQuery(widget, filters url.Values, teamKey *string) (string, error) {
	out := url.Values{}
	for k, vals := range widget {
		out[k] = append([]string(nil), vals...)
	}
	for k, vals := range filters {
		out[k] = append([]string(nil), vals...)
	}
	if teamKey != nil {
		out.Set("team", *teamKey)
	}
	if _, err := ParseInsightsQuery(out, s.now()); err != nil {
		return "", err
	}
	return out.Encode(), nil
}

func widgetFromRow(r dbq.DashboardWidget, resolved string) DashboardWidget {
	return DashboardWidget{ID: r.ID, Kind: r.Kind, Title: r.Title, Query: r.Query, ResolvedQuery: resolved,
		Position: int(r.Position), CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

func dashEvent(typ string, id, actor uuid.UUID) events.Event {
	return events.Event{Type: typ, EntityType: "dashboard", EntityID: id, ActorID: &actor, Payload: map[string]any{"id": id}}
}

// emitDash emits a dashboard event for a dashboard that is not personal. It is
// the last statement of the caller's transaction.
func emitDash(ctx context.Context, q *dbq.Queries, org *auth.Org, typ string, scope string, teamID *uuid.UUID, id, actor uuid.UUID) error {
	var sc events.Scope
	switch scope {
	case DashScopeOrg:
		sc = events.ScopeOrg()
	case DashScopeTeam:
		if teamID == nil {
			return errors.New("team dashboard without a team")
		}
		sc = events.ScopeTeams(*teamID)
	default:
		return nil
	}
	_, err := events.Emit(ctx, q, org.ID, dashEvent(typ, id, actor), sc)
	return err
}

// ListDashboards returns the dashboards the caller may read: their own
// personal ones, every org one and the team ones of the teams they see.
func (s *Service) ListDashboards(ctx context.Context, org *auth.Org, p *auth.Principal) (DashboardList, error) {
	all, ids := org.Access.Args()
	rows, err := s.q.ListDashboards(ctx, dbq.ListDashboardsParams{OrgID: org.ID, OwnerID: p.UserID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return DashboardList{}, fmt.Errorf("list dashboards: %w", err)
	}
	out := DashboardList{Items: make([]Dashboard, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, dashRowToDashboard(org, p, r.ID, r.OwnerID, r.Scope, r.TeamID, r.TeamKey, r.Name,
			r.Description, r.Filters, r.WidgetCount, r.CreatedAt, r.UpdatedAt))
	}
	return out, nil
}

// GetDashboard reads one dashboard with its widgets. Another member's personal
// dashboard, a dashboard of a team the caller cannot see and another org's
// dashboard are all 404.
func (s *Service) GetDashboard(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) (Dashboard, error) {
	return getDashboard(ctx, s, s.q, org, p, id)
}

func getDashboard(ctx context.Context, s *Service, q *dbq.Queries, org *auth.Org, p *auth.Principal, id uuid.UUID) (Dashboard, error) {
	all, ids := org.Access.Args()
	r, err := q.GetDashboard(ctx, dbq.GetDashboardParams{OrgID: org.ID, ID: id, OwnerID: p.UserID, AllTeams: all, TeamIds: ids})
	if errors.Is(err, pgx.ErrNoRows) {
		return Dashboard{}, httpx.NotFound("dashboard")
	}
	if err != nil {
		return Dashboard{}, fmt.Errorf("get dashboard: %w", err)
	}
	d := dashRowToDashboard(org, p, r.ID, r.OwnerID, r.Scope, r.TeamID, r.TeamKey, r.Name, r.Description, r.Filters,
		r.WidgetCount, r.CreatedAt, r.UpdatedAt)
	ws, err := q.ListDashboardWidgets(ctx, dbq.ListDashboardWidgetsParams{OrgID: org.ID, DashboardID: id})
	if err != nil {
		return Dashboard{}, fmt.Errorf("list dashboard widgets: %w", err)
	}
	d.Widgets = make([]DashboardWidget, 0, len(ws))
	fv, _ := url.ParseQuery(r.Filters)
	for _, w := range ws {
		wv, _ := url.ParseQuery(w.Query)
		res, err := s.resolveWidgetQuery(wv, fv, r.TeamKey)
		wd := widgetFromRow(w, res)
		if err != nil {
			wd.ResolvedQuery, wd.ResolveError = "", true
		}
		d.Widgets = append(d.Widgets, wd)
	}
	return d, nil
}

// resolveDashTeam resolves a team the caller sees; a hidden or unknown team is
// the same 400.
func resolveDashTeam(ctx context.Context, q *dbq.Queries, org *auth.Org, ref string) (uuid.UUID, error) {
	t, err := resolveTeam(ctx, q, org, strings.TrimSpace(ref))
	if err != nil {
		return uuid.Nil, invalidRef(err, "unknown team %q", ref)
	}
	return t.ID, nil
}

// CreateDashboard makes a dashboard owned by the caller. An org or team
// dashboard emits dashboard.created (the last statement); a personal one emits
// nothing.
func (s *Service) CreateDashboard(ctx context.Context, org *auth.Org, p *auth.Principal, in DashboardInput) (Dashboard, error) {
	name, err := dashText("name", in.Name, 1, maxDashNameRunes)
	if err != nil {
		return Dashboard{}, err
	}
	desc, err := dashText("description", in.Description, 0, maxDashDescRunes)
	if err != nil {
		return Dashboard{}, err
	}
	scope, err := dashScope(in.Scope)
	if err != nil {
		return Dashboard{}, err
	}
	if (scope == DashScopeTeam) != (strings.TrimSpace(in.Team) != "") {
		return Dashboard{}, httpx.Invalid("team is required for a team dashboard and only for it")
	}
	filters, fv, err := s.normalizeDashFilters(in.Filters)
	if err != nil {
		return Dashboard{}, err
	}
	if scope == DashScopeOrg {
		if err := refuseOrgRefs("filters", fv); err != nil {
			return Dashboard{}, err
		}
	}
	var id uuid.UUID
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var teamID *uuid.UUID
		if scope == DashScopeTeam {
			t, err := resolveDashTeam(ctx, q, org, in.Team)
			if err != nil {
				return err
			}
			teamID = &t
		}
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "dashboards:"+org.ID.String()+":"+p.UserID.String()); err != nil {
			return fmt.Errorf("lock dashboards: %w", err)
		}
		n, err := q.CountDashboards(ctx, dbq.CountDashboardsParams{OrgID: org.ID, OwnerID: p.UserID})
		if err != nil {
			return fmt.Errorf("count dashboards: %w", err)
		}
		if n >= maxDashboardsPerMember {
			return httpx.Invalid("you can own at most %d dashboards", maxDashboardsPerMember)
		}
		id, err = q.InsertDashboard(ctx, dbq.InsertDashboardParams{OrgID: org.ID, OwnerID: p.UserID, Scope: scope,
			TeamID: teamID, Name: name, Description: desc, Filters: filters})
		if err != nil {
			return fmt.Errorf("insert dashboard: %w", err)
		}
		return emitDash(ctx, q, org, events.DashboardCreated, scope, teamID, id, p.UserID)
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.GetDashboard(ctx, org, p, id)
}

// lockEditableDashboard reads and locks a dashboard the caller may see and
// checks the caller may change it.
func lockEditableDashboard(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal, id uuid.UUID, what string) (dbq.LockDashboardRow, error) {
	all, ids := org.Access.Args()
	cur, err := q.LockDashboard(ctx, dbq.LockDashboardParams{OrgID: org.ID, ID: id, OwnerID: p.UserID, AllTeams: all, TeamIds: ids})
	if errors.Is(err, pgx.ErrNoRows) {
		return cur, httpx.NotFound("dashboard")
	}
	if err != nil {
		return cur, fmt.Errorf("get dashboard: %w", err)
	}
	if !canEditDashboard(org, p, cur.Scope, cur.OwnerID) {
		return cur, httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the owner or an org admin may %s this dashboard", what)
	}
	return cur, nil
}

// UpdateDashboard changes a dashboard the caller may edit: the owner, or an org
// admin for an org or team dashboard. Only the owner changes the scope.
func (s *Service) UpdateDashboard(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in DashboardPatch) (Dashboard, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := lockEditableDashboard(ctx, q, org, p, id, "change")
		if err != nil {
			return err
		}
		name, desc, scope, filters, owner, teamID := cur.Name, cur.Description, cur.Scope, cur.Filters, cur.OwnerID, cur.TeamID
		if in.Name != nil {
			if name, err = dashText("name", *in.Name, 1, maxDashNameRunes); err != nil {
				return err
			}
		}
		if in.Description != nil {
			if desc, err = dashText("description", *in.Description, 0, maxDashDescRunes); err != nil {
				return err
			}
		}
		if in.Scope != nil {
			ns, err := dashScope(*in.Scope)
			if err != nil || *in.Scope == "" {
				return httpx.Invalid("scope must be personal, org or team")
			}
			if ns != scope && cur.OwnerID != p.UserID {
				return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the owner changes the scope of a dashboard")
			}
			scope = ns
		}
		switch {
		case scope != DashScopeTeam:
			if in.Team != nil && strings.TrimSpace(*in.Team) != "" {
				return httpx.Invalid("team is only for a team dashboard")
			}
			teamID = nil
		case in.Team != nil && strings.TrimSpace(*in.Team) != "":
			t, err := resolveDashTeam(ctx, q, org, *in.Team)
			if err != nil {
				return err
			}
			if cur.TeamID == nil || *cur.TeamID != t {
				if cur.OwnerID != p.UserID {
					return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "only the owner moves a dashboard to another team")
				}
			}
			teamID = &t
		case teamID == nil:
			return httpx.Invalid("team is required for a team dashboard")
		}
		if in.Filters != nil {
			if filters, _, err = s.normalizeDashFilters(*in.Filters); err != nil {
				return err
			}
		}
		if in.Owner != nil {
			ref := strings.ToLower(strings.TrimSpace(*in.Owner))
			if ref == "me" {
				owner = p.UserID
			} else {
				m, err := q.GetOrgMemberByUsername(ctx, dbq.GetOrgMemberByUsernameParams{OrgID: org.ID, Username: ref})
				if err != nil || m.IsAgent {
					return invalidRefOr(err, "owner %q is not a member of this org", *in.Owner)
				}
				owner = m.ID
			}
		}
		if scope == DashScopePersonal && owner != cur.OwnerID {
			return httpx.Invalid("a personal dashboard cannot change owner; move it to org or team first")
		}
		if owner != cur.OwnerID {
			// The new owner keeps to the cap, and for a team dashboard sees the team.
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, "dashboards:"+org.ID.String()+":"+owner.String()); err != nil {
				return fmt.Errorf("lock dashboards: %w", err)
			}
			n, err := q.CountDashboards(ctx, dbq.CountDashboardsParams{OrgID: org.ID, OwnerID: owner})
			if err != nil {
				return fmt.Errorf("count dashboards: %w", err)
			}
			if n >= maxDashboardsPerMember {
				return httpx.Invalid("that member already owns %d dashboards", maxDashboardsPerMember)
			}
		}
		if scope == DashScopeTeam && teamID != nil && (owner != cur.OwnerID || cur.TeamID == nil || *cur.TeamID != *teamID) {
			ok, err := q.ListNotifyEligibleUsers(ctx, dbq.ListNotifyEligibleUsersParams{OrgID: org.ID, UserIds: []uuid.UUID{owner}, TeamID: *teamID})
			if err != nil {
				return fmt.Errorf("check owner team access: %w", err)
			}
			if len(ok) == 0 {
				return httpx.Invalid("the owner of a team dashboard must see the team")
			}
		}
		// The rules of the stored text follow the new scope and filters.
		fv, _ := url.ParseQuery(filters)
		if scope == DashScopeOrg && (in.Scope != nil || in.Filters != nil) {
			if err := refuseOrgRefs("filters", fv); err != nil {
				return err
			}
		}
		ws, err := q.LockDashboardWidgets(ctx, dbq.LockDashboardWidgetsParams{OrgID: org.ID, DashboardID: id})
		if err != nil {
			return fmt.Errorf("lock dashboard widgets: %w", err)
		}
		var teamKey *string
		if teamID != nil {
			t, err := resolveTeam(ctx, q, org, teamID.String())
			if err != nil {
				return invalidRef(err, "unknown team")
			}
			k := t.Key
			teamKey = &k
		}
		for _, w := range ws {
			wv, _ := url.ParseQuery(w.Query)
			if scope == DashScopeOrg && (in.Scope != nil) {
				if err := refuseOrgRefs("widget "+w.Title, wv); err != nil {
					return err
				}
			}
			if _, err := s.resolveWidgetQuery(wv, fv, teamKey); err != nil {
				return httpx.Invalid("widget %q: %v", w.Title, err)
			}
		}
		if err := q.UpdateDashboard(ctx, dbq.UpdateDashboardParams{OrgID: org.ID, ID: id, OwnerID: owner, Scope: scope,
			TeamID: teamID, Name: name, Description: desc, Filters: filters}); err != nil {
			return fmt.Errorf("update dashboard: %w", err)
		}
		// The feed: a dashboard that appears for others, changes or goes away.
		sameAudience := cur.Scope == scope && (teamID == nil) == (cur.TeamID == nil) && (teamID == nil || *teamID == *cur.TeamID)
		switch {
		case cur.Scope == DashScopePersonal && scope != DashScopePersonal:
			return emitDash(ctx, q, org, events.DashboardCreated, scope, teamID, id, p.UserID)
		case cur.Scope != DashScopePersonal && scope == DashScopePersonal:
			return emitDash(ctx, q, org, events.DashboardDeleted, cur.Scope, cur.TeamID, id, p.UserID)
		case !sameAudience:
			// Org to team, team to org or team A to team B: the old audience
			// loses the dashboard, the new one gains it (the last emit is the new).
			if err := emitDash(ctx, q, org, events.DashboardDeleted, cur.Scope, cur.TeamID, id, p.UserID); err != nil {
				return err
			}
			return emitDash(ctx, q, org, events.DashboardCreated, scope, teamID, id, p.UserID)
		default:
			return emitDash(ctx, q, org, events.DashboardUpdated, scope, teamID, id, p.UserID)
		}
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.GetDashboard(ctx, org, p, id)
}

// invalidRefOr is invalidRef that also answers 400 when err is nil (a found
// row that is refused, as an agent).
func invalidRefOr(err error, format string, args ...any) error {
	if err == nil {
		return httpx.Invalid(format, args...)
	}
	return invalidRef(err, format, args...)
}

// DeleteDashboard removes a dashboard the caller may edit, with its widgets.
func (s *Service) DeleteDashboard(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := lockEditableDashboard(ctx, q, org, p, id, "delete")
		if err != nil {
			return err
		}
		if err := q.DeleteDashboard(ctx, dbq.DeleteDashboardParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete dashboard: %w", err)
		}
		return emitDash(ctx, q, org, events.DashboardDeleted, cur.Scope, cur.TeamID, id, p.UserID)
	})
}

// widgetTeamKey is the team key of a team dashboard, for the resolved query.
func widgetTeamKey(ctx context.Context, q *dbq.Queries, org *auth.Org, cur dbq.LockDashboardRow) (*string, error) {
	if cur.TeamID == nil {
		return nil, nil
	}
	t, err := resolveTeam(ctx, q, org, cur.TeamID.String())
	if err != nil {
		return nil, notFound(err, "dashboard")
	}
	k := t.Key
	return &k, nil
}

// checkWidget validates a widget's kind, title and query against the
// dashboard it sits on and returns the stored query text.
func (s *Service) checkWidget(cur dbq.LockDashboardRow, teamKey *string, kind, title, query string) (string, string, string, error) {
	if !widgetKinds[kind] {
		return "", "", "", httpx.Invalid("kind must be chart, metric or table")
	}
	title, err := dashText("title", title, 1, maxDashNameRunes)
	if err != nil {
		return "", "", "", err
	}
	enc, wv, err := s.normalizeWidgetQuery(query)
	if err != nil {
		return "", "", "", err
	}
	if cur.Scope == DashScopeOrg {
		if err := refuseOrgRefs("query", wv); err != nil {
			return "", "", "", err
		}
	}
	fv, _ := url.ParseQuery(cur.Filters)
	if _, err := s.resolveWidgetQuery(wv, fv, teamKey); err != nil {
		return "", "", "", err
	}
	return kind, title, enc, nil
}

// AddDashboardWidget appends a widget (a saved insight) to a dashboard the
// caller may edit.
func (s *Service) AddDashboardWidget(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in WidgetInput) (Dashboard, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := lockEditableDashboard(ctx, q, org, p, id, "change")
		if err != nil {
			return err
		}
		tk, err := widgetTeamKey(ctx, q, org, cur)
		if err != nil {
			return err
		}
		kind, title, query, err := s.checkWidget(cur, tk, in.Kind, in.Title, in.Query)
		if err != nil {
			return err
		}
		ws, err := q.LockDashboardWidgets(ctx, dbq.LockDashboardWidgetsParams{OrgID: org.ID, DashboardID: id})
		if err != nil {
			return fmt.Errorf("lock dashboard widgets: %w", err)
		}
		if len(ws) >= maxDashboardWidgets {
			return httpx.Invalid("a dashboard holds at most %d widgets", maxDashboardWidgets)
		}
		if _, err := q.InsertDashboardWidget(ctx, dbq.InsertDashboardWidgetParams{OrgID: org.ID, DashboardID: id,
			Kind: kind, Title: title, Query: query, Position: int32(len(ws))}); err != nil {
			return fmt.Errorf("insert dashboard widget: %w", err)
		}
		return s.touchAndEmit(ctx, q, org, p, cur)
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.GetDashboard(ctx, org, p, id)
}

func (s *Service) touchAndEmit(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal, cur dbq.LockDashboardRow) error {
	if err := q.TouchDashboard(ctx, dbq.TouchDashboardParams{OrgID: org.ID, ID: cur.ID}); err != nil {
		return fmt.Errorf("touch dashboard: %w", err)
	}
	return emitDash(ctx, q, org, events.DashboardUpdated, cur.Scope, cur.TeamID, cur.ID, p.UserID)
}

// UpdateDashboardWidget changes a widget, or moves it (Position).
func (s *Service) UpdateDashboardWidget(ctx context.Context, org *auth.Org, p *auth.Principal, id, widget uuid.UUID, in WidgetPatch) (Dashboard, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := lockEditableDashboard(ctx, q, org, p, id, "change")
		if err != nil {
			return err
		}
		ws, err := q.LockDashboardWidgets(ctx, dbq.LockDashboardWidgetsParams{OrgID: org.ID, DashboardID: id})
		if err != nil {
			return fmt.Errorf("lock dashboard widgets: %w", err)
		}
		idx := -1
		for i, w := range ws {
			if w.ID == widget {
				idx = i
			}
		}
		if idx < 0 {
			return httpx.NotFound("widget")
		}
		w := ws[idx]
		kind, title, query := w.Kind, w.Title, w.Query
		if in.Kind != nil {
			kind = *in.Kind
		}
		if in.Title != nil {
			title = *in.Title
		}
		if in.Query != nil {
			query = *in.Query
		}
		tk, err := widgetTeamKey(ctx, q, org, cur)
		if err != nil {
			return err
		}
		if kind, title, query, err = s.checkWidget(cur, tk, kind, title, query); err != nil {
			return err
		}
		order := make([]dbq.DashboardWidget, 0, len(ws))
		for i, o := range ws {
			if i != idx {
				order = append(order, o)
			}
		}
		pos := idx
		if in.Position != nil {
			if *in.Position < 0 || *in.Position >= len(ws) {
				return httpx.Invalid("position must be 0 to %d", len(ws)-1)
			}
			pos = *in.Position
		}
		w.Kind, w.Title, w.Query = kind, title, query
		order = append(order[:pos], append([]dbq.DashboardWidget{w}, order[pos:]...)...)
		for i, o := range order {
			if o.ID != widget && int(o.Position) == i {
				continue
			}
			if err := q.UpdateDashboardWidget(ctx, dbq.UpdateDashboardWidgetParams{OrgID: org.ID, DashboardID: id, ID: o.ID,
				Kind: o.Kind, Title: o.Title, Query: o.Query, Position: int32(i)}); err != nil {
				return fmt.Errorf("update dashboard widget: %w", err)
			}
		}
		return s.touchAndEmit(ctx, q, org, p, cur)
	})
	if err != nil {
		return Dashboard{}, err
	}
	return s.GetDashboard(ctx, org, p, id)
}

// DeleteDashboardWidget removes a widget; the others close the gap.
func (s *Service) DeleteDashboardWidget(ctx context.Context, org *auth.Org, p *auth.Principal, id, widget uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := lockEditableDashboard(ctx, q, org, p, id, "change")
		if err != nil {
			return err
		}
		ws, err := q.LockDashboardWidgets(ctx, dbq.LockDashboardWidgetsParams{OrgID: org.ID, DashboardID: id})
		if err != nil {
			return fmt.Errorf("lock dashboard widgets: %w", err)
		}
		found, n := false, int32(0)
		for _, w := range ws {
			if w.ID == widget {
				found = true
				continue
			}
			if w.Position != n {
				if err := q.UpdateDashboardWidget(ctx, dbq.UpdateDashboardWidgetParams{OrgID: org.ID, DashboardID: id, ID: w.ID,
					Kind: w.Kind, Title: w.Title, Query: w.Query, Position: n}); err != nil {
					return fmt.Errorf("update dashboard widget: %w", err)
				}
			}
			n++
		}
		if !found {
			return httpx.NotFound("widget")
		}
		if err := q.DeleteDashboardWidget(ctx, dbq.DeleteDashboardWidgetParams{OrgID: org.ID, DashboardID: id, ID: widget}); err != nil {
			return fmt.Errorf("delete dashboard widget: %w", err)
		}
		return s.touchAndEmit(ctx, q, org, p, cur)
	})
}
