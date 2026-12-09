package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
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

// Project members (LAUN-357, docs/internal/decisions-T114-project-members.md).
// A project has a lead and an optional set of members. Membership grants NO
// access: the team access rules (T20) decide what a person sees, and every
// route here resolves the project with the caller's own access first. Adding a
// member follows the project with the default choices; removing the member
// removes the follow only when the membership made it. The tracker writes the
// follow row itself (no import of internal/notify).

// ProjectMember is one member of a project.
type ProjectMember struct {
	ID        uuid.UUID `json:"id"`
	Username  string    `json:"username"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
}

// ProjectMemberList is the answer of GET /projects/{project}/members.
type ProjectMemberList struct {
	Items []ProjectMember `json:"items"`
}

// AddProjectMemberInput is the POST body: "me" or a username.
type AddProjectMemberInput struct {
	User string `json:"user"`
}

func (s *Service) visibleProject(ctx context.Context, q *dbq.Queries, org *auth.Org, projectID uuid.UUID) error {
	all, ids := org.Access.Args()
	_, err := q.ProjectExists(ctx, dbq.ProjectExistsParams{OrgID: org.ID, ID: projectID, AllTeams: all, TeamIds: ids})
	return notFound(err, "project")
}

// ListProjectMembers lists the members of a project the caller sees, oldest first.
func (s *Service) ListProjectMembers(ctx context.Context, org *auth.Org, projectID uuid.UUID) (ProjectMemberList, error) {
	if err := s.visibleProject(ctx, s.q, org, projectID); err != nil {
		return ProjectMemberList{}, err
	}
	rows, err := s.q.ListProjectMembers(ctx, dbq.ListProjectMembersParams{OrgID: org.ID, ProjectID: projectID})
	if err != nil {
		return ProjectMemberList{}, fmt.Errorf("list project members: %w", err)
	}
	out := ProjectMemberList{Items: make([]ProjectMember, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, ProjectMember{ID: r.ID, Username: r.Username, Name: r.Name, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

// gateMembers runs before the target is looked up: the project is visible
// (404), not archived (409), and the caller may change the target. An org admin
// or the lead may change anyone; anyone else only themself ("me", their own id
// or their own username). The refusal comes BEFORE the target is resolved, so a
// known and an unknown username answer the same (no username oracle).
func (s *Service) gateMembers(ctx context.Context, q *dbq.Queries, org *auth.Org, p *auth.Principal, projectID uuid.UUID, ref string) error {
	if err := s.visibleProject(ctx, q, org, projectID); err != nil {
		return err
	}
	facts, err := q.GetProjectMembershipFacts(ctx, dbq.GetProjectMembershipFactsParams{OrgID: org.ID, ProjectID: projectID})
	if err != nil {
		return notFound(err, "project")
	}
	if facts.ArchivedAt != nil {
		return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the project is archived: restore it first")
	}
	if org.Role == "admin" || (facts.LeadID != nil && *facts.LeadID == p.UserID) || ref == "me" {
		return nil
	}
	if id, perr := uuid.Parse(ref); perr == nil && id == p.UserID {
		return nil
	}
	if me, err := q.GetOrgMemberByID(ctx, dbq.GetOrgMemberByIDParams{OrgID: org.ID, UserID: p.UserID}); err == nil && me.Username == ref {
		return nil
	}
	return forbiddenMembers()
}

func forbiddenMembers() error {
	return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden,
		"only an org admin or the project lead can add or remove another person; anyone can add or remove themself (use me)")
}

// AddProjectMember adds a person (the second result is true when the row is
// new; a repeat changes nothing and emits nothing). Only a human member of the
// org can be a member. The new member follows the project with the defaults.
func (s *Service) AddProjectMember(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, in AddProjectMemberInput) (ProjectMember, bool, error) {
	ref := strings.ToLower(strings.TrimSpace(in.User))
	if ref == "" {
		return ProjectMember{}, false, httpx.Invalid("user is required (a username or me)")
	}
	var out ProjectMember
	created := false
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.gateMembers(ctx, q, org, p, projectID, ref); err != nil {
			return err
		}
		var uid uuid.UUID
		if ref == "me" {
			uid = p.UserID
		} else {
			m, err := q.GetOrgMemberByUsername(ctx, dbq.GetOrgMemberByUsernameParams{OrgID: org.ID, Username: ref})
			if err != nil {
				return invalidRef(err, "user %q is not a member of this org", in.User)
			}
			uid = m.ID
		}
		m, err := q.GetOrgMemberByID(ctx, dbq.GetOrgMemberByIDParams{OrgID: org.ID, UserID: uid})
		if err != nil {
			return invalidRef(err, "user %q is not a member of this org", in.User)
		}
		if m.IsAgent {
			return httpx.Invalid("an agent cannot be a project member")
		}
		out = ProjectMember{ID: m.ID, Username: m.Username, Name: m.Name}
		at, err := q.InsertProjectMember(ctx, dbq.InsertProjectMemberParams{OrgID: org.ID, ProjectID: projectID, UserID: uid})
		if errors.Is(err, pgx.ErrNoRows) {
			// Already a member: nothing changed, no event.
			out.CreatedAt, err = q.GetProjectMemberCreatedAt(ctx, dbq.GetProjectMemberCreatedAtParams{OrgID: org.ID, ProjectID: projectID, UserID: uid})
			if err != nil {
				return fmt.Errorf("read project member: %w", err)
			}
			return nil
		}
		if err != nil {
			return database.Retryable(fmt.Errorf("insert project member: %w", err))
		}
		out.CreatedAt = at
		created = true
		if err := q.InsertMembershipFollow(ctx, dbq.InsertMembershipFollowParams{OrgID: org.ID, UserID: uid, ProjectID: projectID}); err != nil {
			return fmt.Errorf("insert membership follow: %w", err)
		}
		scope, err := projectEventScope(ctx, q, org.ID, projectID)
		if err != nil {
			return err
		}
		// ids only.
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectMemberAdded, EntityType: "project_member", EntityID: projectID,
			ActorID: &p.UserID, Payload: map[string]any{"projectId": projectID, "userId": uid}}, scope)
		return err
	})
	if err != nil {
		return ProjectMember{}, false, err
	}
	return out, created, nil
}

// RemoveProjectMember removes a person; userRef is a user id or a username
// ("me" too). Removing someone who is not a member changes nothing (no event).
// The member's follow goes only if the membership made it.
func (s *Service) RemoveProjectMember(ctx context.Context, org *auth.Org, p *auth.Principal, projectID uuid.UUID, userRef string) error {
	ref := strings.ToLower(strings.TrimSpace(userRef))
	return database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := s.gateMembers(ctx, q, org, p, projectID, ref); err != nil {
			return err
		}
		var uid uuid.UUID
		switch id, perr := uuid.Parse(ref); {
		case ref == "me":
			uid = p.UserID
		case perr == nil:
			uid = id
		default:
			m, err := q.GetOrgMemberByUsername(ctx, dbq.GetOrgMemberByUsernameParams{OrgID: org.ID, Username: ref})
			if errors.Is(err, pgx.ErrNoRows) {
				return nil // nobody of that name: nothing to remove
			}
			if err != nil {
				return fmt.Errorf("resolve member: %w", err)
			}
			uid = m.ID
		}
		if _, err := q.DeleteProjectMember(ctx, dbq.DeleteProjectMemberParams{OrgID: org.ID, ProjectID: projectID, UserID: uid}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			return fmt.Errorf("delete project member: %w", err)
		}
		if err := q.DeleteMembershipFollow(ctx, dbq.DeleteMembershipFollowParams{OrgID: org.ID, UserID: uid, ProjectID: projectID}); err != nil {
			return fmt.Errorf("delete membership follow: %w", err)
		}
		scope, err := projectEventScope(ctx, q, org.ID, projectID)
		if err != nil {
			return err
		}
		_, err = events.Emit(ctx, q, org.ID, events.Event{Type: events.ProjectMemberRemoved, EntityType: "project_member", EntityID: projectID,
			ActorID: &p.UserID, Payload: map[string]any{"projectId": projectID, "userId": uid}}, scope)
		return err
	})
}
