package tracker

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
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

// Initiatives (LAUN-271, docs/internal/decisions-T99-initiatives.md): a goal
// that groups projects. Every write is admin scope; the reads follow the T20
// rule of T99 #12 and #13 (the lead team is the boundary; counts, projects and
// document resources cover only what the caller sees).

const (
	maxInitiativeResources = 20  // per initiative (T99 #21)
	maxInitiativeProjectsN = 100 // project ids in one request (T99 #18)
	maxInitiativeDepth     = 5   // levels in a tree of initiatives, the root being level 1 (T145 #2)
)

// initiativeStatuses are the fixed statuses (T99 #2).
var initiativeStatuses = []string{"proposed", "planned", "active", "completed", "canceled"}

func validInitiativeStatus(s string) bool { return slices.Contains(initiativeStatuses, s) }

// InitiativeStates counts the visible projects of an initiative by state.
type InitiativeStates struct {
	Backlog   int32 `json:"backlog"`
	Planned   int32 `json:"planned"`
	Started   int32 `json:"started"`
	Paused    int32 `json:"paused"`
	Completed int32 `json:"completed"`
	Canceled  int32 `json:"canceled"`
}

// InitiativeProjectHealth counts the ACTIVE (started) visible projects of an
// initiative by the health of their latest project update; None is a project
// with no update yet (gray). Hidden projects are never counted (T136 #5).
type InitiativeProjectHealth struct {
	OnTrack  int32 `json:"onTrack"`
	AtRisk   int32 `json:"atRisk"`
	OffTrack int32 `json:"offTrack"`
	None     int32 `json:"none"`
}

// InitiativeRollup is computed over the projects the caller sees, never over
// the hidden ones (T99 #13, #20).
type InitiativeRollup struct {
	ProjectCount int32 `json:"projectCount"`
	// DirectProjectCount is the part of ProjectCount linked to this initiative itself; the rest comes
	// from the sub-initiatives the caller sees (T145 #6).
	DirectProjectCount int32                   `json:"directProjectCount"`
	States             InitiativeStates        `json:"states"`
	IssueCounts        IssueCounts             `json:"issueCounts"`
	ProjectHealth      InitiativeProjectHealth `json:"projectHealth"`
}

// Initiative is a group of projects under a goal.
type Initiative struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Description      string    `json:"description"`
	Content          string    `json:"content"`
	ContentTruncated bool      `json:"contentTruncated"`
	Status           string    `json:"status"`
	Priority         *int16    `json:"priority"`
	PriorityLabel    string    `json:"priorityLabel"`
	Owner            *UserRef  `json:"owner"`
	Team             *TeamRef  `json:"team"`
	TargetDate       *string   `json:"targetDate"`
	Emoji            *string   `json:"emoji"`
	// Health is the health of the latest update (null: none posted); HealthUpdatedAt is its time
	// (LAUN-272, T136 #4). Read from the update table, never stored on the initiative.
	Health          *string           `json:"health"`
	HealthUpdatedAt *time.Time        `json:"healthUpdatedAt"`
	Labels          []ProjectLabelRef `json:"labels"`
	// ParentID is the parent initiative, null for a root OR when the parent is hidden from the caller
	// (a hidden parent is never named, T145 #5). ChildCount counts the visible, not archived children.
	ParentID   *uuid.UUID       `json:"parentId"`
	ChildCount int32            `json:"childCount"`
	Rollup     InitiativeRollup `json:"rollup"`
	Version    int32            `json:"version"`
	CreatedAt  time.Time        `json:"createdAt"`
	UpdatedAt  time.Time        `json:"updatedAt"`
	ArchivedAt *time.Time       `json:"archivedAt"`

	parentRaw *uuid.UUID // the stored parent_id; ParentID is set from it only when the parent is visible
}

// InitiativeDocumentRef is the document of a document resource.
type InitiativeDocumentRef struct {
	ID    uuid.UUID `json:"id"`
	Slug  string    `json:"slug"`
	Title string    `json:"title"`
}

// InitiativeResource is an external link or a document on an initiative.
type InitiativeResource struct {
	ID        uuid.UUID              `json:"id"`
	Label     string                 `json:"label"`
	URL       *string                `json:"url"`
	Document  *InitiativeDocumentRef `json:"document"`
	CreatedAt time.Time              `json:"createdAt"`
	UpdatedAt time.Time              `json:"updatedAt"`
}

func validateInitiativeStatus(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	if !validInitiativeStatus(v) {
		return "", httpx.Invalid("status must be one of %s", strings.Join(initiativeStatuses, ", "))
	}
	return v, nil
}

// initiativeScope events: the lead team, org when none (T99 #15).
func initiativeEventScope(team *uuid.UUID) events.Scope {
	if team == nil {
		return events.ScopeOrg()
	}
	return events.ScopeTeams(*team)
}

const initiativeSelectTmpl = `/* scope: team */
SELECT i.id, i.name, i.description, %s, i.status, i.priority, i.owner_id, ou.username, ou.name, i.team_id, t.key, t.name,
       i.target_date, i.emoji, i.version, i.created_at, i.updated_at, i.archived_at,
       lu.health, lu.created_at, i.parent_id
FROM initiatives i
LEFT JOIN LATERAL (SELECT iu.health, iu.created_at FROM initiative_updates iu
       WHERE iu.org_id = i.org_id AND iu.initiative_id = i.id ORDER BY iu.created_at DESC, iu.id DESC LIMIT 1) lu ON true
LEFT JOIN users ou ON ou.id = i.owner_id
LEFT JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
`

var (
	initiativeSelectFull = fmt.Sprintf(initiativeSelectTmpl, "i.content")
	initiativeSelectList = fmt.Sprintf(initiativeSelectTmpl, fmt.Sprintf("left(i.content, %d)", listDescriptionRunes+1))
)

func scanInitiative(row pgx.Row, truncate bool) (Initiative, error) {
	var in Initiative
	var ownerID, teamID *uuid.UUID
	var ownerUser, ownerName, teamKey, teamName *string
	var target *time.Time
	err := row.Scan(&in.ID, &in.Name, &in.Description, &in.Content, &in.Status, &in.Priority, &ownerID, &ownerUser, &ownerName,
		&teamID, &teamKey, &teamName, &target, &in.Emoji, &in.Version, &in.CreatedAt, &in.UpdatedAt, &in.ArchivedAt, &in.Health, &in.HealthUpdatedAt, &in.parentRaw)
	if err != nil {
		return in, err
	}
	if truncate {
		in.Content, in.ContentTruncated = truncateRunes(in.Content, listDescriptionRunes)
	}
	in.Owner = userRef(ownerID, ownerUser, ownerName)
	if teamID != nil && teamKey != nil && teamName != nil {
		in.Team = &TeamRef{ID: *teamID, Key: *teamKey, Name: *teamName}
	}
	in.TargetDate = formatDate(target)
	in.PriorityLabel = "No priority"
	if in.Priority != nil {
		in.PriorityLabel = PriorityLabel(*in.Priority)
	}
	in.Labels = []ProjectLabelRef{}
	return in, nil
}

