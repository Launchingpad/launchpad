package tracker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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

// Issue templates (LAUN-255, decisions-T79-issue-templates.md). A template is
// DATA: a name and defaults that a new issue takes for every field the request
// leaves out. It is an org template (no team: no state, no team label) or a
// team template, and a team has at most one default template, which the web
// create dialog starts from. Writes are admin scope; members read.

const (
	// maxIssueTemplatesPerScope caps the org templates, and the templates of
	// each team.
	maxIssueTemplatesPerScope = 50
	maxIssueTemplateLabels    = 20
	// maxIssueTemplateSubs caps the sub-issue templates of one template (decisions-T112 #2).
	maxIssueTemplateSubs = 10
	maxIssueTemplateName = 100
	// maxIssueTemplateDescription: a list holds up to 50 templates per scope, each with its text.
	maxIssueTemplateDescription = 20000
)

// IssueTemplate is one template as the API shows it.
type IssueTemplate struct {
	ID          uuid.UUID   `json:"id"`
	TeamID      *uuid.UUID  `json:"teamId"`
	TeamKey     *string     `json:"teamKey"`
	Name        string      `json:"name"`
	Title       string      `json:"title"`
	Description string      `json:"description"`
	Priority    *int        `json:"priority"`
	Estimate    *int32      `json:"estimate"`
	AssigneeID  *uuid.UUID  `json:"assigneeId"`
	ProjectID   *uuid.UUID  `json:"projectId"`
	StateID     *uuid.UUID  `json:"stateId"`
	LabelIDs    []uuid.UUID `json:"labelIds"`
	// SubTemplateIDs (LAUN-360, decisions-T112): the templates whose issues a create makes as sub-issues, in order.
	SubTemplateIDs []uuid.UUID `json:"subTemplateIds"`
	IsDefault      bool        `json:"isDefault"`
	CreatedAt      time.Time   `json:"createdAt"`
	UpdatedAt      time.Time   `json:"updatedAt"`
}

// IssueTemplateInput is the POST body. Team is a key or id; empty makes an org
// template.
type IssueTemplateInput struct {
	Team           string      `json:"team"`
	Name           string      `json:"name"`
	Title          string      `json:"title"`
	Description    string      `json:"description"`
	Priority       *int        `json:"priority"`
	Estimate       *int32      `json:"estimate"`
	AssigneeID     *uuid.UUID  `json:"assigneeId"`
	ProjectID      *uuid.UUID  `json:"projectId"`
	StateID        *uuid.UUID  `json:"stateId"`
	LabelIDs       []uuid.UUID `json:"labelIds"`
	SubTemplateIDs []uuid.UUID `json:"subTemplateIds"`
	IsDefault      bool        `json:"isDefault"`
}

// UpdateIssueTemplateInput is the PATCH body: an absent field stays, null
// clears a nullable one. The scope (team) never changes.
type UpdateIssueTemplateInput struct {
	Name           httpx.Opt[string]      `json:"name"`
	Title          httpx.Opt[string]      `json:"title"`
	Description    httpx.Opt[string]      `json:"description"`
	Priority       httpx.Opt[int]         `json:"priority"`
	Estimate       httpx.Opt[int32]       `json:"estimate"`
	AssigneeID     httpx.Opt[uuid.UUID]   `json:"assigneeId"`
	ProjectID      httpx.Opt[uuid.UUID]   `json:"projectId"`
	StateID        httpx.Opt[uuid.UUID]   `json:"stateId"`
	LabelIDs       httpx.Opt[[]uuid.UUID] `json:"labelIds"`
	SubTemplateIDs httpx.Opt[[]uuid.UUID] `json:"subTemplateIds"`
	IsDefault      httpx.Opt[bool]        `json:"isDefault"`
}

func templateName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if strings.ContainsRune(v, 0) {
		return "", httpx.Invalid("name must not hold a NUL character")
	}
	if n := utf8.RuneCountInString(v); n < 1 || n > maxIssueTemplateName {
		return "", httpx.Invalid("name must be 1-%d characters", maxIssueTemplateName)
	}
	return v, nil
}

