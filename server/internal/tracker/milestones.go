package tracker

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Milestone delete and convert (LAUN-279, decisions-T66).

// DeleteMilestone removes a milestone. Its issues keep their project and lose
// the milestone: DetachMilestoneIssues clears milestone_id and bumps version and updated_at
// (LAUN-412); issues_milestone_fk is only a backstop. A hidden or
// other-org milestone is 404. The event holds ids and the name, never a count
// (a count would include issues of hidden teams, T20 #37).
func (s *Service) DeleteMilestone(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) error {
	scopeAll, scopeIDs := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		cur, err := q.LockMilestone(ctx, dbq.LockMilestoneParams{OrgID: org.ID, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return notFound(err, "milestone")
		}
		scope, err := projectEventScope(ctx, q, org.ID, cur.ProjectID)
		if err != nil {
			return err
		}
		if err := q.DetachMilestoneIssues(ctx, dbq.DetachMilestoneIssuesParams{OrgID: org.ID, MilestoneID: &id}); err != nil {
			return fmt.Errorf("delete milestone: detach issues: %w", err)
		}
		if err := q.DeleteMilestone(ctx, dbq.DeleteMilestoneParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("delete milestone: %w", err)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.MilestoneDeleted, EntityType: "milestone", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "projectId": cur.ProjectID, "name": cur.Name}}, scope)
		return err
	})
}

// ConvertMilestone makes a project from a milestone: the new project takes the
// name, the description and the target date, and the lead and the teams of the
// old project; the milestone's issues move to it; the milestone is deleted.
// It returns the new project. The events are project.created, then
// milestone.converted (the LAST statement), both with ids and the name only.
//
// A caller who does not see every team cannot convert a milestone of an
// org-wide project: the new project would be org-wide too, and such a caller
// may not make one (T20 #39).
func (s *Service) ConvertMilestone(ctx context.Context, org *auth.Org, p *auth.Principal, id uuid.UUID) (Project, error) {
	scopeAll, scopeIDs := org.Access.Args()
	var newID uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		ms, err := q.LockMilestone(ctx, dbq.LockMilestoneParams{OrgID: org.ID, ID: id, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return notFound(err, "milestone")
		}
		src, err := q.GetProject(ctx, dbq.GetProjectParams{OrgID: org.ID, ID: ms.ProjectID, AllTeams: scopeAll, TeamIds: scopeIDs})
		if err != nil {
			return notFound(err, "milestone")
		}
		teams, err := q.ListProjectTeamRows(ctx, dbq.ListProjectTeamRowsParams{OrgID: org.ID, ProjectID: src.ID})
		if err != nil {
			return fmt.Errorf("convert milestone: project teams: %w", err)
		}
		if !org.Access.All {
			// LAUN-279, decisions-T66 #4: a caller who does not see every team of the project, of its
			// issues in the milestone, or who would make an org-wide project, is refused. The text names
			// nothing hidden. The counts are read under the milestone lock.
			hidden := len(teams) == 0
			for _, t := range teams {
				if !org.Access.Can(t) {
					hidden = true
				}
			}
			if !hidden {
				n, err := q.CountMilestoneIssuesOutsideTeams(ctx, dbq.CountMilestoneIssuesOutsideTeamsParams{
					OrgID: org.ID, MilestoneID: &id, AllTeams: scopeAll, TeamIds: scopeIDs})
				if err != nil {
					return fmt.Errorf("convert milestone: count hidden issues: %w", err)
				}
				hidden = n > 0
			}
			if hidden {
				return httpx.Invalid("only a member who sees every team of this project can convert one of its milestones")
			}
		}
		st, err := resolveProjectStatus(ctx, q, org.ID, "", "", "planned")
		if err != nil {
			return err
		}
		started, completed, canceled := projectTimestamps(st.Kind, s.now(), nil, nil, nil)
		row, err := q.InsertProject(ctx, dbq.InsertProjectParams{OrgID: org.ID, Name: ms.Name, Description: ms.Description,
			State: st.Kind, StatusID: st.ID, LeadID: src.LeadID, TargetDate: ms.TargetDate,
			StartedAt: started, CompletedAt: completed, CanceledAt: canceled})
		if err != nil {
			return fmt.Errorf("convert milestone: insert project: %w", err)
		}
		newID = row.ID
		for _, t := range teams {
			if err := q.InsertProjectTeam(ctx, dbq.InsertProjectTeamParams{OrgID: org.ID, ProjectID: newID, TeamID: t}); err != nil {
				return fmt.Errorf("convert milestone: insert project team: %w", err)
			}
		}
		if err := q.MoveMilestoneIssuesToProject(ctx, dbq.MoveMilestoneIssuesToProjectParams{OrgID: org.ID, MilestoneID: &id, ProjectID: &newID}); err != nil {
			return fmt.Errorf("convert milestone: move issues: %w", err)
		}
		scope, err := projectEventScope(ctx, q, org.ID, newID)
		if err != nil {
			return err
		}
		if _, err := events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectCreated, EntityType: "project", EntityID: newID,
			ActorID: &p.UserID, Payload: map[string]any{"id": newID, "name": ms.Name}}, scope); err != nil {
			return err
		}
		if err := q.DeleteMilestone(ctx, dbq.DeleteMilestoneParams{OrgID: org.ID, ID: id}); err != nil {
			return fmt.Errorf("convert milestone: delete milestone: %w", err)
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.MilestoneConverted, EntityType: "milestone", EntityID: id,
			ActorID: &p.UserID, Payload: map[string]any{"id": id, "projectId": ms.ProjectID, "newProjectId": newID, "name": ms.Name}}, scope)
		return err
	})
	if err != nil {
		return Project{}, err
	}
	return s.getProject(ctx, org, newID)
}
