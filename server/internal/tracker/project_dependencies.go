package tracker

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/events"
	"devops/internal/httpx"
)

// Project dependencies (LAUN-274, decisions-T76-project-dependencies.md). An
// edge "A blocks B" says project B waits for project A. The edge is violated
// while both projects are open, both dates are set and B starts before A's
// target date. Every read and write needs both ends visible to the caller
// (T20 #36): an edge to a hidden project is never listed, counted or removed.

// maxProjectDependencies is the most edges one project holds (both directions).
const maxProjectDependencies = 50

// ProjectDependencyRef is the other project of an edge.
type ProjectDependencyRef struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	State      string    `json:"state"`
	Emoji      *string   `json:"emoji"`
	StartDate  *string   `json:"startDate"`
	TargetDate *string   `json:"targetDate"`
}

// ProjectDependency is one edge as one project sees it. Type is blocks (this
// project blocks Project) or blockedBy (Project blocks this project).
type ProjectDependency struct {
	ID        uuid.UUID            `json:"id"`
	Type      string               `json:"type"`
	Project   ProjectDependencyRef `json:"project"`
	Violated  bool                 `json:"violated"`
	CreatedAt time.Time            `json:"createdAt"`
	CreatedBy *UserRef             `json:"createdBy"`
}

// ProjectDependencies is the edges of one project, by direction.
type ProjectDependencies struct {
	Blocks    []ProjectDependency `json:"blocks"`
	BlockedBy []ProjectDependency `json:"blockedBy"`
}

// DependencySummary is on every project (list and read): the counts of the
// edges the caller sees. Violated counts the violated edges on either side.
type DependencySummary struct {
	Blocks    int `json:"blocks"`
	BlockedBy int `json:"blockedBy"`
	Violated  int `json:"violated"`
}

// CreateProjectDependencyInput is the POST .../dependencies body. Type is
// blocks (the project in the path blocks ProjectID) or blockedBy.
type CreateProjectDependencyInput struct {
	Type      string     `json:"type"`
	ProjectID *uuid.UUID `json:"projectId"`
}

func (s *Service) loadProjectDependencies(ctx context.Context, org *auth.Org, ids []uuid.UUID) ([]dbq.ListProjectDependenciesRow, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	all, tids := org.Access.Args()
	rows, err := s.q.ListProjectDependencies(ctx, dbq.ListProjectDependenciesParams{OrgID: org.ID, ProjectIds: ids, AllTeams: all, TeamIds: tids})
	if err != nil {
		return nil, fmt.Errorf("list project dependencies: %w", err)
	}
	return rows, nil
}

// attachProjectDependencies fills Dependencies for a batch with ONE query.
func attachProjectDependencies(ctx context.Context, s *Service, org *auth.Org, ps []Project) error {
	ids := make([]uuid.UUID, len(ps))
	idx := make(map[uuid.UUID]int, len(ps))
	for i := range ps {
		ids[i], idx[ps[i].ID] = ps[i].ID, i
	}
	rows, err := s.loadProjectDependencies(ctx, org, ids)
	if err != nil {
		return err
	}
	for _, r := range rows {
		for _, side := range []struct {
			id      uuid.UUID
			blocker bool
		}{{r.BlockerID, true}, {r.BlockedID, false}} {
			i, ok := idx[side.id]
			if !ok {
				continue
			}
			if side.blocker {
				ps[i].Dependencies.Blocks++
			} else {
				ps[i].Dependencies.BlockedBy++
			}
			if r.Violated {
				ps[i].Dependencies.Violated++
			}
		}
	}
	return nil
}

// ListProjectDependencies returns the edges of one project, oldest first.
func (s *Service) ListProjectDependencies(ctx context.Context, org *auth.Org, projectID uuid.UUID) (ProjectDependencies, error) {
	all, tids := org.Access.Args()
	if _, err := s.q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: tids}); err != nil {
		return ProjectDependencies{}, notFound(err, "project")
	}
	rows, err := s.loadProjectDependencies(ctx, org, []uuid.UUID{projectID})
	if err != nil {
		return ProjectDependencies{}, err
	}
	out := ProjectDependencies{Blocks: []ProjectDependency{}, BlockedBy: []ProjectDependency{}}
	for _, r := range rows {
		d := toProjectDependency(r, projectID)
		if d.Type == "blocks" {
			out.Blocks = append(out.Blocks, d)
		} else {
			out.BlockedBy = append(out.BlockedBy, d)
		}
	}
	return out, nil
}

func toProjectDependency(r dbq.ListProjectDependenciesRow, self uuid.UUID) ProjectDependency {
	d := ProjectDependency{ID: r.ID, Violated: r.Violated, CreatedAt: r.CreatedAt, CreatedBy: userRef(r.CreatedBy, r.CreatorUsername, r.CreatorName)}
	if r.BlockerID == self {
		d.Type = "blocks"
		d.Project = ProjectDependencyRef{ID: r.BlockedID, Name: r.BlockedName, State: r.BlockedState, Emoji: r.BlockedEmoji,
			StartDate: formatDate(r.BlockedStartDate), TargetDate: formatDate(r.BlockedTargetDate)}
	} else {
		d.Type = "blockedBy"
		d.Project = ProjectDependencyRef{ID: r.BlockerID, Name: r.BlockerName, State: r.BlockerState, Emoji: r.BlockerEmoji,
			StartDate: formatDate(r.BlockerStartDate), TargetDate: formatDate(r.BlockerTargetDate)}
	}
	return d
}