func templateText(field, v string, max int) error {
	if strings.ContainsRune(v, 0) {
		return httpx.Invalid("%s must not hold a NUL character", field)
	}
	if utf8.RuneCountInString(v) > max {
		return httpx.Invalid("%s must be at most %d characters", field, max)
	}
	return nil
}

// tmplFields is a template's values while one write builds them.
type tmplFields struct {
	name, title, description string
	priority                 *int16
	estimate                 *int32
	assignee, project, state *uuid.UUID
	labels                   []uuid.UUID
	isDefault                bool
}

func (f tmplFields) validate() error {
	if err := templateText("title", f.title, 500); err != nil {
		return err
	}
	if err := templateText("description", f.description, maxIssueTemplateDescription); err != nil {
		return err
	}
	if len(f.labels) > maxIssueTemplateLabels {
		return httpx.Invalid("a template holds at most %d labels", maxIssueTemplateLabels)
	}
	return nil
}

func priorityPtr(p *int) (*int16, error) {
	if p == nil {
		return nil, nil
	}
	v, err := validatePriority(*p)
	if err != nil {
		return nil, err
	}
	return &v, nil
}

// checkTemplateRefs applies the issue field rules to the references of a
// template (decisions-T79 #4): each must be a row of this org the writer sees;
// a state belongs to the template's team (an org template has none); a label
// is an org label or a label of the template's team. A reference to another
// org's row, or one the caller cannot see, is 400 (a body reference).
func checkTemplateRefs(ctx context.Context, q *dbq.Queries, org *auth.Org, teamID *uuid.UUID, f *tmplFields) error {
	all, ids := org.Access.Args()
	if err := validateEstimate(f.estimate); err != nil {
		return err
	}
	if f.state != nil {
		if teamID == nil {
			return httpx.Invalid("an org template has no state: states belong to one team")
		}
		st, err := q.GetStateByID(ctx, dbq.GetStateByIDParams{OrgID: org.ID, ID: *f.state, AllTeams: all, TeamIds: ids})
		if err != nil {
			return invalidRef(err, "unknown stateId")
		}
		if st.TeamID != *teamID || st.ArchivedAt != nil {
			return httpx.Invalid("stateId is not a state of the template's team")
		}
	}
	if f.project != nil {
		if _, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: *f.project, AllTeams: all, TeamIds: ids}); err != nil {
			return invalidRef(err, "unknown projectId")
		}
	}
	if f.assignee != nil {
		if _, err := q.GetTemplateAssigneeUsername(ctx, dbq.GetTemplateAssigneeUsernameParams{OrgID: org.ID, UserID: *f.assignee}); err != nil {
			return invalidRef(err, "assigneeId is not a member of this org")
		}
	}
	if len(f.labels) > 0 {
		found, err := q.FindLabels(ctx, dbq.FindLabelsParams{OrgID: org.ID, TeamID: teamID, Ids: f.labels, Names: []string{}})
		if err != nil {
			return fmt.Errorf("find labels: %w", err)
		}
		ok := map[uuid.UUID]bool{}
		for _, l := range found {
			ok[l.ID] = true
		}
		for _, id := range f.labels {
			if !ok[id] {
				return httpx.Invalid("unknown label %s", id)
			}
		}
	}
	return nil
}

