package tracker

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/httpx"
)

// SaveProjectAsTemplate (LAUN-380, decisions-T142): makes a project template
// from an existing project. It is the create route with the body read from the
// project, so every T98 rule (limits, locks, event, names) still applies.
//
// What the caller sees is all it copies. Teams are the project's teams the
// caller sees plus the teams of the copied issues (a hidden team's issues are
// left out); the template therefore names no hidden team (T98 #9). Dates become
// day offsets from the project start (or its creation day when it has none);
// a date before that day or more than 3650 days after it is left out.
type SaveProjectAsTemplateInput struct {
	Name string `json:"name"`
	// Team (a key or id) empty makes an org template, as POST /project-templates.
	Team string `json:"team"`
}

func ptTrunc(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// ptDayOffset is the whole days from base to d (both calendar days), or nil
// when d is nil, before base or more than maxOffsetDays after it.
func ptDayOffset(base time.Time, d *time.Time) *int {
	if d == nil {
		return nil
	}
	n := int(d.UTC().Truncate(24*time.Hour).Sub(base.UTC().Truncate(24*time.Hour)).Hours() / 24)
	if n < 0 || n > maxOffsetDays {
		return nil
	}
	return &n
}

func (s *Service) SaveProjectAsTemplate(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, in SaveProjectAsTemplateInput) (ProjectTemplate, error) {
	// The project, under the caller's access (hidden or other org is 404).
	args := []any{org.ID, projectID}
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)) }
	var (
		description, content string
		emoji                *string
		statusID             uuid.UUID
		leadID               *uuid.UUID
		start, target        *time.Time
		created              time.Time
	)
	err := s.pool.QueryRow(ctx, `/* scope: project */ SELECT p.description, p.content, p.emoji, p.status_id, p.lead_id, p.start_date, p.target_date, p.created_at
		FROM projects p WHERE p.org_id = $1 AND p.id = $2 AND `+projectScope(org, "p", arg), args...).
		Scan(&description, &content, &emoji, &statusID, &leadID, &start, &target, &created)
	if err != nil {
		return ProjectTemplate{}, notFound(err, "project")
	}
	base := created
	var startOff *int
	if start != nil {
		base = *start
		zero := 0
		startOff = &zero
	}
	in2 := ProjectTemplateInput{Team: in.Team, Name: in.Name, Description: ptTrunc(description, maxProjectTemplateDesc),
		Content: ptTrunc(content, maxProjectTemplateContent), StatusID: &statusID, LeadID: leadID,
		StartOffsetDays: startOff, TargetOffsetDays: ptDayOffset(base, target)}
	if emoji != nil {
		in2.Emoji = *emoji
	}

	all, ids := org.Access.Args()
	visible := func(team uuid.UUID) bool { return all || slices.Contains(ids, team) }

	// Teams the caller sees.
	rows, err := s.pool.Query(ctx, `/* scope: team */ SELECT team_id FROM project_teams WHERE org_id = $1 AND project_id = $2 ORDER BY team_id`, org.ID, projectID)
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: teams: %w", err)
	}
	teams, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: teams: %w", err)
	}
	for _, t := range teams {
		if visible(t) && len(in2.TeamIDs) < maxProjectTemplateTeams {
			in2.TeamIDs = append(in2.TeamIDs, t)
		}
	}
	// Project labels.
	rows, err = s.pool.Query(ctx, `/* scope: project */ SELECT label_id FROM project_label_assignments WHERE org_id = $1 AND project_id = $2 ORDER BY label_id LIMIT $3`,
		org.ID, projectID, maxProjectLabels)
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: labels: %w", err)
	}
	if in2.LabelIDs, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID]); err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: labels: %w", err)
	}
	// Milestones (open ones, in their order).
	rows, err = s.pool.Query(ctx, `/* scope: project */ SELECT id, name, description, target_date FROM milestones
		WHERE org_id = $1 AND project_id = $2 AND archived_at IS NULL ORDER BY sort_order, id LIMIT $3`, org.ID, projectID, maxProjectTemplateMilestone)
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: milestones: %w", err)
	}
	type msRow struct {
		id     uuid.UUID
		name   string
		desc   string
		target *time.Time
	}
	mrows, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (msRow, error) {
		var m msRow
		err := r.Scan(&m.id, &m.name, &m.desc, &m.target)
		return m, err
	})
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: milestones: %w", err)
	}
	msIndex := map[uuid.UUID]int{}
	for i, m := range mrows {
		msIndex[m.id] = i
		in2.Milestones = append(in2.Milestones, ProjectTemplateMilestone{Name: ptTrunc(m.name, 255),
			Description: ptTrunc(m.desc, maxProjectTemplateDesc), TargetOffsetDays: ptDayOffset(base, m.target)})
	}

	// Issues: open ones of teams the caller sees, not archived. State is not
	// copied (a new project starts at each team's default state).
	rows, err = s.pool.Query(ctx, `/* scope: team */ SELECT i.id, i.team_id, i.parent_id, i.milestone_id, i.title, i.description, i.priority, i.estimate, i.assignee_id, i.due_date
		FROM issues i JOIN workflow_states ws ON ws.org_id = i.org_id AND ws.id = i.state_id
		WHERE i.org_id = $1 AND i.project_id = $2 AND i.archived_at IS NULL AND ws.type NOT IN ('completed', 'canceled')
		AND ($3::bool OR i.team_id = ANY($4::uuid[]))
		ORDER BY i.created_at, i.id LIMIT 500`, org.ID, projectID, all, ids)
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: issues: %w", err)
	}
	type isRow struct {
		id, team  uuid.UUID
		parent    *uuid.UUID
		milestone *uuid.UUID
		title     string
		desc      string
		priority  int16
		estimate  *int32
		assignee  *uuid.UUID
		due       *time.Time
	}
	irows, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (isRow, error) {
		var i isRow
		err := r.Scan(&i.id, &i.team, &i.parent, &i.milestone, &i.title, &i.desc, &i.priority, &i.estimate, &i.assignee, &i.due)
		return i, err
	})
	if err != nil {
		return ProjectTemplate{}, fmt.Errorf("save project as template: issues: %w", err)
	}
	// Labels of those issues: org labels or the issue's own team's labels, not archived.
	labelsOf := map[uuid.UUID][]uuid.UUID{}
	if len(irows) > 0 {
		issueIDs := make([]uuid.UUID, len(irows))
		for i, r := range irows {
			issueIDs[i] = r.id
		}
		rows, err = s.pool.Query(ctx, `/* scope: team */ SELECT il.issue_id, il.label_id FROM issue_labels il
			JOIN issues i ON i.org_id = il.org_id AND i.id = il.issue_id
			JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
			WHERE il.org_id = $1 AND il.issue_id = ANY($2::uuid[]) AND l.archived_at IS NULL AND (l.team_id IS NULL OR l.team_id = i.team_id)
			ORDER BY il.issue_id, il.label_id`, org.ID, issueIDs)
		if err != nil {
			return ProjectTemplate{}, fmt.Errorf("save project as template: issue labels: %w", err)
		}
		type lr struct{ issue, label uuid.UUID }
		lrs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (lr, error) {
			var x lr
			err := r.Scan(&x.issue, &x.label)
			return x, err
		})
		if err != nil {
			return ProjectTemplate{}, fmt.Errorf("save project as template: issue labels: %w", err)
		}
		for _, x := range lrs {
			if len(labelsOf[x.issue]) < maxProjectTemplateIssueLbl {
				labelsOf[x.issue] = append(labelsOf[x.issue], x.label)
			}
		}
	}
	inSet := map[uuid.UUID]*isRow{}
	for i := range irows {
		inSet[irows[i].id] = &irows[i]
	}
	// A team of a copied issue joins the template's teams while there is room.
	teamOK := func(t uuid.UUID) bool {
		if slices.Contains(in2.TeamIDs, t) {
			return true
		}
		if len(in2.TeamIDs) >= maxProjectTemplateTeams {
			return false
		}
		in2.TeamIDs = append(in2.TeamIDs, t)
		return true
	}
	preset := func(r *isRow) (ProjectTemplateIssue, ProjectTemplateSubIssue) {
		var pr *int
		if r.priority > 0 {
			v := int(r.priority)
			pr = &v
		}
		d, off := ptTrunc(r.desc, maxProjectTemplateDesc), ptDayOffset(base, r.due)
		top := ProjectTemplateIssue{TeamID: r.team, Title: ptTrunc(r.title, 255), Description: d, Priority: pr, Estimate: r.estimate,
			AssigneeID: r.assignee, LabelIDs: labelsOf[r.id], DueOffsetDays: off}
		sub := ProjectTemplateSubIssue{TeamID: r.team, Title: top.Title, Description: d, Priority: pr, Estimate: r.estimate,
			AssigneeID: r.assignee, LabelIDs: labelsOf[r.id], DueOffsetDays: off}
		return top, sub
	}
	total := 0
	tops := map[uuid.UUID]int{} // issue id -> index in in2.Issues
	for i := range irows {
		r := &irows[i]
		if r.parent != nil && inSet[*r.parent] != nil {
			continue // a sub-issue; placed below
		}
		if total >= maxProjectTemplateIssues || !teamOK(r.team) {
			continue
		}
		top, _ := preset(r)
		if r.milestone != nil {
			if idx, ok := msIndex[*r.milestone]; ok {
				top.MilestoneIndex = &idx
			}
		}
		tops[r.id] = len(in2.Issues)
		in2.Issues = append(in2.Issues, top)
		total++
	}
	for i := range irows {
		r := &irows[i]
		if r.parent == nil || inSet[*r.parent] == nil {
			continue
		}
		idx, ok := tops[*r.parent]
		if !ok || total >= maxProjectTemplateIssues || !teamOK(r.team) {
			continue // a deeper level, or no room: one level only (T98 #4)
		}
		_, sub := preset(r)
		in2.Issues[idx].SubIssues = append(in2.Issues[idx].SubIssues, sub)
		total++
	}
	if strings.TrimSpace(in.Name) == "" {
		return ProjectTemplate{}, httpx.Invalid("name is required")
	}
	return s.CreateProjectTemplate(ctx, org, p, in2)
}