// attachInitiativeLabels fills Labels for a batch with ONE query.
func attachInitiativeLabels(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, items []Initiative) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	idx := make(map[uuid.UUID]int, len(items))
	for i, in := range items {
		ids[i], idx[in.ID] = in.ID, i
	}
	rows, err := q.ListLabelsForInitiatives(ctx, dbq.ListLabelsForInitiativesParams{OrgID: orgID, InitiativeIds: ids})
	if err != nil {
		return fmt.Errorf("list initiative labels: %w", err)
	}
	for _, r := range rows {
		i := idx[r.InitiativeID]
		items[i].Labels = append(items[i].Labels, ProjectLabelRef{ID: r.ID, Name: r.Name, Color: r.Color, ParentID: r.ParentID})
	}
	return nil
}

// attachInitiativeRollups fills Rollup for a batch: ONE query for the visible
// linked projects (projectScope inside it, so a hidden project is never read)
// and ONE grouped query for their issue counts (only issues of teams the caller
// sees, T20 #37). A canceled project is counted in States but is not scope.
func (s *Service) attachInitiativeRollups(ctx context.Context, org *auth.Org, items []Initiative) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	idx := make(map[uuid.UUID]int, len(items))
	for i, in := range items {
		ids[i], idx[in.ID] = in.ID, i
	}
	args := []any{org.ID, ids}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	// The tree walk (T145 #5, #6): from each initiative of the batch down through the children the caller sees
	// that are not archived. A hidden child ends the walk there, so its own subtree adds nothing, and a project
	// linked twice inside one tree counts once (GROUP BY). direct says the project is linked to the root itself.
	rows, err := s.pool.Query(ctx, fmt.Sprintf(`/* scope: project */
WITH RECURSIVE tree(root_id, id, depth) AS (
  SELECT r.id, r.id, 1 FROM initiatives r WHERE r.org_id = $1 AND r.id = ANY($2::uuid[])
  UNION ALL
  SELECT t.root_id, c.id, t.depth + 1 FROM tree t JOIN initiatives c ON c.org_id = $1 AND c.parent_id = t.id
  WHERE c.archived_at IS NULL AND t.depth < %d AND %s
)
SELECT t.root_id, p.id, p.state,
       (SELECT pu.health FROM project_updates pu WHERE pu.org_id = p.org_id AND pu.project_id = p.id ORDER BY pu.created_at DESC, pu.id DESC LIMIT 1),
       bool_or(t.id = t.root_id)
FROM tree t
JOIN initiative_projects ip ON ip.org_id = $1 AND ip.initiative_id = t.id
JOIN projects p ON p.org_id = ip.org_id AND p.id = ip.project_id
WHERE p.archived_at IS NULL AND %s
GROUP BY t.root_id, p.id, p.state`, maxInitiativeDepth, initiativeScope(org, "c", arg), projectScope(org, "p", arg)), args...)
	if err != nil {
		return fmt.Errorf("initiative rollup projects: %w", err)
	}
	type link struct {
		initiative, project uuid.UUID
		state               string
		health              *string
		direct              bool
	}
	links, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (link, error) {
		var l link
		err := r.Scan(&l.initiative, &l.project, &l.state, &l.health, &l.direct)
		return l, err
	})
	if err != nil {
		return fmt.Errorf("scan initiative rollup projects: %w", err)
	}
	var live []uuid.UUID
	for _, l := range links {
		if l.state != "canceled" {
			live = append(live, l.project)
		}
	}
	counts := map[uuid.UUID]dbq.ProjectIssueCountsRow{}
	if len(live) > 0 {
		all, tids := org.Access.Args()
		crows, err := s.q.ProjectIssueCounts(ctx, dbq.ProjectIssueCountsParams{OrgID: org.ID, ProjectIds: live, AllTeams: all, TeamIds: tids})
		if err != nil {
			return fmt.Errorf("initiative rollup issue counts: %w", err)
		}
		for _, r := range crows {
			if r.ProjectID != nil {
				counts[*r.ProjectID] = r
			}
		}
	}
	for _, l := range links {
		ro := &items[idx[l.initiative]].Rollup
		ro.ProjectCount++
		if l.direct {
			ro.DirectProjectCount++
		}
		switch l.state {
		case "backlog":
			ro.States.Backlog++
		case "planned":
			ro.States.Planned++
		case "started":
			ro.States.Started++
		case "paused":
			ro.States.Paused++
		case "completed":
			ro.States.Completed++
		case "canceled":
			ro.States.Canceled++
		}
		if l.state == "started" {
			switch {
			case l.health == nil:
				ro.ProjectHealth.None++
			case *l.health == "on_track":
				ro.ProjectHealth.OnTrack++
			case *l.health == "at_risk":
				ro.ProjectHealth.AtRisk++
			case *l.health == "off_track":
				ro.ProjectHealth.OffTrack++
			}
		}
		if c, ok := counts[l.project]; ok && l.state != "canceled" {
			ro.IssueCounts.Total += c.Total
			ro.IssueCounts.Scope += c.Total - c.Canceled
			ro.IssueCounts.Done += c.Done
			ro.IssueCounts.Started += c.Started
			ro.IssueCounts.Canceled += c.Canceled
		}
	}
	return nil
}

// attachInitiativeParents sets ParentID only when the caller sees the parent, and ChildCount to the
// visible, not archived children (T145 #5). Two grouped queries per page, both with initiativeScope, so a
// hidden parent is never named and a hidden child is never counted.
func (s *Service) attachInitiativeParents(ctx context.Context, org *auth.Org, items []Initiative) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(items))
	idx := make(map[uuid.UUID]int, len(items))
	var parents []uuid.UUID
	for i, in := range items {
		ids[i], idx[in.ID] = in.ID, i
		if in.parentRaw != nil {
			parents = append(parents, *in.parentRaw)
		}
	}
	if len(parents) > 0 {
		args := []any{org.ID, parents}
		arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
		rows, err := s.pool.Query(ctx, `/* scope: team */ SELECT i.id FROM initiatives i WHERE i.org_id = $1 AND i.id = ANY($2::uuid[]) AND `+initiativeScope(org, "i", arg), args...)
		if err != nil {
			return fmt.Errorf("initiative parents: %w", err)
		}
		seen, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return fmt.Errorf("scan initiative parents: %w", err)
		}
		for i := range items {
			if items[i].parentRaw != nil && slices.Contains(seen, *items[i].parentRaw) {
				items[i].ParentID = items[i].parentRaw
			}
		}
	}
	args := []any{org.ID, ids}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	rows, err := s.pool.Query(ctx, `/* scope: team */ SELECT i.parent_id, count(*)::int FROM initiatives i
WHERE i.org_id = $1 AND i.parent_id = ANY($2::uuid[]) AND i.archived_at IS NULL AND `+initiativeScope(org, "i", arg)+` GROUP BY i.parent_id`, args...)
	if err != nil {
		return fmt.Errorf("initiative children: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var parent uuid.UUID
		var n int32
		if err := rows.Scan(&parent, &n); err != nil {
			return fmt.Errorf("scan initiative children: %w", err)
		}
		items[idx[parent]].ChildCount = n
	}
	return rows.Err()
}