func dedupeIDs(in []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(in))
	seen := map[uuid.UUID]bool{}
	for _, id := range in {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func templateFromRow(r dbq.ListIssueTemplatesRow, labels, subs []uuid.UUID) IssueTemplate {
	var prio *int
	if r.Priority != nil {
		v := int(*r.Priority)
		prio = &v
	}
	if labels == nil {
		labels = []uuid.UUID{}
	}
	if subs == nil {
		subs = []uuid.UUID{}
	}
	return IssueTemplate{ID: r.ID, TeamID: r.TeamID, TeamKey: r.TeamKey, Name: r.Name, Title: r.Title, Description: r.Description,
		Priority: prio, Estimate: r.Estimate, AssigneeID: r.AssigneeID, ProjectID: r.ProjectID, StateID: r.StateID,
		LabelIDs: labels, SubTemplateIDs: subs, IsDefault: r.IsDefault, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt}
}

// hideInvisibleProjects nulls the project id of templates whose project the
// caller cannot see (decisions-T79 #6): the id must not name a hidden project.
func hideInvisibleProjects(ctx context.Context, q *dbq.Queries, org *auth.Org, ts []IssueTemplate) error {
	all, ids := org.Access.Args()
	seen := map[uuid.UUID]bool{}
	for i := range ts {
		pid := ts[i].ProjectID
		if pid == nil {
			continue
		}
		ok, cached := seen[*pid]
		if !cached {
			_, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: *pid, AllTeams: all, TeamIds: ids})
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return fmt.Errorf("template project: %w", err)
			}
			ok = err == nil
			seen[*pid] = ok
		}
		if !ok {
			ts[i].ProjectID = nil
		}
	}
	return nil
}

