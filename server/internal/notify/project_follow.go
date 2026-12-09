package notify

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// Project follows (LAUN-277, docs/internal/decisions-T73-project-follow.md).
// A member follows a project and picks which of four things notify them. The
// row is private to its owner: no event, agents are refused at the route. The
// consumer reads the rows (consumer_project_follow.go); no write path imports
// this package.

// ProjectFollow is one follow with its four choices.
type ProjectFollow struct {
	ProjectID          uuid.UUID `json:"projectId"`
	ProjectName        string    `json:"projectName"`
	NewIssues          bool      `json:"newIssues"`
	ClosedIssues       bool      `json:"closedIssues"`
	DescriptionChanges bool      `json:"descriptionChanges"`
	Updates            bool      `json:"updates"`
	CreatedAt          time.Time `json:"createdAt"`
}

// ProjectFollowInput is the optional body of PUT. A choice left out keeps its
// value (a new follow gets the defaults: all on but descriptionChanges).
type ProjectFollowInput struct {
	NewIssues          *bool `json:"newIssues"`
	ClosedIssues       *bool `json:"closedIssues"`
	DescriptionChanges *bool `json:"descriptionChanges"`
	Updates            *bool `json:"updates"`
}

// ProjectFollowList is the answer of GET /me/project-follows.
type ProjectFollowList struct {
	Items []ProjectFollow `json:"items"`
}

// ListProjectFollows lists the caller's follows of the projects the caller
// sees: a project the caller lost access to is not listed (T20).
func (s *Service) ListProjectFollows(ctx context.Context, org *auth.Org, userID uuid.UUID) (ProjectFollowList, error) {
	all, ids := org.Access.Args()
	rows, err := s.q.ListProjectFollows(ctx, dbq.ListProjectFollowsParams{OrgID: org.ID, UserID: userID, AllTeams: all, TeamIds: ids})
	if err != nil {
		return ProjectFollowList{}, fmt.Errorf("list project follows: %w", err)
	}
	out := ProjectFollowList{Items: make([]ProjectFollow, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, ProjectFollow{ProjectID: r.ProjectID, ProjectName: r.ProjectName, NewIssues: r.NewIssues,
			ClosedIssues: r.ClosedIssues, DescriptionChanges: r.DescriptionChanges, Updates: r.Updates, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// FollowProject makes the caller follow the project, or changes the choices of
// an existing follow. A project the caller cannot see is 404 like a missing one.
func (s *Service) FollowProject(ctx context.Context, org *auth.Org, userID, projectID uuid.UUID, in ProjectFollowInput) (ProjectFollow, error) {
	all, ids := org.Access.Args()
	proj, err := s.q.GetProject(ctx, dbq.GetProjectParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: ids})
	if errors.Is(err, pgx.ErrNoRows) {
		return ProjectFollow{}, httpx.NotFound("project")
	}
	if err != nil {
		return ProjectFollow{}, fmt.Errorf("get project: %w", err)
	}
	row, err := s.q.UpsertProjectFollow(ctx, dbq.UpsertProjectFollowParams{OrgID: org.ID, UserID: userID, ProjectID: projectID,
		NewIssues: in.NewIssues, ClosedIssues: in.ClosedIssues, DescriptionChanges: in.DescriptionChanges, Updates: in.Updates})
	if err != nil {
		return ProjectFollow{}, database.Retryable(fmt.Errorf("upsert project follow: %w", err))
	}
	return ProjectFollow{ProjectID: projectID, ProjectName: proj.Name, NewIssues: row.NewIssues, ClosedIssues: row.ClosedIssues,
		DescriptionChanges: row.DescriptionChanges, Updates: row.Updates, CreatedAt: row.CreatedAt}, nil
}

// UnfollowProject removes the follow. A repeat changes nothing. A project the
// caller cannot see is 404; an unknown one too.
func (s *Service) UnfollowProject(ctx context.Context, org *auth.Org, userID, projectID uuid.UUID) error {
	all, ids := org.Access.Args()
	if _, err := s.q.GetProject(ctx, dbq.GetProjectParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: ids}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("project")
		}
		return fmt.Errorf("get project: %w", err)
	}
	if err := s.q.DeleteProjectFollow(ctx, dbq.DeleteProjectFollowParams{OrgID: org.ID, UserID: userID, ProjectID: projectID}); err != nil {
		return fmt.Errorf("delete project follow: %w", err)
	}
	return nil
}