// dependencyEventScope: both projects' teams, all of them (a viewer who does
// not see both ends must not learn the other id); org when neither has a team.
func dependencyEventScope(ctx context.Context, q *dbq.Queries, orgID uuid.UUID, a, b uuid.UUID) (events.Scope, error) {
	var teams []uuid.UUID
	for _, id := range []uuid.UUID{a, b} {
		t, err := q.ListProjectTeamIDs(ctx, dbq.ListProjectTeamIDsParams{OrgID: orgID, ProjectID: id})
		if err != nil {
			return events.Scope{}, fmt.Errorf("event scope: project teams: %w", err)
		}
		teams = append(teams, t...)
	}
	if len(teams) == 0 {
		return events.ScopeOrg(), nil
	}
	return events.ScopeAllTeams(teams...), nil
}

// CreateProjectDependency adds an edge and returns it as seen from projectID.
func (s *Service) CreateProjectDependency(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, in CreateProjectDependencyInput) (ProjectDependency, error) {
	if !slices.Contains([]string{"blocks", "blockedBy"}, in.Type) {
		return ProjectDependency{}, httpx.Invalid("type must be blocks or blockedBy")
	}
	if in.ProjectID == nil {
		return ProjectDependency{}, httpx.Invalid("projectId is required")
	}
	other := *in.ProjectID
	if other == projectID {
		return ProjectDependency{}, httpx.Invalid("a project cannot depend on itself")
	}
	blocker, blocked := projectID, other
	if in.Type == "blockedBy" {
		blocker, blocked = other, projectID
	}
	all, tids := org.Access.Args()
	var id uuid.UUID
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		// The org lock first, then the project rows: every writer takes them
		// in this order, so two writers cannot deadlock, and the cap and the
		// loop check below hold under concurrency.
		if err := q.LockProjectDependencies(ctx, org.ID.String()); err != nil {
			return fmt.Errorf("lock project dependencies: %w", err)
		}
		if _, err := q.LockProject(ctx, dbq.LockProjectParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: tids}); err != nil {
			return notFound(err, "project")
		}
		// The other project is a body reference: unknown, hidden and
		// other-org are all the same 400.
		if _, err := q.LockProject(ctx, dbq.LockProjectParams{OrgID: org.ID, ID: other, AllTeams: all, TeamIds: tids}); err != nil {
			return invalidRef(err, "unknown projectId")
		}
		found, err := q.ProjectDependencyPairExists(ctx, dbq.ProjectDependencyPairExistsParams{OrgID: org.ID, BlockerID: blocker, BlockedID: blocked})
		if err != nil {
			return fmt.Errorf("dependency exists: %w", err)
		}
		if found {
			return conflict("these projects already have a dependency")
		}
		for _, pid := range []uuid.UUID{blocker, blocked} {
			n, err := q.CountProjectDependencies(ctx, dbq.CountProjectDependenciesParams{OrgID: org.ID, BlockerID: pid})
			if err != nil {
				return fmt.Errorf("count dependencies: %w", err)
			}
			if n >= maxProjectDependencies {
				return httpx.Invalid("a project holds at most %d dependencies", maxProjectDependencies)
			}
		}
		// A loop: the blocked project already blocks the blocker, through any
		// chain (hidden projects included; the answer names none of them).
		loop, err := q.ProjectDependencyReaches(ctx, dbq.ProjectDependencyReachesParams{OrgID: org.ID, FromID: blocked, TargetID: blocker})
		if err != nil {
			return fmt.Errorf("dependency loop check: %w", err)
		}
		if loop {
			return conflict("that dependency would make a loop")
		}
		row, err := q.InsertProjectDependency(ctx, dbq.InsertProjectDependencyParams{OrgID: org.ID, BlockerID: blocker, BlockedID: blocked, CreatedBy: &p.UserID})
		if err != nil {
			if database.IsPgCode(err, database.CodeUniqueViolation) {
				return conflict("these projects already have a dependency")
			}
			return fmt.Errorf("insert project dependency: %w", err)
		}
		id = row.ID
		scope, err := dependencyEventScope(ctx, q, org.ID, blocker, blocked)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectDependencyCreated, EntityType: "project_dependency", EntityID: id, ActorID: &p.UserID,
			Payload: map[string]any{"id": id, "blockerId": blocker, "blockedId": blocked}}, scope)
		return err
	})
	if err != nil {
		return ProjectDependency{}, err
	}
	rows, err := s.loadProjectDependencies(ctx, org, []uuid.UUID{projectID})
	if err != nil {
		return ProjectDependency{}, err
	}
	for _, r := range rows {
		if r.ID == id {
			return toProjectDependency(r, projectID), nil
		}
	}
	return ProjectDependency{}, fmt.Errorf("project dependency %s vanished after insert", id)
}

// DeleteProjectDependency removes an edge that touches projectID, when the
// other end is visible too; else it is the 404 of an unknown edge.
func (s *Service) DeleteProjectDependency(ctx context.Context, org *auth.Org, p *auth.Principal, projectID, depID uuid.UUID) error {
	all, tids := org.Access.Args()
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.LockProjectDependencies(ctx, org.ID.String()); err != nil {
			return fmt.Errorf("lock project dependencies: %w", err)
		}
		if _, err := q.LockProject(ctx, dbq.LockProjectParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: tids}); err != nil {
			return notFound(err, "project")
		}
		row, err := q.DeleteProjectDependency(ctx, dbq.DeleteProjectDependencyParams{OrgID: org.ID, ID: depID, ProjectID: projectID, AllTeams: all, TeamIds: tids})
		if err != nil {
			return notFound(err, "dependency")
		}
		scope, err := dependencyEventScope(ctx, q, org.ID, row.BlockerID, row.BlockedID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectDependencyDeleted, EntityType: "project_dependency", EntityID: row.ID, ActorID: &p.UserID,
			Payload: map[string]any{"id": row.ID, "blockerId": row.BlockerID, "blockedId": row.BlockedID}}, scope)
		return err
	})
}