func templateSubMap(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	out := map[uuid.UUID][]uuid.UUID{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListIssueTemplateSubRows(ctx, dbq.ListIssueTemplateSubRowsParams{OrgID: orgID, TemplateIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list template subs: %w", err)
	}
	for _, r := range rows {
		out[r.TemplateID] = append(out[r.TemplateID], r.SubTemplateID)
	}
	return out, nil
}

func templateLabelMap(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, ids []uuid.UUID) (map[uuid.UUID][]uuid.UUID, error) {
	out := map[uuid.UUID][]uuid.UUID{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListIssueTemplateLabelRows(ctx, dbq.ListIssueTemplateLabelRowsParams{OrgID: orgID, TemplateIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list template labels: %w", err)
	}
	for _, r := range rows {
		out[r.TemplateID] = append(out[r.TemplateID], r.LabelID)
	}
	return out, nil
}

// ListIssueTemplates lists the org templates and the templates of the teams the
// caller sees. team (key or id) narrows to the org templates plus that team's;
// a hidden or unknown team is 404.
func (s *Service) ListIssueTemplates(ctx context.Context, org *auth.Org, team string) ([]IssueTemplate, error) {
	all, ids := org.Access.Args()
	var teamID *uuid.UUID
	if strings.TrimSpace(team) != "" {
		t, err := resolveTeam(ctx, s.q, org, team)
		if err != nil {
			return nil, notFound(err, "team")
		}
		teamID = &t.ID
	}
	rows, err := s.q.ListIssueTemplates(ctx, dbq.ListIssueTemplatesParams{OrgID: org.ID, TeamID: teamID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list issue templates: %w", err)
	}
	tids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		tids = append(tids, r.ID)
	}
	labels, err := templateLabelMap(ctx, s.q, org.ID, tids)
	if err != nil {
		return nil, err
	}
	subs, err := templateSubMap(ctx, s.q, org.ID, tids)
	if err != nil {
		return nil, err
	}
	out := make([]IssueTemplate, 0, len(rows))
	for _, r := range rows {
		out = append(out, templateFromRow(dbq.ListIssueTemplatesRow(r), labels[r.ID], subs[r.ID]))
	}
	if err := hideInvisibleProjects(ctx, s.q, org, out); err != nil {
		return nil, err
	}
	return out, nil
}

// GetIssueTemplate reads one template. A template of a hidden team and one of
// another org are 404.
func (s *Service) GetIssueTemplate(ctx context.Context, org *auth.Org, id uuid.UUID) (IssueTemplate, error) {
	return s.getIssueTemplate(ctx, s.q, org, id)
}

func (s *Service) getIssueTemplate(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID) (IssueTemplate, error) {
	all, ids := org.Access.Args()
	r, err := q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
	if err != nil {
		return IssueTemplate{}, notFound(err, "issue template")
	}
	labels, err := templateLabelMap(ctx, q, org.ID, []uuid.UUID{id})
	if err != nil {
		return IssueTemplate{}, err
	}
	subs, err := templateSubMap(ctx, q, org.ID, []uuid.UUID{id})
	if err != nil {
		return IssueTemplate{}, err
	}
	one := []IssueTemplate{templateFromRow(dbq.ListIssueTemplatesRow(r), labels[id], subs[id])}
	if err := hideInvisibleProjects(ctx, q, org, one); err != nil {
		return IssueTemplate{}, err
	}
	return one[0], nil
}

func templateScopeLock(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, teamID *uuid.UUID) error {
	key := "issue_templates:" + orgID.String()
	if teamID != nil {
		key += ":" + teamID.String()
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		return fmt.Errorf("lock issue templates: %w", err)
	}
	return nil
}

func templateEvent(typ string, id uuid.UUID, teamID *uuid.UUID, actor uuid.UUID) (events.Event, events.Scope) {
	sc := events.ScopeOrg()
	if teamID != nil {
		sc = events.ScopeTeams(*teamID)
	}
	return events.Event{Type: typ, EntityType: "issue_template", EntityID: id, ActorID: &actor,
		Payload: map[string]any{"id": id, "teamId": teamID}}, sc
}

func setTemplateLabels(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID, labels []uuid.UUID) error {
	if err := q.DeleteIssueTemplateLabels(ctx, dbq.DeleteIssueTemplateLabelsParams{OrgID: orgID, TemplateID: id}); err != nil {
		return fmt.Errorf("clear template labels: %w", err)
	}
	for _, l := range labels {
		if err := q.InsertIssueTemplateLabel(ctx, dbq.InsertIssueTemplateLabelParams{OrgID: orgID, TemplateID: id, LabelID: l}); err != nil {
			return fmt.Errorf("insert template label: %w", err)
		}
	}
	return nil
}

// setTemplateSubs replaces the sub-issue templates of template id (decisions-T112 #2 to #4). Each must be a
// template the writer sees, in the org scope or the scope of the parent's team (an org template lists org
// templates only), with a title (a sub-issue needs one: the server never invents it), and must hold no subs of its
// own. A template that is itself a sub cannot list subs: one level. It runs under the scope lock of the parent.
func setTemplateSubs(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID, teamID *uuid.UUID, subs []uuid.UUID) error {
	all, ids := org.Access.Args()
	if len(subs) > maxIssueTemplateSubs {
		return httpx.Invalid("a template holds at most %d sub-issue templates", maxIssueTemplateSubs)
	}
	if len(subs) > 0 {
		isSub, err := q.IssueTemplateIsSub(ctx, dbq.IssueTemplateIsSubParams{OrgID: org.ID, SubTemplateID: id})
		if err != nil {
			return fmt.Errorf("template is sub: %w", err)
		}
		if isSub {
			return httpx.Invalid("a sub-issue template cannot list sub-issue templates of its own")
		}
	}
	for _, sid := range subs {
		if sid == id {
			return httpx.Invalid("a template cannot be its own sub-issue template")
		}
		st, err := q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: sid, AllTeams: all, TeamIds: ids})
		if err != nil {
			return invalidRef(err, "unknown sub-issue template %s", sid)
		}
		if st.TeamID != nil && (teamID == nil || *st.TeamID != *teamID) {
			return httpx.Invalid("sub-issue template %s belongs to another team", sid)
		}
		if strings.TrimSpace(st.Title) == "" {
			return httpx.Invalid("sub-issue template %q has no title", st.Name)
		}
		has, err := q.IssueTemplateHasSubs(ctx, dbq.IssueTemplateHasSubsParams{OrgID: org.ID, TemplateID: sid})
		if err != nil {
			return fmt.Errorf("template has subs: %w", err)
		}
		if has {
			return httpx.Invalid("sub-issue template %q lists sub-issue templates of its own", st.Name)
		}
	}
	if err := q.DeleteIssueTemplateSubs(ctx, dbq.DeleteIssueTemplateSubsParams{OrgID: org.ID, TemplateID: id}); err != nil {
		return fmt.Errorf("clear template subs: %w", err)
	}
	for i, sid := range subs {
		if err := q.InsertIssueTemplateSub(ctx, dbq.InsertIssueTemplateSubParams{OrgID: org.ID, TemplateID: id, SubTemplateID: sid, Position: int16(i)}); err != nil {
			return fmt.Errorf("insert template sub: %w", err)
		}
	}
	return nil
}

// CreateIssueTemplate makes a template (admin scope, checked by the route).
// Names are unique in a scope, ignoring case (409).
func (s *Service) CreateIssueTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, in IssueTemplateInput) (IssueTemplate, error) {
	name, err := templateName(in.Name)
	if err != nil {
		return IssueTemplate{}, err
	}
	prio, err := priorityPtr(in.Priority)
	if err != nil {
		return IssueTemplate{}, err
	}
	f := tmplFields{name: name, title: in.Title, description: in.Description, priority: prio, estimate: in.Estimate,
		assignee: in.AssigneeID, project: in.ProjectID, state: in.StateID, labels: dedupeIDs(in.LabelIDs), isDefault: in.IsDefault}
	if err := f.validate(); err != nil {
		return IssueTemplate{}, err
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
		if f.isDefault && teamID == nil {
			return httpx.Invalid("only a team template can be the default")
		}
		if err := checkTemplateRefs(ctx, q, org, teamID, &f); err != nil {
			return err
		}
		if err := templateScopeLock(ctx, tx, org.ID, teamID); err != nil {
			return err
		}
		n, err := q.CountIssueTemplates(ctx, dbq.CountIssueTemplatesParams{OrgID: org.ID, TeamID: teamID})
		if err != nil {
			return fmt.Errorf("count issue templates: %w", err)
		}
		if n >= maxIssueTemplatesPerScope {
			return httpx.Invalid("a scope holds at most %d templates", maxIssueTemplatesPerScope)
		}
		if f.isDefault {
			if err := q.ClearTeamDefaultTemplate(ctx, dbq.ClearTeamDefaultTemplateParams{OrgID: org.ID, TeamID: teamID, ID: uuid.Nil}); err != nil {
				return fmt.Errorf("clear default template: %w", err)
			}
		}
		row, err := q.InsertIssueTemplate(ctx, dbq.InsertIssueTemplateParams{OrgID: org.ID, TeamID: teamID, Name: f.name, Title: f.title,
			Description: f.description, Priority: f.priority, Estimate: f.estimate, AssigneeID: f.assignee, ProjectID: f.project,
			StateID: f.state, IsDefault: f.isDefault})
		if err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("a template named %q already exists in this scope", f.name)
			}
			return fmt.Errorf("insert issue template: %w", err)
		}
		id = row.ID
		if err := setTemplateLabels(ctx, q, org.ID, id, f.labels); err != nil {
			return err
		}
		if len(in.SubTemplateIDs) > 0 {
			if err := setTemplateSubs(ctx, q, org, id, teamID, dedupeIDs(in.SubTemplateIDs)); err != nil {
				return err
			}
		}
		ev, sc := templateEvent(events.IssueTemplateCreated, id, teamID, p.UserID)
		_, err = events.Emit(ctx, q, org.ID, ev, sc)
		return err
	})
	if err != nil {
		return IssueTemplate{}, err
	}
	return s.GetIssueTemplate(ctx, org, id)
}

