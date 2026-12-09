package tracker

import (
	"context"
	"errors"
	"fmt"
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

// Project templates (LAUN-278, decisions-T98-project-templates.md). A template
// is DATA: the starting values of a project plus preset milestones and preset
// issues. A caller reads a template only when it sees every team the template
// names; writes are admin scope. Creating a project with templateId builds
// everything in one transaction (CreateProject).

const (
	maxProjectTemplatesPerScope = 50
	maxProjectTemplateTeams     = 10
	maxProjectTemplateMilestone = 20
	maxProjectTemplateIssues    = 100
	maxProjectTemplateIssueLbl  = 20
	maxProjectTemplateName      = 100
	maxProjectTemplateDesc      = 20000
	maxProjectTemplateContent   = 100000
	maxOffsetDays               = 3650
)

// ProjectTemplateMilestone is a preset milestone. The target is a number of
// days after the day the project is made.
type ProjectTemplateMilestone struct {
	Name             string `json:"name"`
	Description      string `json:"description"`
	TargetOffsetDays *int   `json:"targetOffsetDays,omitempty"`
}

// ProjectTemplateSubIssue is a preset sub-issue: one level, in its parent's
// milestone.
type ProjectTemplateSubIssue struct {
	TeamID        uuid.UUID   `json:"teamId"`
	Title         string      `json:"title"`
	Description   string      `json:"description"`
	Priority      *int        `json:"priority,omitempty"`
	Estimate      *int32      `json:"estimate,omitempty"`
	StateID       *uuid.UUID  `json:"stateId,omitempty"`
	AssigneeID    *uuid.UUID  `json:"assigneeId,omitempty"`
	LabelIDs      []uuid.UUID `json:"labelIds,omitempty"`
	DueOffsetDays *int        `json:"dueOffsetDays,omitempty"`
}

// ProjectTemplateIssue is a preset issue. MilestoneIndex is the position in
// the template's milestones.
type ProjectTemplateIssue struct {
	TeamID         uuid.UUID                 `json:"teamId"`
	Title          string                    `json:"title"`
	Description    string                    `json:"description"`
	Priority       *int                      `json:"priority,omitempty"`
	Estimate       *int32                    `json:"estimate,omitempty"`
	StateID        *uuid.UUID                `json:"stateId,omitempty"`
	AssigneeID     *uuid.UUID                `json:"assigneeId,omitempty"`
	LabelIDs       []uuid.UUID               `json:"labelIds,omitempty"`
	MilestoneIndex *int                      `json:"milestoneIndex,omitempty"`
	DueOffsetDays  *int                      `json:"dueOffsetDays,omitempty"`
	SubIssues      []ProjectTemplateSubIssue `json:"subIssues,omitempty"`
}

// ProjectTemplate is one template as the API shows it.
type ProjectTemplate struct {
	ID               uuid.UUID                  `json:"id"`
	TeamID           *uuid.UUID                 `json:"teamId"`
	TeamKey          *string                    `json:"teamKey"`
	Name             string                     `json:"name"`
	Description      string                     `json:"description"`
	Content          string                     `json:"content"`
	Emoji            *string                    `json:"emoji"`
	StatusID         *uuid.UUID                 `json:"statusId"`
	LeadID           *uuid.UUID                 `json:"leadId"`
	StartOffsetDays  *int                       `json:"startOffsetDays"`
	TargetOffsetDays *int                       `json:"targetOffsetDays"`
	TeamIDs          []uuid.UUID                `json:"teamIds"`
	LabelIDs         []uuid.UUID                `json:"labelIds"`
	Milestones       []ProjectTemplateMilestone `json:"milestones"`
	Issues           []ProjectTemplateIssue     `json:"issues"`
	CreatedAt        time.Time                  `json:"createdAt"`
	UpdatedAt        time.Time                  `json:"updatedAt"`
}

// ProjectTemplateInput is the POST body. Team (a key or id) empty makes an org
// template.
type ProjectTemplateInput struct {
	Team             string                     `json:"team"`
	Name             string                     `json:"name"`
	Description      string                     `json:"description"`
	Content          string                     `json:"content"`
	Emoji            string                     `json:"emoji"`
	StatusID         *uuid.UUID                 `json:"statusId"`
	LeadID           *uuid.UUID                 `json:"leadId"`
	StartOffsetDays  *int                       `json:"startOffsetDays"`
	TargetOffsetDays *int                       `json:"targetOffsetDays"`
	TeamIDs          []uuid.UUID                `json:"teamIds"`
	LabelIDs         []uuid.UUID                `json:"labelIds"`
	Milestones       []ProjectTemplateMilestone `json:"milestones"`
	Issues           []ProjectTemplateIssue     `json:"issues"`
}

// UpdateProjectTemplateInput is the PATCH body: an absent field stays, null
// clears a nullable one or empties a set. The scope (team) never changes.
type UpdateProjectTemplateInput struct {
	Name             httpx.Opt[string]                     `json:"name"`
	Description      httpx.Opt[string]                     `json:"description"`
	Content          httpx.Opt[string]                     `json:"content"`
	Emoji            httpx.Opt[string]                     `json:"emoji"`
	StatusID         httpx.Opt[uuid.UUID]                  `json:"statusId"`
	LeadID           httpx.Opt[uuid.UUID]                  `json:"leadId"`
	StartOffsetDays  httpx.Opt[int]                        `json:"startOffsetDays"`
	TargetOffsetDays httpx.Opt[int]                        `json:"targetOffsetDays"`
	TeamIDs          httpx.Opt[[]uuid.UUID]                `json:"teamIds"`
	LabelIDs         httpx.Opt[[]uuid.UUID]                `json:"labelIds"`
	Milestones       httpx.Opt[[]ProjectTemplateMilestone] `json:"milestones"`
	Issues           httpx.Opt[[]ProjectTemplateIssue]     `json:"issues"`
}

// ptBody is a template's content while one write builds it.
type ptBody struct {
	name, description, content string
	emoji                      *string
	status, lead               *uuid.UUID
	startOff, targetOff        *int
	teams, labels              []uuid.UUID
	milestones                 []ProjectTemplateMilestone
	issues                     []ProjectTemplateIssue
}

func ptText(field, v string, max int) error {
	if strings.ContainsRune(v, 0) {
		return httpx.Invalid("%s must not hold a NUL character", field)
	}
	if !utf8.ValidString(v) {
		return httpx.Invalid("%s must be valid UTF-8", field)
	}
	if utf8.RuneCountInString(v) > max {
		return httpx.Invalid("%s must be at most %d characters", field, max)
	}
	return nil
}

func ptOffset(field string, v *int) error {
	if v != nil && (*v < 0 || *v > maxOffsetDays) {
		return httpx.Invalid("%s must be 0-%d days", field, maxOffsetDays)
	}
	return nil
}

func ptName(v string) (string, error) {
	v = strings.TrimSpace(v)
	if err := ptText("name", v, maxProjectTemplateName); err != nil {
		return "", err
	}
	if n := utf8.RuneCountInString(v); n < 1 || n > maxProjectTemplateName {
		return "", httpx.Invalid("name must be 1-%d characters", maxProjectTemplateName)
	}
	return v, nil
}

// issueFields is the part a preset issue and a sub-issue share.
type issueFields struct {
	team          uuid.UUID
	title         string
	description   string
	priority      *int
	estimate      *int32
	state         *uuid.UUID
	assignee      *uuid.UUID
	labels        []uuid.UUID
	dueOffsetDays *int
}

func (i ProjectTemplateIssue) fields() issueFields {
	return issueFields{i.TeamID, i.Title, i.Description, i.Priority, i.Estimate, i.StateID, i.AssigneeID, i.LabelIDs, i.DueOffsetDays}
}

func (i ProjectTemplateSubIssue) fields() issueFields {
	return issueFields{i.TeamID, i.Title, i.Description, i.Priority, i.Estimate, i.StateID, i.AssigneeID, i.LabelIDs, i.DueOffsetDays}
}

// validate checks a body and normalises what it can (decisions-T98 #4, #7).
// scopeTeam is the template's scope team (nil for an org template). Existence
// checks use the writer's access; the writer is an admin, who sees every team.
func (b *ptBody) validate(ctx context.Context, q *dbq.Queries, org *auth.Org, scopeTeam *uuid.UUID) error {
	var err error
	if b.name, err = ptName(b.name); err != nil {
		return err
	}
	if err := ptText("description", b.description, maxProjectTemplateDesc); err != nil {
		return err
	}
	if err := ptText("content", b.content, maxProjectTemplateContent); err != nil {
		return err
	}
	if b.emoji != nil {
		if b.emoji, err = normalizeProjectEmoji(*b.emoji); err != nil {
			return err
		}
	}
	if err := ptOffset("startOffsetDays", b.startOff); err != nil {
		return err
	}
	if err := ptOffset("targetOffsetDays", b.targetOff); err != nil {
		return err
	}
	if b.startOff != nil && b.targetOff != nil && *b.targetOff < *b.startOff {
		return httpx.Invalid("targetOffsetDays is before startOffsetDays")
	}
	// Teams: deduped, the scope team included, each a team of this org.
	b.teams = dedupeIDs(b.teams)
	if scopeTeam != nil && !slices.Contains(b.teams, *scopeTeam) {
		b.teams = append(b.teams, *scopeTeam)
	}
	if len(b.teams) > maxProjectTemplateTeams {
		return httpx.Invalid("a template names at most %d teams", maxProjectTemplateTeams)
	}
	for _, t := range b.teams {
		if _, err := resolveTeam(ctx, q, org, t.String()); err != nil {
			return invalidRef(err, "unknown team %s", t)
		}
	}
	// Project labels (share-locked in id order, T28 #10).
	b.labels = dedupeIDs(b.labels)
	if len(b.labels) > maxProjectLabels {
		return httpx.Invalid("at most %d labels per template", maxProjectLabels)
	}
	if len(b.labels) > 0 {
		found, err := q.LockProjectLabelsByID(ctx, dbq.LockProjectLabelsByIDParams{OrgID: org.ID, Ids: b.labels})
		if err != nil {
			return fmt.Errorf("lock project labels: %w", err)
		}
		if len(found) != len(b.labels) {
			return httpx.Invalid("unknown project label in labelIds")
		}
	}
	if b.status != nil {
		if _, err := q.GetProjectStatus(ctx, dbq.GetProjectStatusParams{OrgID: org.ID, ID: *b.status}); err != nil {
			return invalidRef(err, "unknown statusId")
		}
	}
	if b.lead != nil {
		if _, err := q.ProjectTemplateMember(ctx, dbq.ProjectTemplateMemberParams{OrgID: org.ID, UserID: *b.lead}); err != nil {
			return invalidRef(err, "leadId is not a member of this org")
		}
	}
	// Milestones.
	if len(b.milestones) > maxProjectTemplateMilestone {
		return httpx.Invalid("a template holds at most %d milestones", maxProjectTemplateMilestone)
	}
	for i := range b.milestones {
		m := &b.milestones[i]
		if err := ptText("milestone name", m.Name, 255); err != nil {
			return httpx.Invalid("milestone %d: %s", i+1, err.Error())
		}
		if m.Name, err = validateProjectName(m.Name); err != nil {
			return httpx.Invalid("milestone %d: %s", i+1, err.Error())
		}
		if err := ptText("milestone description", m.Description, maxProjectTemplateDesc); err != nil {
			return err
		}
		if err := ptOffset("milestone targetOffsetDays", m.TargetOffsetDays); err != nil {
			return err
		}
	}
	// Issues and sub-issues.
	total := len(b.issues)
	for _, i := range b.issues {
		total += len(i.SubIssues)
	}
	if total > maxProjectTemplateIssues {
		return httpx.Invalid("a template holds at most %d preset issues, sub-issues included", maxProjectTemplateIssues)
	}
	for i := range b.issues {
		is := &b.issues[i]
		if is.MilestoneIndex != nil && (*is.MilestoneIndex < 0 || *is.MilestoneIndex >= len(b.milestones)) {
			return httpx.Invalid("issue %d: milestoneIndex is not a milestone of this template", i+1)
		}
		f := is.fields()
		if err := b.checkIssue(ctx, q, org, &f); err != nil {
			return nested(err, fmt.Sprintf("issue %d", i+1))
		}
		is.Title, is.LabelIDs = f.title, f.labels
		for j := range is.SubIssues {
			sub := &is.SubIssues[j]
			sf := sub.fields()
			if err := b.checkIssue(ctx, q, org, &sf); err != nil {
				return nested(err, fmt.Sprintf("issue %d, sub-issue %d", i+1, j+1))
			}
			sub.Title, sub.LabelIDs = sf.title, sf.labels
		}
	}
	return nil
}

// nested puts where a 400 came from in front of its message. An error that is
// not a 400 (a 5xx, a conflict) passes through with its own status.
func nested(err error, where string) error {
	var he *httpx.Error
	if errors.As(err, &he) && he.Status == 400 {
		return httpx.Invalid("%s: %s", where, he.Msg)
	}
	return err
}

// checkIssue applies the issue field rules to one preset issue.
func (b *ptBody) checkIssue(ctx context.Context, q *dbq.Queries, org *auth.Org, f *issueFields) error {
	var err error
	if f.title, err = validateTitle(f.title); err != nil {
		return err
	}
	if err := ptText("title", f.title, 255); err != nil {
		return err
	}
	if err := ptText("description", f.description, maxProjectTemplateDesc); err != nil {
		return err
	}
	if f.priority != nil {
		if _, err := validatePriority(*f.priority); err != nil {
			return err
		}
	}
	if err := validateEstimate(f.estimate); err != nil {
		return err
	}
	if err := ptOffset("dueOffsetDays", f.dueOffsetDays); err != nil {
		return err
	}
	if !slices.Contains(b.teams, f.team) {
		return httpx.Invalid("teamId is not one of the template's teams")
	}
	if f.state != nil {
		all, ids := org.Access.Args()
		st, err := q.GetStateByID(ctx, dbq.GetStateByIDParams{OrgID: org.ID, ID: *f.state, AllTeams: all, TeamIds: ids})
		if err != nil {
			return invalidRef(err, "unknown stateId")
		}
		if st.TeamID != f.team {
			return httpx.Invalid("stateId is not a state of the issue's team")
		}
	}
	if f.assignee != nil {
		if _, err := q.ProjectTemplateMember(ctx, dbq.ProjectTemplateMemberParams{OrgID: org.ID, UserID: *f.assignee}); err != nil {
			return invalidRef(err, "assigneeId is not a member of this org")
		}
	}
	f.labels = dedupeIDs(f.labels)
	if len(f.labels) > maxProjectTemplateIssueLbl {
		return httpx.Invalid("an issue holds at most %d labels", maxProjectTemplateIssueLbl)
	}
	if len(f.labels) > 0 {
		found, err := q.ProjectTemplateIssueLabelsFound(ctx, dbq.ProjectTemplateIssueLabelsFoundParams{OrgID: org.ID, Ids: f.labels, TeamID: &f.team})
		if err != nil {
			return fmt.Errorf("find issue labels: %w", err)
		}
		if len(found) != len(f.labels) {
			return httpx.Invalid("unknown label in labelIds")
		}
	}
	return nil
}

// ptRow is the template columns every read query returns.
type ptRow struct {
	ID               uuid.UUID
	OrgID            uuid.UUID
	TeamID           *uuid.UUID
	TeamKey          *string
	Name             string
	Description      string
	Content          string
	Emoji            *string
	StatusID         *uuid.UUID
	LeadID           *uuid.UUID
	StartOffsetDays  *int32
	TargetOffsetDays *int32
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func i32p(v *int32) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

func i16p(v *int16) *int {
	if v == nil {
		return nil
	}
	n := int(*v)
	return &n
}

// assembleProjectTemplates reads the children of the given rows (already read
// with the caller's scope) and builds the API shapes, in row order.
func assembleProjectTemplates(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, rows []ptRow) ([]ProjectTemplate, error) {
	ids := make([]uuid.UUID, 0, len(rows))
	for _, r := range rows {
		ids = append(ids, r.ID)
	}
	out := make([]ProjectTemplate, 0, len(rows))
	if len(ids) == 0 {
		return out, nil
	}
	teamRows, err := q.ListProjectTemplateTeamRows(ctx, dbq.ListProjectTemplateTeamRowsParams{OrgID: orgID, TemplateIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list template teams: %w", err)
	}
	labelRows, err := q.ListProjectTemplateLabelRows(ctx, dbq.ListProjectTemplateLabelRowsParams{OrgID: orgID, TemplateIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list template labels: %w", err)
	}
	msRows, err := q.ListProjectTemplateMilestoneRows(ctx, dbq.ListProjectTemplateMilestoneRowsParams{OrgID: orgID, TemplateIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list template milestones: %w", err)
	}
	isRows, err := q.ListProjectTemplateIssueRows(ctx, dbq.ListProjectTemplateIssueRowsParams{OrgID: orgID, TemplateIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list template issues: %w", err)
	}
	issueIDs := make([]uuid.UUID, 0, len(isRows))
	for _, r := range isRows {
		issueIDs = append(issueIDs, r.ID)
	}
	ilRows, err := q.ListProjectTemplateIssueLabelRows(ctx, dbq.ListProjectTemplateIssueLabelRowsParams{OrgID: orgID, IssueIds: issueIDs})
	if err != nil {
		return nil, fmt.Errorf("list template issue labels: %w", err)
	}
	issueLabels := map[uuid.UUID][]uuid.UUID{}
	for _, r := range ilRows {
		issueLabels[r.IssueID] = append(issueLabels[r.IssueID], r.LabelID)
	}
	teams := map[uuid.UUID][]uuid.UUID{}
	for _, r := range teamRows {
		teams[r.TemplateID] = append(teams[r.TemplateID], r.TeamID)
	}
	labels := map[uuid.UUID][]uuid.UUID{}
	for _, r := range labelRows {
		labels[r.TemplateID] = append(labels[r.TemplateID], r.LabelID)
	}
	milestones := map[uuid.UUID][]ProjectTemplateMilestone{}
	msIndex := map[uuid.UUID]int{} // milestone id -> position in its template's list
	for _, r := range msRows {
		msIndex[r.ID] = len(milestones[r.TemplateID])
		milestones[r.TemplateID] = append(milestones[r.TemplateID], ProjectTemplateMilestone{
			Name: r.Name, Description: r.Description, TargetOffsetDays: i32p(r.TargetOffsetDays)})
	}
	issues := map[uuid.UUID][]ProjectTemplateIssue{}
	top := map[uuid.UUID]int{} // issue id -> index in its template's top-level list
	for _, r := range isRows { // top-level first: the rows are in position order
		if r.ParentID != nil {
			continue
		}
		var mi *int
		if r.MilestoneID != nil {
			if i, ok := msIndex[*r.MilestoneID]; ok {
				mi = &i
			}
		}
		top[r.ID] = len(issues[r.TemplateID])
		issues[r.TemplateID] = append(issues[r.TemplateID], ProjectTemplateIssue{
			TeamID: r.TeamID, Title: r.Title, Description: r.Description, Priority: i16p(r.Priority), Estimate: r.Estimate,
			StateID: r.StateID, AssigneeID: r.AssigneeID, LabelIDs: issueLabels[r.ID], MilestoneIndex: mi,
			DueOffsetDays: i32p(r.DueOffsetDays)})
	}
	for _, r := range isRows {
		if r.ParentID == nil {
			continue
		}
		i, ok := top[*r.ParentID]
		if !ok {
			continue
		}
		p := &issues[r.TemplateID][i]
		p.SubIssues = append(p.SubIssues, ProjectTemplateSubIssue{
			TeamID: r.TeamID, Title: r.Title, Description: r.Description, Priority: i16p(r.Priority), Estimate: r.Estimate,
			StateID: r.StateID, AssigneeID: r.AssigneeID, LabelIDs: issueLabels[r.ID], DueOffsetDays: i32p(r.DueOffsetDays)})
	}
	nz := func(v []uuid.UUID) []uuid.UUID {
		if v == nil {
			return []uuid.UUID{}
		}
		return v
	}
	for _, r := range rows {
		ms, is := milestones[r.ID], issues[r.ID]
		if ms == nil {
			ms = []ProjectTemplateMilestone{}
		}
		if is == nil {
			is = []ProjectTemplateIssue{}
		}
		out = append(out, ProjectTemplate{ID: r.ID, TeamID: r.TeamID, TeamKey: r.TeamKey, Name: r.Name, Description: r.Description,
			Content: r.Content, Emoji: r.Emoji, StatusID: r.StatusID, LeadID: r.LeadID,
			StartOffsetDays: i32p(r.StartOffsetDays), TargetOffsetDays: i32p(r.TargetOffsetDays),
			TeamIDs: nz(teams[r.ID]), LabelIDs: nz(labels[r.ID]), Milestones: ms, Issues: is,
			CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
	}
	return out, nil
}

// ListProjectTemplates lists the templates whose teams the caller sees. team
// (key or id) narrows to the org templates plus that team's; a hidden or
// unknown team is 404.
func (s *Service) ListProjectTemplates(ctx context.Context, org *auth.Org, team string) ([]ProjectTemplate, error) {
	all, ids := org.Access.Args()
	var teamID *uuid.UUID
	if strings.TrimSpace(team) != "" {
		t, err := resolveTeam(ctx, s.q, org, team)
		if err != nil {
			return nil, notFound(err, "team")
		}
		teamID = &t.ID
	}
	rows, err := s.q.ListProjectTemplates(ctx, dbq.ListProjectTemplatesParams{OrgID: org.ID, TeamID: teamID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return nil, fmt.Errorf("list project templates: %w", err)
	}
	rs := make([]ptRow, 0, len(rows))
	for _, r := range rows {
		rs = append(rs, ptRow(r))
	}
	return assembleProjectTemplates(ctx, s.q, org.ID, rs)
}

// GetProjectTemplate reads one template. A template with a hidden team and one
// of another org are 404.
func (s *Service) GetProjectTemplate(ctx context.Context, org *auth.Org, id uuid.UUID) (ProjectTemplate, error) {
	return s.getProjectTemplate(ctx, s.q, org, id, false)
}

// getProjectTemplate reads a template. With share (the create path, inside a
// transaction) the row is read FOR SHARE: a PATCH or DELETE takes FOR UPDATE,
// so it cannot commit between the reads of the children and tear the template.
func (s *Service) getProjectTemplate(ctx context.Context, q *dbq.Queries, org *auth.Org, id uuid.UUID, share bool) (ProjectTemplate, error) {
	all, ids := org.Access.Args()
	var r dbq.GetProjectTemplateRow
	var err error
	if share {
		var sr dbq.ShareProjectTemplateRow
		sr, err = q.ShareProjectTemplate(ctx, dbq.ShareProjectTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		r = dbq.GetProjectTemplateRow(sr)
	} else {
		r, err = q.GetProjectTemplate(ctx, dbq.GetProjectTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
	}
	if err != nil {
		return ProjectTemplate{}, notFound(err, "project template")
	}
	ts, err := assembleProjectTemplates(ctx, q, org.ID, []ptRow{ptRow(r)})
	if err != nil {
		return ProjectTemplate{}, err
	}
	return ts[0], nil
}

func ptScopeLock(ctx context.Context, tx pgx.Tx, orgID uuid.UUID, teamID *uuid.UUID) error {
	key := "project_templates:" + orgID.String()
	if teamID != nil {
		key += ":" + teamID.String()
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key); err != nil {
		return fmt.Errorf("lock project templates: %w", err)
	}
	return nil
}

func ptEvent(typ string, id uuid.UUID, teams []uuid.UUID, actor uuid.UUID) pendingEvent {
	sc := events.ScopeOrg()
	if len(teams) > 0 {
		sc = events.ScopeAllTeams(teams...)
	}
	if teams == nil {
		teams = []uuid.UUID{}
	}
	return pendingEvent{ev: events.Event{Type: typ, EntityType: "project_template", EntityID: id, ActorID: &actor,
		Payload: map[string]any{"id": id, "teamIds": teams}}, scope: sc}
}

// writeBody replaces the template's teams, labels, milestones and preset
// issues with the body's (the row is written by the caller).
func writeProjectTemplateBody(ctx context.Context, q *dbq.Queries, orgID, id uuid.UUID, b *ptBody) error {
	for _, del := range []func() error{
		func() error {
			return q.DeleteProjectTemplateIssues(ctx, dbq.DeleteProjectTemplateIssuesParams{OrgID: orgID, TemplateID: id})
		},
		func() error {
			return q.DeleteProjectTemplateMilestones(ctx, dbq.DeleteProjectTemplateMilestonesParams{OrgID: orgID, TemplateID: id})
		},
		func() error {
			return q.DeleteProjectTemplateTeams(ctx, dbq.DeleteProjectTemplateTeamsParams{OrgID: orgID, TemplateID: id})
		},
		func() error {
			return q.DeleteProjectTemplateLabels(ctx, dbq.DeleteProjectTemplateLabelsParams{OrgID: orgID, TemplateID: id})
		},
	} {
		if err := del(); err != nil {
			return fmt.Errorf("clear project template: %w", err)
		}
	}
	for _, t := range b.teams {
		if err := q.InsertProjectTemplateTeam(ctx, dbq.InsertProjectTemplateTeamParams{OrgID: orgID, TemplateID: id, TeamID: t}); err != nil {
			return fmt.Errorf("insert template team: %w", err)
		}
	}
	for _, l := range b.labels {
		if err := q.InsertProjectTemplateLabel(ctx, dbq.InsertProjectTemplateLabelParams{OrgID: orgID, TemplateID: id, LabelID: l}); err != nil {
			return fmt.Errorf("insert template label: %w", err)
		}
	}
	msIDs := make([]uuid.UUID, 0, len(b.milestones))
	for i, m := range b.milestones {
		mid, err := q.InsertProjectTemplateMilestone(ctx, dbq.InsertProjectTemplateMilestoneParams{OrgID: orgID, TemplateID: id,
			Position: int32(i), Name: m.Name, Description: m.Description, TargetOffsetDays: intp32(m.TargetOffsetDays)})
		if err != nil {
			return fmt.Errorf("insert template milestone: %w", err)
		}
		msIDs = append(msIDs, mid)
	}
	pos := int32(0)
	insert := func(f issueFields, parent, milestone *uuid.UUID) (uuid.UUID, error) {
		var prio *int16
		if f.priority != nil {
			v := int16(*f.priority)
			prio = &v
		}
		iid, err := q.InsertProjectTemplateIssue(ctx, dbq.InsertProjectTemplateIssueParams{OrgID: orgID, TemplateID: id, TeamID: f.team,
			ParentID: parent, MilestoneID: milestone, Position: pos, Title: f.title, Description: f.description, Priority: prio,
			Estimate: f.estimate, StateID: f.state, AssigneeID: f.assignee, DueOffsetDays: intp32(f.dueOffsetDays)})
		if err != nil {
			return uuid.Nil, fmt.Errorf("insert template issue: %w", err)
		}
		pos++
		for _, l := range f.labels {
			if err := q.InsertProjectTemplateIssueLabel(ctx, dbq.InsertProjectTemplateIssueLabelParams{OrgID: orgID, IssueID: iid, LabelID: l}); err != nil {
				return uuid.Nil, fmt.Errorf("insert template issue label: %w", err)
			}
		}
		return iid, nil
	}
	for _, is := range b.issues {
		var ms *uuid.UUID
		if is.MilestoneIndex != nil {
			ms = &msIDs[*is.MilestoneIndex]
		}
		iid, err := insert(is.fields(), nil, ms)
		if err != nil {
			return err
		}
		for _, sub := range is.SubIssues {
			if _, err := insert(sub.fields(), &iid, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

func intp32(v *int) *int32 {
	if v == nil {
		return nil
	}
	n := int32(*v)
	return &n
}

func ptUniqueName(err error, name string) error {
	if database.IsPgCode(err, database.CodeUniqueViolation) {
		return conflict("a template named %q already exists in this scope", name)
	}
	return err
}

// CreateProjectTemplate makes a template (admin scope, checked by the route).
// Names are unique in a scope, ignoring case (409).
func (s *Service) CreateProjectTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, in ProjectTemplateInput) (ProjectTemplate, error) {
	var emoji *string
	if in.Emoji != "" {
		emoji = &in.Emoji
	}
	b := &ptBody{name: in.Name, description: in.Description, content: in.Content, emoji: emoji, status: in.StatusID, lead: in.LeadID,
		startOff: in.StartOffsetDays, targetOff: in.TargetOffsetDays, teams: in.TeamIDs, labels: in.LabelIDs,
		milestones: in.Milestones, issues: in.Issues}
	var id uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		var scopeTeam *uuid.UUID
		if strings.TrimSpace(in.Team) != "" {
			t, err := resolveTeam(ctx, q, org, in.Team)
			if err != nil {
				return invalidRef(err, "unknown team %q", in.Team)
			}
			scopeTeam = &t.ID
		}
		if err := ptScopeLock(ctx, tx, org.ID, scopeTeam); err != nil {
			return err
		}
		if err := b.validate(ctx, q, org, scopeTeam); err != nil {
			return err
		}
		n, err := q.CountProjectTemplates(ctx, dbq.CountProjectTemplatesParams{OrgID: org.ID, TeamID: scopeTeam})
		if err != nil {
			return fmt.Errorf("count project templates: %w", err)
		}
		if n >= maxProjectTemplatesPerScope {
			return httpx.Invalid("a scope holds at most %d templates", maxProjectTemplatesPerScope)
		}
		id, err = q.InsertProjectTemplate(ctx, dbq.InsertProjectTemplateParams{OrgID: org.ID, TeamID: scopeTeam, Name: b.name,
			Description: b.description, Content: b.content, Emoji: b.emoji, StatusID: b.status, LeadID: b.lead,
			StartOffsetDays: intp32(b.startOff), TargetOffsetDays: intp32(b.targetOff)})
		if err != nil {
			return ptUniqueName(fmt.Errorf("insert project template: %w", err), b.name)
		}
		if err := writeProjectTemplateBody(ctx, q, org.ID, id, b); err != nil {
			return err
		}
		return ptEvent(events.ProjectTemplateCreated, id, b.teams, p.UserID).emit(ctx, q, org.ID)
	})
	if err != nil {
		return ProjectTemplate{}, err
	}
	return s.GetProjectTemplate(ctx, org, id)
}

// UpdateProjectTemplate changes a template under its row lock. The body is the
// stored template merged with the changed fields, validated and written whole.
func (s *Service) UpdateProjectTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID, in UpdateProjectTemplateInput) (ProjectTemplate, error) {
	all, ids := org.Access.Args()
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// Lock order everywhere (decisions-T98 #18): the scope lock first, then the
		// row. The scope is read without a lock; the locked read confirms the row.
		peek, err := q.GetProjectTemplate(ctx, dbq.GetProjectTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "project template")
		}
		if err := ptScopeLock(ctx, tx, org.ID, peek.TeamID); err != nil {
			return err
		}
		cur, err := q.LockProjectTemplate(ctx, dbq.LockProjectTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "project template")
		}
		stored, err := assembleProjectTemplates(ctx, q, org.ID, []ptRow{{ID: cur.ID, TeamID: cur.TeamID, Name: cur.Name,
			Description: cur.Description, Content: cur.Content, Emoji: cur.Emoji, StatusID: cur.StatusID, LeadID: cur.LeadID,
			StartOffsetDays: cur.StartOffsetDays, TargetOffsetDays: cur.TargetOffsetDays, CreatedAt: cur.CreatedAt, UpdatedAt: cur.UpdatedAt}})
		if err != nil {
			return err
		}
		t := stored[0]
		b := &ptBody{name: t.Name, description: t.Description, content: t.Content, emoji: t.Emoji, status: t.StatusID, lead: t.LeadID,
			startOff: t.StartOffsetDays, targetOff: t.TargetOffsetDays, teams: t.TeamIDs, labels: t.LabelIDs,
			milestones: t.Milestones, issues: t.Issues}
		str := func(o httpx.Opt[string], field string, dst *string) error {
			if !o.Set {
				return nil
			}
			if o.Null {
				return httpx.Invalid("%s cannot be null", field)
			}
			*dst = o.V
			return nil
		}
		if err := str(in.Name, "name", &b.name); err != nil {
			return err
		}
		if err := str(in.Description, "description", &b.description); err != nil {
			return err
		}
		if err := str(in.Content, "content", &b.content); err != nil {
			return err
		}
		if in.Emoji.Set {
			if b.emoji = nil; !in.Emoji.Null {
				v := in.Emoji.V
				b.emoji = &v
			}
		}
		uid := func(o httpx.Opt[uuid.UUID], dst **uuid.UUID) {
			if o.Set {
				if *dst = nil; !o.Null {
					v := o.V
					*dst = &v
				}
			}
		}
		uid(in.StatusID, &b.status)
		uid(in.LeadID, &b.lead)
		num := func(o httpx.Opt[int], dst **int) {
			if o.Set {
				if *dst = nil; !o.Null {
					v := o.V
					*dst = &v
				}
			}
		}
		num(in.StartOffsetDays, &b.startOff)
		num(in.TargetOffsetDays, &b.targetOff)
		if in.TeamIDs.Set {
			b.teams = in.TeamIDs.V // null clears
		}
		if in.LabelIDs.Set {
			b.labels = in.LabelIDs.V
		}
		if in.Milestones.Set {
			if !in.Issues.Set && slices.ContainsFunc(b.issues, func(i ProjectTemplateIssue) bool { return i.MilestoneIndex != nil }) {
				return httpx.Invalid("send issues together with milestones: preset issues name a milestone by position")
			}
			b.milestones = in.Milestones.V
		}
		if in.Issues.Set {
			b.issues = in.Issues.V
		}
		if err := b.validate(ctx, q, org, cur.TeamID); err != nil {
			return err
		}
		if err := q.UpdateProjectTemplate(ctx, dbq.UpdateProjectTemplateParams{OrgID: org.ID, ID: id, Name: b.name,
			Description: b.description, Content: b.content, Emoji: b.emoji, StatusID: b.status, LeadID: b.lead,
			StartOffsetDays: intp32(b.startOff), TargetOffsetDays: intp32(b.targetOff)}); err != nil {
			return ptUniqueName(fmt.Errorf("update project template: %w", err), b.name)
		}
		if err := writeProjectTemplateBody(ctx, q, org.ID, id, b); err != nil {
			return err
		}
		// The readers before and after the change, as eitherScope does for a project.
		return ptEvent(events.ProjectTemplateUpdated, id, dedupeIDs(append(slices.Clone(t.TeamIDs), b.teams...)), p.UserID).emit(ctx, q, org.ID)
	})
	if err != nil {
		return ProjectTemplate{}, err
	}
	return s.GetProjectTemplate(ctx, org, id)
}

// DeleteProjectTemplate removes a template and its rows. A project made from it
// keeps its own values: a project holds no link to its template.
func (s *Service) DeleteProjectTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	all, ids := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		peek, err := q.GetProjectTemplate(ctx, dbq.GetProjectTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids})
		if err != nil {
			return notFound(err, "project template")
		}
		if err := ptScopeLock(ctx, tx, org.ID, peek.TeamID); err != nil {
			return err
		}
		if _, err := q.LockProjectTemplate(ctx, dbq.LockProjectTemplateParams{OrgID: org.ID, ID: id, AllTeams: all, TeamIds: ids}); err != nil {
			return notFound(err, "project template")
		}
		teamRows, err := q.ListProjectTemplateTeamRows(ctx, dbq.ListProjectTemplateTeamRowsParams{OrgID: org.ID, TemplateIds: []uuid.UUID{id}})
		if err != nil {
			return fmt.Errorf("list template teams: %w", err)
		}
		teams := make([]uuid.UUID, 0, len(teamRows))
		for _, r := range teamRows {
			teams = append(teams, r.TeamID)
		}
		if err := q.DeleteProjectTemplate(ctx, dbq.DeleteProjectTemplateParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete project template: %w", err)
		}
		return ptEvent(events.ProjectTemplateDeleted, id, teams, p.UserID).emit(ctx, q, org.ID)
	})
}

// templateDay is the day offsets count from: the UTC calendar day of the
// server clock (decisions-T98 #5).
func (s *Service) templateDay() time.Time {
	n := s.now().UTC()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func addDays(day time.Time, n int) time.Time { return day.AddDate(0, 0, n) }

// applyProjectTemplate fills the fields a create request left out from the
// template (decisions-T98 #12). An explicit request field always wins. The
// project dates come from the template offsets only when the request names
// neither date. The name is never taken from the template.
func (s *Service) applyProjectTemplate(ctx context.Context, q *dbq.Queries, t *ProjectTemplate, in CreateProjectInput,
	emoji *string, start, target *time.Time) (CreateProjectInput, *string, *time.Time, *time.Time, error) {
	if in.Description == "" {
		in.Description = t.Description
	}
	if in.Content == "" {
		in.Content = t.Content
	}
	if emoji == nil {
		emoji = t.Emoji
	}
	if in.State == "" && in.StatusID == "" && t.StatusID != nil {
		in.StatusID = t.StatusID.String() // a deleted status is NULL here: the default applies
	}
	if len(in.Teams) == 0 {
		for _, id := range t.TeamIDs {
			in.Teams = append(in.Teams, id.String())
		}
	}
	if in.LabelIDs == nil {
		for _, id := range t.LabelIDs {
			in.LabelIDs = append(in.LabelIDs, id.String())
		}
	}
	if start == nil && target == nil {
		day := s.templateDay()
		if t.StartOffsetDays != nil {
			d := addDays(day, *t.StartOffsetDays)
			start = &d
		}
		if t.TargetOffsetDays != nil {
			d := addDays(day, *t.TargetOffsetDays)
			target = &d
		}
		if err := checkDateOrder(start, target); err != nil {
			return in, emoji, start, target, err
		}
	}
	return in, emoji, start, target, nil
}

// lockTemplateIssueTeams takes the rank lock of every team that a preset issue
// belongs to, in team id order (decisions-T98 #13).
func lockTemplateIssueTeams(ctx context.Context, tx pgx.Tx, t *ProjectTemplate) error {
	var teams []uuid.UUID
	for _, i := range t.Issues {
		teams = append(teams, i.TeamID)
		for _, sub := range i.SubIssues {
			teams = append(teams, sub.TeamID)
		}
	}
	slices.SortFunc(teams, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	for _, id := range slices.Compact(teams) {
		if err := rankLock(ctx, tx, id); err != nil {
			return err
		}
	}
	return nil
}

// instantiateProjectTemplate makes the preset milestones and issues of t for
// the project id, in the caller's transaction, and returns their events (the
// caller emits them last). A stale reference is dropped, not an error
// (decisions-T98 #10).
func (s *Service) instantiateProjectTemplate(ctx context.Context, tx pgx.Tx, org *auth.Org, p *auth.Principal, t *ProjectTemplate,
	projectID uuid.UUID, scope events.Scope) ([]pendingEvent, error) {
	q := s.q.WithTx(tx)
	day := s.templateDay()
	var evs []pendingEvent
	msIDs := make([]uuid.UUID, 0, len(t.Milestones))
	for i, m := range t.Milestones {
		var target *time.Time
		if m.TargetOffsetDays != nil {
			d := addDays(day, *m.TargetOffsetDays)
			target = &d
		}
		row, err := q.InsertMilestone(ctx, dbq.InsertMilestoneParams{OrgID: org.ID, ProjectID: projectID, Name: m.Name,
			Description: m.Description, TargetDate: target, SortOrder: float64(i)})
		if err != nil {
			return nil, fmt.Errorf("insert milestone: %w", err)
		}
		msIDs = append(msIDs, row.ID)
		evs = append(evs, pendingEvent{ev: events.Event{Type: events.MilestoneCreated, EntityType: "milestone", EntityID: row.ID,
			ActorID: &p.UserID, Payload: map[string]any{"id": row.ID, "projectId": projectID, "name": m.Name}}, scope: scope})
	}
	all, ids := org.Access.Args()
	make1 := func(f issueFields, parent, milestone *uuid.UUID) (uuid.UUID, error) {
		in := CreateIssueInput{Team: f.team.String(), Title: f.title, Description: f.description, Priority: f.priority,
			Estimate: f.estimate, ProjectID: &projectID, MilestoneID: milestone}
		if parent != nil {
			in.Parent = parent.String()
		}
		if f.state != nil {
			st, err := q.GetStateByID(ctx, dbq.GetStateByIDParams{OrgID: org.ID, ID: *f.state, AllTeams: all, TeamIds: ids})
			if err == nil && st.TeamID == f.team && st.ArchivedAt == nil {
				in.State = st.ID.String()
			} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, fmt.Errorf("template state: %w", err)
			}
		}
		if f.assignee != nil {
			m, err := q.ProjectTemplateMember(ctx, dbq.ProjectTemplateMemberParams{OrgID: org.ID, UserID: *f.assignee})
			if err == nil && !m.Deactivated {
				in.Assignee = m.Username
			} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return uuid.Nil, fmt.Errorf("template assignee: %w", err)
			}
		}
		if len(f.labels) > 0 {
			found, err := q.FindLabels(ctx, dbq.FindLabelsParams{OrgID: org.ID, TeamID: &f.team, Ids: f.labels, Names: []string{}})
			if err != nil {
				return uuid.Nil, fmt.Errorf("template labels: %w", err)
			}
			for _, l := range found {
				in.Labels = append(in.Labels, l.ID.String())
			}
		}
		var due *time.Time
		if f.dueOffsetDays != nil {
			d := addDays(day, *f.dueOffsetDays)
			due = &d
		}
		priority := int16(0)
		if f.priority != nil {
			priority = int16(*f.priority)
		}
		id, _, pe, err := s.createIssueTx(ctx, tx, org, p, in, f.title, priority, due, rankPlan{})
		if err != nil {
			return uuid.Nil, err
		}
		evs = append(evs, pe)
		return id, nil
	}
	for _, is := range t.Issues {
		var ms *uuid.UUID
		if is.MilestoneIndex != nil && *is.MilestoneIndex < len(msIDs) {
			ms = &msIDs[*is.MilestoneIndex]
		}
		pid, err := make1(is.fields(), nil, ms)
		if err != nil {
			return nil, err
		}
		for _, sub := range is.SubIssues {
			if _, err := make1(sub.fields(), &pid, ms); err != nil {
				return nil, err
			}
		}
	}
	return evs, nil
}