func (s *Service) attachInitiativeParts(ctx context.Context, org *auth.Org, items []Initiative) error {
	if err := attachInitiativeLabels(ctx, s.q, org.ID, items); err != nil {
		return err
	}
	if err := s.attachInitiativeParents(ctx, org, items); err != nil {
		return err
	}
	return s.attachInitiativeRollups(ctx, org, items)
}

func (s *Service) getInitiative(ctx context.Context, org *auth.Org, id uuid.UUID) (Initiative, error) {
	args := []any{org.ID, id}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	in, err := scanInitiative(s.pool.QueryRow(ctx, initiativeSelectFull+" WHERE i.org_id = $1 AND i.id = $2 AND "+initiativeScope(org, "i", arg), args...), false)
	if err != nil {
		return Initiative{}, notFound(err, "initiative")
	}
	items := []Initiative{in}
	if err := s.attachInitiativeParts(ctx, org, items); err != nil {
		return Initiative{}, err
	}
	return items[0], nil
}

// GetInitiative reads one initiative. A hidden one is the 404 of a missing one.
func (s *Service) GetInitiative(ctx context.Context, org *auth.Org, id uuid.UUID) (Initiative, error) {
	return s.getInitiative(ctx, org, id)
}

// initiativeVisible is the 404 check for a sub-resource route.
func (s *Service) initiativeVisible(ctx context.Context, org *auth.Org, id uuid.UUID) error {
	args := []any{org.ID, id}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	var one int
	err := s.pool.QueryRow(ctx, `/* scope: team */ SELECT 1 FROM initiatives i WHERE i.org_id = $1 AND i.id = $2 AND `+initiativeScope(org, "i", arg), args...).Scan(&one)
	return notFound(err, "initiative")
}

// initiativeProjectCond is the SQL condition "project p is linked to the initiative root or, unless direct, to
// a sub-initiative of it" (T145 #7). The root must be visible; each step down keeps only the children the caller
// sees that are not archived, so a hidden sub-initiative adds no project and ends its branch (the same walk as
// the rollup, #5). It adds its arguments through arg.
func initiativeProjectCond(org *auth.Org, root uuid.UUID, direct bool, arg argFunc) string {
	r, o := arg(root), arg(org.ID)
	if direct {
		return fmt.Sprintf(`/* scope: project */ p.id IN (SELECT ip.project_id FROM initiative_projects ip JOIN initiatives i ON i.org_id = ip.org_id AND i.id = ip.initiative_id
			WHERE ip.org_id = %s AND ip.initiative_id = %s AND %s)`, o, r, initiativeScope(org, "i", arg))
	}
	return fmt.Sprintf(`/* scope: project */ p.id IN (WITH RECURSIVE tree(id, depth) AS (
		SELECT i.id, 1 FROM initiatives i WHERE i.org_id = %[1]s AND i.id = %[2]s AND %[3]s
		UNION ALL
		SELECT c.id, t.depth + 1 FROM tree t JOIN initiatives c ON c.org_id = %[1]s AND c.parent_id = t.id
		WHERE c.archived_at IS NULL AND t.depth < %[4]d AND %[5]s
	) SELECT ip.project_id FROM tree t JOIN initiative_projects ip ON ip.org_id = %[1]s AND ip.initiative_id = t.id)`,
		o, r, initiativeScope(org, "i", arg), maxInitiativeDepth, initiativeScope(org, "c", arg))
}

// InitiativeFilter is a parsed GET /initiatives query.
type InitiativeFilter struct {
	listQuery
	Statuses []string
	Owner    string // username, "me" or "none"
	Team     string // key or id
	Label    string // a project label id or name; a group matches its labels too
	Query    string
	Full     bool
	// Project limits the list to the initiatives that hold this project (LAUN-387). The project must be
	// one the caller sees; a hidden or made-up id matches nothing.
	Project *uuid.UUID
	// Parent is an initiative id (its direct children) or "none" (the initiatives that show no parent: roots,
	// and children of a parent the caller cannot see). A hidden or made-up parent id matches nothing (T145 #7).
	Parent string
}

// ParseInitiativeFilter validates the GET /initiatives query string.
func ParseInitiativeFilter(v url.Values) (InitiativeFilter, error) {
	lq, err := parseListQuery(v, "initiatives", "status", "owner", "team", "label", "query", "full", "project", "parent")
	if err != nil {
		return InitiativeFilter{}, err
	}
	f := InitiativeFilter{listQuery: lq, Owner: v.Get("owner"), Team: strings.TrimSpace(v.Get("team")),
		Label: strings.TrimSpace(v.Get("label")), Query: strings.TrimSpace(v.Get("query"))}
	for _, it := range splitList(v.Get("status")) {
		st, err := validateInitiativeStatus(it)
		if err != nil {
			return f, err
		}
		f.Statuses = append(f.Statuses, st)
	}
	if f.Full, err = parseBool(v.Get("full")); err != nil {
		return f, httpx.Invalid("full must be true or false")
	}
	if pv := strings.TrimSpace(v.Get("project")); pv != "" {
		id, err := uuid.Parse(pv)
		if err != nil {
			return f, httpx.Invalid("project must be a project id")
		}
		f.Project = &id
	}
	if pv := strings.TrimSpace(v.Get("parent")); pv != "" {
		if strings.EqualFold(pv, "none") {
			f.Parent = "none"
		} else if _, err := uuid.Parse(pv); err != nil {
			return f, httpx.Invalid("parent must be an initiative id or none")
		} else {
			f.Parent = strings.ToLower(pv)
		}
	}
	return f, nil
}