// UpdateIssueTemplate changes a template under its row lock.
func (s *Service) UpdateIssueTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in UpdateIssueTemplateInput) (IssueTemplate, error) {
	all, ids := org.Access.Args()
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Lock order everywhere (decisions-T79 #3): the scope lock first, then the
		// row. The scope is read without a lock; the locked read confirms the row.
		peek, err := q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "issue template")
		}
		if err := templateScopeLock(ctx, tx, org.ID, peek.TeamID); err != nil {
			return err
		}
		cur, err := q.LockIssueTemplate(ctx, dbq.LockIssueTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "issue template")
		}
		labels, err := templateLabelMap(ctx, q, org.ID, []uuid.UUID{id})
		if err != nil {
			return err
		}
		f := tmplFields{name: cur.Name, title: cur.Title, description: cur.Description, priority: cur.Priority, estimate: cur.Estimate,
			assignee: cur.AssigneeID, project: cur.ProjectID, state: cur.StateID, labels: labels[id], isDefault: cur.IsDefault}
		if in.Name.Set {
			if in.Name.Null {
				return httpx.Invalid("name cannot be null")
			}
			if f.name, err = templateName(in.Name.V); err != nil {
				return err
			}
		}
		if in.Title.Set {
			if in.Title.Null {
				return httpx.Invalid("title cannot be null")
			}
			f.title = in.Title.V
		}
		if in.Description.Set {
			if in.Description.Null {
				return httpx.Invalid("description cannot be null")
			}
			f.description = in.Description.V
		}
		if in.Priority.Set {
			if f.priority = nil; !in.Priority.Null {
				if f.priority, err = priorityPtr(&in.Priority.V); err != nil {
					return err
				}
			}
		}
		if in.Estimate.Set {
			if f.estimate = nil; !in.Estimate.Null {
				v := in.Estimate.V
				f.estimate = &v
			}
		}
		if in.AssigneeID.Set {
			if f.assignee = nil; !in.AssigneeID.Null {
				v := in.AssigneeID.V
				f.assignee = &v
			}
		}
		if in.ProjectID.Set {
			if f.project = nil; !in.ProjectID.Null {
				v := in.ProjectID.V
				f.project = &v
			}
		}
		if in.StateID.Set {
			if f.state = nil; !in.StateID.Null {
				v := in.StateID.V
				f.state = &v
			}
		}
		if in.LabelIDs.Set {
			f.labels = dedupeIDs(in.LabelIDs.V) // null clears
		}
		if in.IsDefault.Set {
			if in.IsDefault.Null {
				return httpx.Invalid("isDefault cannot be null")
			}
			f.isDefault = in.IsDefault.V
		}
		if f.isDefault && cur.TeamID == nil {
			return httpx.Invalid("only a team template can be the default")
		}
		if err := f.validate(); err != nil {
			return err
		}
		// Only what this PATCH changed is checked (decisions-T79 #4): a stored
		// default that went stale (an archived label, a left member) must not
		// block an edit of the name, and may be removed.
		chk := f
		same := func(a, b *uuid.UUID) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
		if same(chk.state, cur.StateID) {
			chk.state = nil
		}
		if same(chk.project, cur.ProjectID) {
			chk.project = nil
		}
		if same(chk.assignee, cur.AssigneeID) {
			chk.assignee = nil
		}
		chk.labels = nil
		for _, l := range f.labels {
			if !slices.Contains(labels[id], l) {
				chk.labels = append(chk.labels, l)
			}
		}
		if err := checkTemplateRefs(ctx, q, org, cur.TeamID, &chk); err != nil {
			return err
		}
		if f.isDefault && cur.TeamID != nil {
			if err := q.ClearTeamDefaultTemplate(ctx, dbq.ClearTeamDefaultTemplateParams{OrgID: org.ID, TeamID: cur.TeamID, ID: id}); err != nil {
				return fmt.Errorf("clear default template: %w", err)
			}
		}
		if _, err := q.UpdateIssueTemplate(ctx, dbq.UpdateIssueTemplateParams{OrgID: org.ID, ID: id, Name: f.name, Title: f.title,
			Description: f.description, Priority: f.priority, Estimate: f.estimate, AssigneeID: f.assignee, ProjectID: f.project,
			StateID: f.state, IsDefault: f.isDefault}); err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("a template named %q already exists in this scope", f.name)
			}
			return fmt.Errorf("update issue template: %w", err)
		}
		if in.LabelIDs.Set {
			if err := setTemplateLabels(ctx, q, org.ID, id, f.labels); err != nil {
				return err
			}
		}
		if in.SubTemplateIDs.Set {
			if err := setTemplateSubs(ctx, q, org, id, cur.TeamID, dedupeIDs(in.SubTemplateIDs.V)); err != nil { // null clears
				return err
			}
		}
		ev, sc := templateEvent(events.IssueTemplateUpdated, id, cur.TeamID, p.UserID)
		_, err = events.Emit(ctx, q, org.ID, ev, sc)
		return err
	})
	if err != nil {
		return IssueTemplate{}, err
	}
	return s.GetIssueTemplate(ctx, org, id)
}

// DeleteIssueTemplate removes a template and its label rows. Issues made from
// it keep their own values: an issue holds no link to its template.
func (s *Service) DeleteIssueTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	all, ids := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		peek, err := q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "issue template")
		}
		if err := templateScopeLock(ctx, tx, org.ID, peek.TeamID); err != nil {
			return err
		}
		cur, err := q.LockIssueTemplate(ctx, dbq.LockIssueTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "issue template")
		}
		if err := q.DeleteIssueTemplate(ctx, dbq.DeleteIssueTemplateParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete issue template: %w", err)
		}
		ev, sc := templateEvent(events.IssueTemplateDeleted, id, cur.TeamID, p.UserID)
		_, err = events.Emit(ctx, q, org.ID, ev, sc)
		return err
	})
}

// applyIssueTemplate fills the fields a create request left out from the
// template in.TemplateID (decisions-T79 #7). An explicit field always wins: a
// non-empty description, state, assignee or labels, a non-nil priority,
// estimate or project. The title is never taken from a template. A default
// that no longer fits (an archived state or label, a deactivated assignee, a
// project the caller cannot see) is dropped, not an error. A template of
// another team is 400; an unknown, hidden or other-org template is 400
// (a body reference).
func (s *Service) applyIssueTemplate(ctx context.Context, org *auth.Org, in CreateIssueInput) (CreateIssueInput, error) {
	if in.TemplateID == nil || strings.TrimSpace(in.Team) == "" {
		return in, nil // no template; or no team, which the create refuses next
	}
	all, ids := org.Access.Args()
	t, err := s.q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: *in.TemplateID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return in, invalidRef(err, "unknown templateId")
	}
	team, err := resolveTeam(ctx, s.q, org, in.Team)
	if err != nil {
		return in, nil // the create answers for the team
	}
	if t.TeamID != nil && *t.TeamID != team.ID {
		return in, httpx.Invalid("templateId is a template of another team")
	}
	if in.Description == "" {
		in.Description = t.Description
	}
	if in.Priority == nil && t.Priority != nil {
		v := int(*t.Priority)
		in.Priority = &v
	}
	if in.Estimate == nil {
		in.Estimate = t.Estimate
	}
	if in.State == "" && t.StateID != nil {
		st, err := s.q.GetStateByID(ctx, dbq.GetStateByIDParams{OrgID: org.ID, ID: *t.StateID, AllTeams: all, TeamIds: ids})
		if err == nil && st.TeamID == team.ID && st.ArchivedAt == nil {
			in.State = st.ID.String()
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return in, fmt.Errorf("template state: %w", err)
		}
	}
	if in.Assignee == "" && t.AssigneeID != nil {
		name, err := s.q.GetTemplateAssigneeUsername(ctx, dbq.GetTemplateAssigneeUsernameParams{OrgID: org.ID, UserID: *t.AssigneeID})
		if err == nil {
			in.Assignee = name
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return in, fmt.Errorf("template assignee: %w", err)
		}
	}
	// A milestone in the request belongs to its own project: the template's
	// project would not match it.
	if in.ProjectID == nil && in.MilestoneID == nil && t.ProjectID != nil {
		_, err := s.q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: *t.ProjectID, AllTeams: all, TeamIds: ids})
		if err == nil {
			in.ProjectID = t.ProjectID
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return in, fmt.Errorf("template project: %w", err)
		}
	}
	if len(in.Labels) == 0 {
		lm, err := templateLabelMap(ctx, s.q, org.ID, []uuid.UUID{t.ID})
		if err != nil {
			return in, err
		}
		if want := lm[t.ID]; len(want) > 0 {
			found, err := s.q.FindLabels(ctx, dbq.FindLabelsParams{OrgID: org.ID, TeamID: &team.ID, Ids: want, Names: []string{}})
			if err != nil {
				return in, fmt.Errorf("template labels: %w", err)
			}
			for _, l := range found {
				in.Labels = append(in.Labels, l.ID.String())
			}
		}
	}
	return in, nil
}