// ListInitiatives returns one keyset page, most recently updated first. A
// hidden initiative is left out and nextCursor is honest (the predicate is in
// the statement).
func (s *Service) ListInitiatives(ctx context.Context, org *auth.Org, p *auth.Principal, f InitiativeFilter) (httpx.Page[Initiative], error) {
	args := []any{org.ID}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	where := []string{"i.org_id = $1", initiativeScope(org, "i", arg)}
	if !f.IncludeArchived {
		where = append(where, "i.archived_at IS NULL")
	}
	if len(f.Statuses) > 0 {
		where = append(where, "i.status = ANY("+arg(f.Statuses)+"::text[])")
	}
	switch strings.ToLower(f.Owner) {
	case "":
	case "me":
		where = append(where, "i.owner_id = "+arg(p.UserID))
	case "none", "null":
		where = append(where, "i.owner_id IS NULL")
	default:
		where = append(where, "ou.username = "+arg(strings.ToLower(f.Owner)))
	}
	if f.Team != "" {
		// A hidden team's initiatives are already out of the scope predicate, so a hidden key matches nothing.
		if id, err := uuid.Parse(f.Team); err == nil {
			where = append(where, "i.team_id = "+arg(id))
		} else {
			where = append(where, "t.key = "+arg(strings.ToUpper(f.Team)))
		}
	}
	if f.Label != "" {
		var cond string
		if id, err := uuid.Parse(f.Label); err == nil {
			ph := arg(id)
			cond = "(l.id = " + ph + " OR l.parent_id = " + ph + ")"
		} else {
			ph := arg(strings.ToLower(f.Label))
			cond = "(lower(l.name) = " + ph + " /* scope: team */ OR l.parent_id IN (SELECT g.id FROM project_labels g WHERE g.org_id = i.org_id AND lower(g.name) = " + ph + "))"
		}
		where = append(where, `/* scope: team */ EXISTS (SELECT 1 FROM initiative_label_assignments a JOIN project_labels l ON l.org_id = a.org_id AND l.id = a.label_id
			WHERE a.org_id = i.org_id AND a.initiative_id = i.id AND `+cond+`)`)
	}
	if f.Project != nil {
		// The project must be visible to the caller (T20 #36): a hidden project names no initiative.
		where = append(where, `/* scope: project */ EXISTS (SELECT 1 FROM initiative_projects ip JOIN projects p ON p.org_id = ip.org_id AND p.id = ip.project_id
			WHERE ip.org_id = i.org_id AND ip.initiative_id = i.id AND ip.project_id = `+arg(*f.Project)+` AND `+projectScope(org, "p", arg)+`)`)
	}
	switch f.Parent {
	case "":
	case "none":
		where = append(where, `/* scope: team */ (i.parent_id IS NULL OR NOT EXISTS (SELECT 1 FROM initiatives pi WHERE pi.org_id = i.org_id AND pi.id = i.parent_id AND `+initiativeScope(org, "pi", arg)+`))`)
	default:
		// The parent must be visible too: a hidden parent id names no child.
		pid := uuid.MustParse(f.Parent)
		where = append(where, "i.parent_id = "+arg(pid), `/* scope: team */ EXISTS (SELECT 1 FROM initiatives pi WHERE pi.org_id = i.org_id AND pi.id = i.parent_id AND `+initiativeScope(org, "pi", arg)+`)`)
	}
	if f.Query != "" {
		where = append(where, "i.name ILIKE "+arg(likePattern(f.Query)))
	}
	if f.Cursor != nil {
		where = append(where, fmt.Sprintf("(i.updated_at, i.id) < (%s, %s)", arg(f.Cursor.At), arg(f.Cursor.ID)))
	}
	sel := initiativeSelectList
	if f.Full {
		sel = initiativeSelectFull
	}
	sql := sel + " WHERE " + strings.Join(where, " AND ") + " ORDER BY i.updated_at DESC, i.id DESC LIMIT " + arg(f.Limit+1)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return httpx.Page[Initiative]{}, fmt.Errorf("list initiatives: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Initiative, error) { return scanInitiative(r, !f.Full) })
	if err != nil {
		return httpx.Page[Initiative]{}, fmt.Errorf("scan initiatives: %w", err)
	}
	page := pageOf(items, f.Limit, "initiatives", func(in Initiative) (time.Time, uuid.UUID) { return in.UpdatedAt, in.ID })
	if err := s.attachInitiativeParts(ctx, org, page.Items); err != nil {
		return httpx.Page[Initiative]{}, err
	}
	return page, nil
}

// ListInitiativeProjects lists the projects of an initiative that the caller
// sees (T99 #19), with the filters of GET /projects. A hidden initiative is 404.
func (s *Service) ListInitiativeProjects(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, f ProjectFilter) (httpx.Page[Project], error) {
	if err := s.initiativeVisible(ctx, org, id); err != nil {
		return httpx.Page[Project]{}, err
	}
	f.InitiativeID = &id
	return s.ListProjects(ctx, org, p, f)
}

// resolveInitiativeProjectIDs parses project ids from a body. Every id must
// name a project of this org (400 otherwise); the rows are share-locked in id
// order so a concurrent project delete waits for this transaction.
func resolveInitiativeProjectIDs(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, field string, refs []string) ([]uuid.UUID, error) {
	if len(refs) > maxInitiativeProjectsN {
		return nil, httpx.Invalid("at most %d ids in %s", maxInitiativeProjectsN, field)
	}
	out := make([]uuid.UUID, 0, len(refs))
	for _, r := range refs {
		id, err := uuid.Parse(strings.TrimSpace(r))
		if err != nil {
			return nil, httpx.Invalid("%s must be UUIDs: %q", field, r)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return out, nil
	}
	found, err := q.LockProjectsForLink(ctx, dbq.LockProjectsForLinkParams{OrgID: orgID, Ids: out})
	if err != nil {
		return nil, fmt.Errorf("lock projects: %w", err)
	}
	if len(found) != len(out) {
		return nil, httpx.Invalid("unknown project in %s", field)
	}
	return out, nil
}

// replaceInitiativeLabels makes the initiative's labels exactly want; true if it changed.
func replaceInitiativeLabels(ctx context.Context, q *dbq.Queries, orgID, initiativeID uuid.UUID, want []uuid.UUID) (bool, error) {
	have, err := q.ListInitiativeLabelIDs(ctx, dbq.ListInitiativeLabelIDsParams{OrgID: orgID, InitiativeID: initiativeID})
	if err != nil {
		return false, fmt.Errorf("initiative labels: %w", err)
	}
	changed := false
	for _, w := range want {
		if !slices.Contains(have, w) {
			if err := q.InsertInitiativeLabelAssignment(ctx, dbq.InsertInitiativeLabelAssignmentParams{OrgID: orgID, InitiativeID: initiativeID, LabelID: w}); err != nil {
				return false, fmt.Errorf("add initiative label: %w", err)
			}
			changed = true
		}
	}
	for _, h := range have {
		if !slices.Contains(want, h) {
			if err := q.DeleteInitiativeLabelAssignment(ctx, dbq.DeleteInitiativeLabelAssignmentParams{OrgID: orgID, InitiativeID: initiativeID, LabelID: h}); err != nil {
				return false, fmt.Errorf("remove initiative label: %w", err)
			}
			changed = true
		}
	}
	return changed, nil
}

// lockInitiativeTree takes the org's initiative-tree advisory lock until the end of the transaction. A write
// that sets a parent, and a delete (which clears the parent of its children), takes it BEFORE any row lock, so
// the loop and depth checks read a tree no other transaction is changing (T145 #4). Other updates take no
// advisory lock, so the order advisory lock then row locks never meets its reverse.
func lockInitiativeTree(ctx context.Context, tx pgx.Tx, orgID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('devops:initiative-tree:' || $1::text, 0))`, orgID); err != nil {
		return fmt.Errorf("lock initiative tree: %w", err)
	}
	return nil
}

// resolveInitiativeParent checks a parent for the initiative self (nil on create): it must name an initiative of
// this org (400 otherwise; every writer is an org admin who sees all, so there is no hidden case here), it cannot
// be self or a descendant of self (409, a loop at any length), and the tree must stay within maxInitiativeDepth
// levels counting the whole subtree under self (409). The caller holds lockInitiativeTree.
func resolveInitiativeParent(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, self *uuid.UUID, ref string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(ref))
	if err != nil {
		return uuid.Nil, httpx.Invalid("parentId must be an initiative id")
	}
	chain, err := q.InitiativeAncestors(ctx, dbq.InitiativeAncestorsParams{OrgID: orgID, ID: id})
	if err != nil {
		return uuid.Nil, fmt.Errorf("initiative ancestors: %w", err)
	}
	if len(chain) == 0 {
		return uuid.Nil, httpx.Invalid("unknown parent initiative")
	}
	height := 1
	if self != nil {
		for _, c := range chain {
			if c.ID == *self {
				return uuid.Nil, conflict("an initiative cannot sit under itself or under one of its own sub-initiatives")
			}
		}
		h, err := q.InitiativeSubtreeHeight(ctx, dbq.InitiativeSubtreeHeightParams{OrgID: orgID, ID: *self})
		if err != nil {
			return uuid.Nil, fmt.Errorf("initiative subtree height: %w", err)
		}
		height = int(h)
	}
	if len(chain)+height > maxInitiativeDepth {
		return uuid.Nil, conflict("initiatives nest at most %d levels deep", maxInitiativeDepth)
	}
	return id, nil
}

// CreateInitiativeInput is the POST /initiatives body.
type CreateInitiativeInput struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Content     string   `json:"content"`
	Status      string   `json:"status"` // default planned
	Priority    *int     `json:"priority"`
	Owner       string   `json:"owner"` // username or "me"
	Team        string   `json:"team"`  // the lead team: a key or an id
	TargetDate  string   `json:"targetDate"`
	Emoji       string   `json:"emoji"`
	LabelIDs    []string `json:"labelIds"`
	ProjectIDs  []string `json:"projectIds"`
	ParentID    string   `json:"parentId"` // the parent initiative (LAUN-273)
}

// CreateInitiative creates an initiative and emits initiative.created.
func (s *Service) CreateInitiative(ctx context.Context, org *auth.Org, p *auth.Principal, in CreateInitiativeInput) (Initiative, error) {
	name, err := validateProjectName(in.Name)
	if err != nil {
		return Initiative{}, err
	}
	if err := validateLongText("description", in.Description); err != nil {
		return Initiative{}, err
	}
	if err := validateLongText("content", in.Content); err != nil {
		return Initiative{}, err
	}
	status := "planned"
	if in.Status != "" {
		if status, err = validateInitiativeStatus(in.Status); err != nil {
			return Initiative{}, err
		}
	}
	var target *time.Time
	if in.TargetDate != "" {
		if target, err = parseDate("targetDate", in.TargetDate); err != nil {
			return Initiative{}, err
		}
	}
	emoji, err := normalizeProjectEmoji(in.Emoji)
	if err != nil {
		return Initiative{}, err
	}
	prio, err := normalizeProjectPriority(in.Priority)
	if err != nil {
		return Initiative{}, err
	}
	var id uuid.UUID
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var parent *uuid.UUID
		if strings.TrimSpace(in.ParentID) != "" {
			if err := lockInitiativeTree(ctx, tx, org.ID); err != nil {
				return err
			}
			pid, err := resolveInitiativeParent(ctx, q, org.ID, nil, in.ParentID)
			if err != nil {
				return err
			}
			parent = &pid
		}
		var owner, team *uuid.UUID
		if in.Owner != "" {
			o, err := resolveMember(ctx, q, org.ID, p, in.Owner, "owner")
			if err != nil {
				return err
			}
			owner = &o
		}
		if in.Team != "" {
			t, err := resolveTeam(ctx, q, org, strings.TrimSpace(in.Team))
			if err != nil {
				return invalidRef(err, "unknown team %q", in.Team)
			}
			team = &t.ID
		}
		labels, err := resolveProjectLabelIDs(ctx, q, org.ID, in.LabelIDs)
		if err != nil {
			return err
		}
		projects, err := resolveInitiativeProjectIDs(ctx, q, org.ID, "projectIds", in.ProjectIDs)
		if err != nil {
			return err
		}
		row, err := q.InsertInitiative(ctx, dbq.InsertInitiativeParams{OrgID: org.ID, Name: name, Description: in.Description,
			Content: in.Content, Status: status, Priority: prio, OwnerID: owner, TeamID: team, TargetDate: target, Emoji: emoji,
			ParentID: parent, CreatedBy: &p.UserID})
		if err != nil {
			return initiativeWriteErr(err, "insert initiative")
		}
		id = row.ID
		for _, l := range labels {
			if err := q.InsertInitiativeLabelAssignment(ctx, dbq.InsertInitiativeLabelAssignmentParams{OrgID: org.ID, InitiativeID: id, LabelID: l}); err != nil {
				return fmt.Errorf("insert initiative label: %w", err)
			}
		}
		for _, pr := range projects {
			if _, err := q.InsertInitiativeProject(ctx, dbq.InsertInitiativeProjectParams{OrgID: org.ID, InitiativeID: id, ProjectID: pr}); err != nil {
				return fmt.Errorf("insert initiative project: %w", err)
			}
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeCreated, EntityType: "initiative", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id}}, initiativeEventScope(team))
		return err
	})
	if err != nil {
		return Initiative{}, err
	}
	return s.getInitiative(ctx, org, id)
}

// UpdateInitiativeInput is the PATCH /initiatives/{id} body. Absent fields are
// left alone; null clears a nullable field. labelIds replaces the set;
// addProjectIds and removeProjectIds append and remove (T99 #18).
type UpdateInitiativeInput struct {
	Version          *int32              `json:"version"`
	Name             httpx.Opt[string]   `json:"name"`
	Description      httpx.Opt[string]   `json:"description"`
	Content          httpx.Opt[string]   `json:"content"`
	Status           httpx.Opt[string]   `json:"status"`
	Priority         httpx.Opt[int]      `json:"priority"`
	Owner            httpx.Opt[string]   `json:"owner"`
	Team             httpx.Opt[string]   `json:"team"`
	TargetDate       httpx.Opt[string]   `json:"targetDate"`
	Emoji            httpx.Opt[string]   `json:"emoji"`
	LabelIDs         httpx.Opt[[]string] `json:"labelIds"`
	ParentID         httpx.Opt[string]   `json:"parentId"` // null makes it a root (LAUN-273)
	AddProjectIDs    []string            `json:"addProjectIds"`
	RemoveProjectIDs []string            `json:"removeProjectIds"`
	Archived         httpx.Opt[bool]     `json:"archived"`
}

// UpdateInitiative applies a partial update under the row lock, with optional
// compare-and-swap on version. A PATCH that changes nothing writes nothing.
func (s *Service) UpdateInitiative(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in UpdateInitiativeInput) (Initiative, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if in.ParentID.Set {
			if err := lockInitiativeTree(ctx, tx, org.ID); err != nil {
				return err
			}
		}
		cur, err := q.LockInitiative(ctx, dbq.LockInitiativeParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "initiative")
		}
		if in.Version != nil && *in.Version != cur.Version {
			return httpx.Errorf(http.StatusConflict, httpx.CodeVersionConflict,
				"initiative is at version %d, not %d; re-read it and retry", cur.Version, *in.Version)
		}
		next := dbq.UpdateInitiativeParams{OrgID: org.ID, ID: id, Name: cur.Name, Description: cur.Description, Content: cur.Content,
			Status: cur.Status, Priority: cur.Priority, OwnerID: cur.OwnerID, TeamID: cur.TeamID, TargetDate: cur.TargetDate,
			Emoji: cur.Emoji, ParentID: cur.ParentID, ArchivedAt: cur.ArchivedAt}
		var changes []string
		if in.Name.Set {
			if in.Name.Null {
				return httpx.Invalid("name cannot be null")
			}
			n, err := validateProjectName(in.Name.V)
			if err != nil {
				return err
			}
			if n != cur.Name {
				next.Name, changes = n, append(changes, "name")
			}
		}
		for _, f := range []struct {
			name string
			opt  httpx.Opt[string]
			cur  string
			dst  *string
		}{{"description", in.Description, cur.Description, &next.Description}, {"content", in.Content, cur.Content, &next.Content}} {
			if !f.opt.Set {
				continue
			}
			v := ""
			if !f.opt.Null {
				v = f.opt.V
			}
			if err := validateLongText(f.name, v); err != nil {
				return err
			}
			if v != f.cur {
				*f.dst, changes = v, append(changes, f.name)
			}
		}
		if in.Status.Set {
			if in.Status.Null {
				return httpx.Invalid("status cannot be null")
			}
			st, err := validateInitiativeStatus(in.Status.V)
			if err != nil {
				return err
			}
			if st != cur.Status {
				next.Status, changes = st, append(changes, "status")
			}
		}
		if in.Priority.Set {
			var np *int
			if !in.Priority.Null {
				np = &in.Priority.V
			}
			pr, err := normalizeProjectPriority(np)
			if err != nil {
				return err
			}
			if !eqPtr(pr, cur.Priority) {
				next.Priority, changes = pr, append(changes, "priority")
			}
		}
		if in.Owner.Set {
			var owner *uuid.UUID
			if !in.Owner.Null {
				o, err := resolveMember(ctx, q, org.ID, p, in.Owner.V, "owner")
				if err != nil {
					return err
				}
				owner = &o
			}
			if !eqPtr(owner, cur.OwnerID) {
				next.OwnerID, changes = owner, append(changes, "owner")
			}
		}
		if in.Team.Set {
			var team *uuid.UUID
			if !in.Team.Null {
				t, err := resolveTeam(ctx, q, org, strings.TrimSpace(in.Team.V))
				if err != nil {
					return invalidRef(err, "unknown team %q", in.Team.V)
				}
				team = &t.ID
			}
			if !eqPtr(team, cur.TeamID) {
				next.TeamID, changes = team, append(changes, "team")
			}
		}
		if in.TargetDate.Set {
			var d *time.Time
			if !in.TargetDate.Null {
				if d, err = parseDate("targetDate", in.TargetDate.V); err != nil {
					return err
				}
			}
			if !eqDate(d, cur.TargetDate) {
				next.TargetDate, changes = d, append(changes, "targetDate")
			}
		}
		if in.Emoji.Set {
			var e *string
			if !in.Emoji.Null {
				if e, err = normalizeProjectEmoji(in.Emoji.V); err != nil {
					return err
				}
			}
			if !eqPtr(e, cur.Emoji) {
				next.Emoji, changes = e, append(changes, "emoji")
			}
		}
		if in.ParentID.Set {
			var np *uuid.UUID
			if !in.ParentID.Null {
				pid, err := resolveInitiativeParent(ctx, q, org.ID, &id, in.ParentID.V)
				if err != nil {
					return err
				}
				np = &pid
			}
			if !eqPtr(np, cur.ParentID) {
				next.ParentID, changes = np, append(changes, "parent")
			}
		}
		if in.Archived.Set {
			if in.Archived.Null {
				return httpx.Invalid("archived cannot be null")
			}
			if in.Archived.V != (cur.ArchivedAt != nil) {
				if in.Archived.V {
					now := s.now()
					next.ArchivedAt = &now
				} else {
					next.ArchivedAt = nil
				}
				changes = append(changes, "archived")
			}
		}
		attachedOnly := 0 // changes that live in other tables: they only touch the row
		if in.LabelIDs.Set {
			want := []uuid.UUID{}
			if !in.LabelIDs.Null {
				if want, err = resolveProjectLabelIDs(ctx, q, org.ID, in.LabelIDs.V); err != nil {
					return err
				}
			}
			changed, err := replaceInitiativeLabels(ctx, q, org.ID, id, want)
			if err != nil {
				return err
			}
			if changed {
				changes, attachedOnly = append(changes, "labels"), attachedOnly+1
			}
		}
		if len(in.AddProjectIDs) > 0 || len(in.RemoveProjectIDs) > 0 {
			add, err := resolveInitiativeProjectIDs(ctx, q, org.ID, "addProjectIds", in.AddProjectIDs)
			if err != nil {
				return err
			}
			// Removed ids are not looked up: removing a link that is not there is a no-op.
			remove := make([]uuid.UUID, 0, len(in.RemoveProjectIDs))
			if len(in.RemoveProjectIDs) > maxInitiativeProjectsN {
				return httpx.Invalid("at most %d ids in removeProjectIds", maxInitiativeProjectsN)
			}
			for _, r := range in.RemoveProjectIDs {
				rid, err := uuid.Parse(strings.TrimSpace(r))
				if err != nil {
					return httpx.Invalid("removeProjectIds must be UUIDs: %q", r)
				}
				if slices.Contains(add, rid) {
					return httpx.Invalid("a project cannot be in both addProjectIds and removeProjectIds")
				}
				remove = append(remove, rid)
			}
			changed := false
			for _, pr := range add {
				n, err := q.InsertInitiativeProject(ctx, dbq.InsertInitiativeProjectParams{OrgID: org.ID, InitiativeID: id, ProjectID: pr})
				if err != nil {
					return fmt.Errorf("add initiative project: %w", err)
				}
				changed = changed || n > 0
			}
			for _, pr := range remove {
				n, err := q.DeleteInitiativeProject(ctx, dbq.DeleteInitiativeProjectParams{OrgID: org.ID, InitiativeID: id, ProjectID: pr})
				if err != nil {
					return fmt.Errorf("remove initiative project: %w", err)
				}
				changed = changed || n > 0
			}
			if changed {
				changes, attachedOnly = append(changes, "projects"), attachedOnly+1
			}
		}
		if len(changes) == 0 {
			return nil
		}
		var updated dbq.Initiative
		if len(changes) == attachedOnly {
			updated, err = q.TouchInitiative(ctx, dbq.TouchInitiativeParams{OrgID: org.ID, ID: id})
		} else {
			updated, err = q.UpdateInitiative(ctx, next)
		}
		if err != nil {
			return initiativeWriteErr(err, "update initiative")
		}
		scope := initiativeEventScope(updated.TeamID)
		if !eqPtr(cur.TeamID, updated.TeamID) {
			scope = eitherScope(initiativeEventScope(cur.TeamID), scope)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeUpdated, EntityType: "initiative", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "changes": changes, "version": updated.Version}}, scope)
		return err
	})
	if err != nil {
		return Initiative{}, err
	}
	return s.getInitiative(ctx, org, id)
}

// DeleteInitiative removes an initiative (T99 #11). Its links, label
// assignments and resources go by foreign key; no project is touched.
func (s *Service) DeleteInitiative(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// The delete clears parent_id of the children (T145 #8), so it meets the tree lock first.
		if err := lockInitiativeTree(ctx, tx, org.ID); err != nil {
			return err
		}
		cur, err := q.LockInitiative(ctx, dbq.LockInitiativeParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "initiative")
		}
		// LAUN-382 (decisions-T135 #3): a document on the initiative keeps it.
		docs, err := q.CountInitiativeDocuments(ctx, dbq.CountInitiativeDocumentsParams{OrgID: org.ID, InitiativeID: &id})
		if err != nil {
			return fmt.Errorf("count initiative documents: %w", err)
		}
		if docs > 0 {
			return conflict("initiative still has %d document(s); move them to another parent first (PATCH the document)", docs)
		}
		// The children stay and become roots (the foreign key sets parent_id NULL); each gets a new version.
		if err := q.BumpInitiativeChildren(ctx, dbq.BumpInitiativeChildrenParams{OrgID: org.ID, ParentID: &id}); err != nil {
			return fmt.Errorf("bump initiative children: %w", err)
		}
		if err := q.DeleteInitiative(ctx, dbq.DeleteInitiativeParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete initiative: %w", err)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeDeleted, EntityType: "initiative", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id}}, initiativeEventScope(cur.TeamID))
		return err
	})
}

// --- resources -------------------------------------------------------------

// The label and URL rules are the project resource rules (validateResourceLabel,
// validateResourceURL in project_resources.go): one rule for every resource link.

// ListInitiativeResources lists an initiative's resources. A document
// resource whose document the caller cannot see is left out (T99 #13).
func (s *Service) ListInitiativeResources(ctx context.Context, org *auth.Org, id uuid.UUID) (httpx.Page[InitiativeResource], error) {
	if err := s.initiativeVisible(ctx, org, id); err != nil {
		return httpx.Page[InitiativeResource]{}, err
	}
	items, err := s.initiativeResources(ctx, org, id, nil)
	return httpx.Page[InitiativeResource]{Items: items}, err
}

// initiativeResources reads the visible resources of one initiative (or only one).
func (s *Service) initiativeResources(ctx context.Context, org *auth.Org, initiativeID uuid.UUID, only *uuid.UUID) ([]InitiativeResource, error) {
	args := []any{org.ID, initiativeID}
	arg := func(v any) string { args = append(args, v); return "$" + strconv.Itoa(len(args)) }
	extra := ""
	if only != nil {
		extra = " AND r.id = " + arg(*only)
	}
	rows, err := s.pool.Query(ctx, `/* scope: project */
SELECT r.id, r.label, r.url, d.id, d.slug, d.title, r.created_at, r.updated_at
FROM initiative_resources r
LEFT JOIN documents d ON d.org_id = r.org_id AND d.id = r.document_id
WHERE r.org_id = $1 AND r.initiative_id = $2`+extra+` AND (r.document_id IS NULL OR `+documentScope(org, "d", arg)+`)
ORDER BY r.created_at, r.id`, args...)
	if err != nil {
		return nil, fmt.Errorf("list initiative resources: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (InitiativeResource, error) {
		var x InitiativeResource
		var did *uuid.UUID
		var slug, title *string
		if err := r.Scan(&x.ID, &x.Label, &x.URL, &did, &slug, &title, &x.CreatedAt, &x.UpdatedAt); err != nil {
			return x, err
		}
		if did != nil && slug != nil && title != nil {
			x.Document = &InitiativeDocumentRef{ID: *did, Slug: *slug, Title: *title}
		}
		return x, nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan initiative resources: %w", err)
	}
	return items, nil
}

// CreateInitiativeResourceInput is the POST .../resources body: a link (label
// and url) or a document (documentId; the label defaults to its title).
type CreateInitiativeResourceInput struct {
	Label      string  `json:"label"`
	URL        string  `json:"url"`
	DocumentID *string `json:"documentId"`
}

// touchInitiativeResources bumps the initiative and emits initiative.updated
// with "resources" (the last statement of the transaction).
func touchInitiativeResources(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal, cur dbq.Initiative) error {
	updated, err := q.TouchInitiative(ctx, dbq.TouchInitiativeParams{OrgID: org.ID, ID: cur.ID})
	if err != nil {
		return fmt.Errorf("touch initiative: %w", err)
	}
	_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.InitiativeUpdated, EntityType: "initiative", EntityID: cur.ID,
		ActorID: &p.UserID, Payload: map[string]any{"id": cur.ID, "changes": []string{"resources"}, "version": updated.Version}},
		initiativeEventScope(cur.TeamID))
	return err
}

// CreateInitiativeResource adds a link or a document to an initiative.
func (s *Service) CreateInitiativeResource(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in CreateInitiativeResourceInput) (InitiativeResource, error) {
	hasDoc := in.DocumentID != nil && strings.TrimSpace(*in.DocumentID) != ""
	if hasDoc == (strings.TrimSpace(in.URL) != "") {
		return InitiativeResource{}, httpx.Invalid("send either url (with label) or documentId")
	}
	var rid uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockInitiative(ctx, dbq.LockInitiativeParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "initiative")
		}
		var row dbq.InsertInitiativeResourceParams
		row.OrgID, row.InitiativeID, row.CreatedBy = org.ID, id, &p.UserID
		label := strings.TrimSpace(in.Label)
		if hasDoc {
			did, err := uuid.Parse(strings.TrimSpace(*in.DocumentID))
			if err != nil {
				return httpx.Invalid("documentId must be a UUID")
			}
			doc, err := q.GetDocumentTitleForLink(ctx, dbq.GetDocumentTitleForLinkParams{OrgID: org.ID, ID: did})
			if err != nil {
				return invalidRef(err, "unknown documentId")
			}
			if label == "" {
				label = doc.Title
			}
			row.DocumentID = &did
		} else {
			u, err := validateResourceURL(in.URL)
			if err != nil {
				return err
			}
			row.Url = &u
		}
		if row.Label, err = validateResourceLabel(label); err != nil {
			return err
		}
		n, err := q.CountInitiativeResources(ctx, dbq.CountInitiativeResourcesParams{OrgID: org.ID, InitiativeID: id})
		if err != nil {
			return fmt.Errorf("count initiative resources: %w", err)
		}
		if n >= maxInitiativeResources {
			return conflict("an initiative has at most %d resources", maxInitiativeResources)
		}
		r, err := q.InsertInitiativeResource(ctx, row)
		if err != nil {
			return fmt.Errorf("insert initiative resource: %w", err)
		}
		rid = r.ID
		return touchInitiativeResources(ctx, q, org, p, cur)
	})
	if err != nil {
		return InitiativeResource{}, err
	}
	return s.oneInitiativeResource(ctx, org, id, rid)
}

func (s *Service) oneInitiativeResource(ctx context.Context, org *auth.Org, id, rid uuid.UUID) (InitiativeResource, error) {
	items, err := s.initiativeResources(ctx, org, id, &rid)
	if err != nil {
		return InitiativeResource{}, err
	}
	if len(items) == 0 {
		return InitiativeResource{}, httpx.NotFound("resource")
	}
	return items[0], nil
}

// UpdateInitiativeResourceInput is the PATCH .../resources/{id} body. A link
// takes label and url; a document resource takes label only.
type UpdateInitiativeResourceInput struct {
	Label httpx.Opt[string] `json:"label"`
	URL   httpx.Opt[string] `json:"url"`
}

// UpdateInitiativeResource edits a resource.
func (s *Service) UpdateInitiativeResource(ctx context.Context, org *auth.Org, p *auth.Principal, id, rid uuid.UUID, in UpdateInitiativeResourceInput) (InitiativeResource, error) {
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockInitiative(ctx, dbq.LockInitiativeParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "initiative")
		}
		r, err := q.GetInitiativeResource(ctx, dbq.GetInitiativeResourceParams{OrgID: org.ID, InitiativeID: id, ID: rid})
		if err != nil {
			return notFound(err, "resource")
		}
		next := dbq.UpdateInitiativeResourceParams{OrgID: org.ID, InitiativeID: id, ID: rid, Label: r.Label, Url: r.Url}
		changed := false
		if in.Label.Set {
			if in.Label.Null {
				return httpx.Invalid("label cannot be null")
			}
			l, err := validateResourceLabel(in.Label.V)
			if err != nil {
				return err
			}
			if l != r.Label {
				next.Label, changed = l, true
			}
		}
		if in.URL.Set {
			if in.URL.Null || r.Url == nil {
				return httpx.Invalid("url can be changed on a link resource only, and cannot be null")
			}
			u, err := validateResourceURL(in.URL.V)
			if err != nil {
				return err
			}
			if u != *r.Url {
				next.Url, changed = &u, true
			}
		}
		if !changed {
			return nil
		}
		if _, err := q.UpdateInitiativeResource(ctx, next); err != nil {
			return fmt.Errorf("update initiative resource: %w", err)
		}
		return touchInitiativeResources(ctx, q, org, p, cur)
	})
	if err != nil {
		return InitiativeResource{}, err
	}
	return s.oneInitiativeResource(ctx, org, id, rid)
}

// DeleteInitiativeResource removes a resource.
func (s *Service) DeleteInitiativeResource(ctx context.Context, org *auth.Org, p *auth.Principal, id, rid uuid.UUID) error {
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockInitiative(ctx, dbq.LockInitiativeParams{OrgID: org.ID, ID: id})
		if err != nil {
			return notFound(err, "initiative")
		}
		if _, err := q.GetInitiativeResource(ctx, dbq.GetInitiativeResourceParams{OrgID: org.ID, InitiativeID: id, ID: rid}); err != nil {
			return notFound(err, "resource")
		}
		if err := q.DeleteInitiativeResource(ctx, dbq.DeleteInitiativeResourceParams{OrgID: org.ID, InitiativeID: id, ID: rid}); err != nil {
			return fmt.Errorf("delete initiative resource: %w", err)
		}
		return touchInitiativeResources(ctx, q, org, p, cur)
	})
}

// initiativeWriteErr maps the one race the resolve step cannot see: the lead team
// was deleted between resolveTeam and the write (the delete holds FOR UPDATE on
// the team row, our insert waits on its KEY SHARE, then the foreign key fails).
// That is a clean 400 like any unknown team, never a 500.
func initiativeWriteErr(err error, what string) error {
	if database.IsPgCode(err, database.CodeForeignKeyViolation) && database.ConstraintName(err) == "initiatives_team_fk" {
		return httpx.Invalid("unknown team")
	}
	if database.IsPgCode(err, database.CodeForeignKeyViolation) && database.ConstraintName(err) == "initiatives_parent_fk" {
		return httpx.Invalid("unknown parent initiative")
	}
	return fmt.Errorf("%s: %w", what, err)
}