// subIssueTemplates resolves in.SubIssueTemplateID into the sub-issue templates a create makes, before the issue
// exists, so a bad id is a 400 and nothing is made (decisions-T112 #5). A template of another team, an unknown,
// hidden or other-org one is 400, as templateId. A sub whose title went empty is dropped.
func (s *Service) subIssueTemplates(ctx context.Context, org *auth.Org, in CreateIssueInput) ([]dbq.GetIssueTemplateRow, error) {
	if in.SubIssueTemplateID == nil || strings.TrimSpace(in.Team) == "" {
		return nil, nil
	}
	// A request that names a parent would make grandchildren: refused (decisions-T112 #5).
	if strings.TrimSpace(in.Parent) != "" {
		return nil, httpx.Invalid("subIssueTemplateId cannot be combined with parent: sub-issues of a sub-issue are not made")
	}
	all, ids := org.Access.Args()
	t, err := s.q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: *in.SubIssueTemplateID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, invalidRef(err, "unknown subIssueTemplateId")
	}
	team, err := resolveTeam(ctx, s.q, org, in.Team)
	if err != nil {
		return nil, nil // the create answers for the team
	}
	if t.TeamID != nil && *t.TeamID != team.ID {
		return nil, httpx.Invalid("subIssueTemplateId is a template of another team")
	}
	lm, err := templateSubMap(ctx, s.q, org.ID, []uuid.UUID{t.ID})
	if err != nil {
		return nil, err
	}
	var out []dbq.GetIssueTemplateRow
	for _, sid := range lm[t.ID] {
		st, err := s.q.GetIssueTemplate(ctx, dbq.GetIssueTemplateParams{OrgID: org.ID, ID: sid, AllTeams: all, TeamIds: ids})
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("sub-issue template: %w", err)
		}
		if strings.TrimSpace(st.Title) != "" {
			out = append(out, st)
		}
	}
	return out, nil
}

// createTemplateSubIssues makes one sub-issue per sub-issue template under parent, each with its template
// applied (decisions-T112 #5). Each is its own create after the parent exists (the parent stands if one fails:
// the inputs were checked before). Sub-issues of sub-issues are never made.
func (s *Service) createTemplateSubIssues(ctx context.Context, org *auth.Org, p *auth.Principal, in CreateIssueInput, parent uuid.UUID, subs []dbq.GetIssueTemplateRow) {
	// The parent's transaction marked the request's idempotency claim committed; these creates must not claim again.
	ctx = database.WithoutIdempotencyClaim(ctx)
	failed := 0
	for _, st := range subs {
		tid := st.ID
		if _, err := s.CreateIssue(ctx, org, p, CreateIssueInput{Team: in.Team, Title: st.Title, Parent: parent.String(), TemplateID: &tid}); err != nil {
			failed++
		}
	}
	if failed > 0 {
		// Ids and counts only: never a title or a text (decisions-T112 #5).
		slog.Warn("issue create: sub-issues from a template failed", "org_id", org.ID, "issue_id", parent,
			"template_id", in.SubIssueTemplateID, "failed", failed, "total", len(subs), "code", "sub_issue_create_failed")
	}
}
