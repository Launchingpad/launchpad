package tracker

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// usernameRe is the users_username_format CHECK of 0001, checked before the
// insert so a bad username is a 400 and not a constraint error.
var usernameRe = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,38}$`)

// ValidateUser trims and checks a username (lower-cased first) and a display
// name: the users CHECKs. First-run setup and POST /agents share it.
func ValidateUser(username, name string) (string, string, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if !usernameRe.MatchString(username) {
		return "", "", httpx.Invalid("username must be 1-39 characters, a-z, 0-9, _ and -, starting with a letter")
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 200 {
		return "", "", httpx.Invalid("name must be 1-200 characters")
	}
	return username, name, nil
}

// AgentInput is the POST /agents body. There is no email field on purpose:
// an agent has no email, so it can never be sent or verify a login code
// (decisions-T10 #2).
type AgentInput struct {
	Username string `json:"username"`
	Name     string `json:"name"`
	// TeamAccess is "all" (the default when absent) or "selected"; Teams
	// are keys or ids of teams of this org, required and non-empty for
	// "selected" (decisions-T20 #5, #31).
	TeamAccess string   `json:"teamAccess"`
	Teams      []string `json:"teams"`
}

// AgentRole is the org role of every agent made by CreateAgent: the role the
// old seed and testdb.Fixture give `claude`, which the Linear importer's user
// map names (decisions-T10 #3).
const AgentRole = "member"

// CreateAgent makes an agent user (is_agent, no email) and its membership of
// org, in one transaction. Usernames are unique across the install, so a
// username that exists already (human or agent, in any org) is 409 conflict.
// Its tokens come from POST /tokens (an admin may mint for an agent) or from
// `server mint-token`.
func (s *Service) CreateAgent(ctx context.Context, org *auth.Org, in AgentInput) (Member, error) {
	return s.CreateAgentAudited(ctx, org, in, nil)
}

// CreateAgentAudited is CreateAgent plus the audit row (agent.created) in the
// same transaction (decisions-T126 #1). aud holds the actor and the via word
// (the importer passes nil: it has no actor); the subject id is set here.
func (s *Service) CreateAgentAudited(ctx context.Context, org *auth.Org, in AgentInput, aud *audit.Entry) (Member, error) {
	username, name, err := ValidateUser(in.Username, in.Name)
	if err != nil {
		return Member{}, err
	}
	access, err := NewMemberAccess(in.TeamAccess, in.Teams)
	if err != nil {
		return Member{}, err
	}
	var out Member
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		var teams []uuid.UUID
		if access == TeamAccessSelected {
			// The webhook guard's lock first (decisions-T20 #65, entry 4).
			if err := LockTeamAccessGuard(ctx, q, org.ID); err != nil {
				return err
			}
			if teams, err = resolveAccessTeams(ctx, q, org, in.Teams); err != nil {
				return err
			}
		}
		// Email NULL: GetLoginUserByEmail can never match an agent, and it
		// also refuses is_agent (two locks on one door).
		u, err := q.InsertUser(ctx, dbq.InsertUserParams{Username: username, Name: name, Email: nil, IsAgent: true})
		if errors.Is(err, pgx.ErrNoRows) { // ON CONFLICT (username) DO NOTHING
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "a user with username %q exists already", username)
		}
		if err != nil {
			return fmt.Errorf("insert agent: %w", err)
		}
		if err := q.InsertOrgMember(ctx, dbq.InsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: AgentRole}); err != nil {
			return fmt.Errorf("insert agent member: %w", err)
		}
		var keys []string
		if access == TeamAccessSelected {
			if err := GrantNewMemberTeams(ctx, q, org.ID, u.ID, teams); err != nil {
				return fmt.Errorf("agent: %w", err)
			}
			refs, err := q.ListOrgTeamRefs(ctx, org.ID)
			if err != nil {
				return fmt.Errorf("teams: %w", err)
			}
			for _, t := range refs { // sorted by key
				if slices.Contains(teams, t.ID) {
					keys = append(keys, t.Key)
				}
			}
			// The agent is restricted: no enabled repository may lack a team
			// (#65, entry 4).
			if err := CheckWebhookGuard(ctx, q, org.ID); err != nil {
				return err
			}
		}
		out = Member{ID: u.ID, Username: u.Username, Name: u.Name, Email: nil, IsAgent: true,
			Role: AgentRole, CreatedAt: u.CreatedAt, DeactivatedAt: nil}
		out.TeamAccess, out.Teams = memberAccess(AgentRole, access, keys)
		if aud != nil {
			e := *aud
			e.OrgID, e.Action, e.SubjectType, e.SubjectID = &org.ID, audit.AgentCreated, audit.SubjectUser, &u.ID
			return audit.Write(ctx, q, e)
		}
		return nil
	})
	if err != nil {
		return Member{}, err
	}
	return out, nil
}

// DeletedAgent is what DeleteAgent tells the audit line: ids and a name, no
// secret.
type DeletedAgent struct {
	ID       uuid.UUID
	Username string
}

// DeleteAgent hard-deletes the agent userRef (an id or a username) of org
// (decisions-T47). One transaction, under the team access lock (the member
// row is locked by the lookup). A human, an unknown user and another org's
// user are all 404, so the route never says whether a human exists. An agent
// that is also a member of another org is 409 (the route would delete it
// there too). The foreign keys remove its tokens, membership and per-member
// rows (CASCADE) and null its authored, assigned and created rows (SET NULL).
// No event: there is no member event type and the guard cannot be broken by
// removing a member (#4, #6).
func (s *Service) DeleteAgent(ctx context.Context, org *auth.Org, actor uuid.UUID, via, userRef string) (DeletedAgent, error) {
	var out DeletedAgent
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := LockTeamAccessGuard(ctx, q, org.ID); err != nil {
			return err
		}
		ref := memberRef(userRef)
		ref.OrgID = org.ID
		m, err := q.GetMemberForAccess(ctx, ref)
		if err != nil {
			return notFound(err, "agent")
		}
		if !m.IsAgent {
			return httpx.NotFound("agent")
		}
		others, err := q.CountOtherOrgMemberships(ctx, dbq.CountOtherOrgMembershipsParams{OrgID: org.ID, UserID: m.UserID})
		if err != nil {
			return fmt.Errorf("count memberships: %w", err)
		}
		if others > 0 {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "this agent is a member of another org and cannot be deleted here")
		}
		n, err := q.DeleteAgentUser(ctx, m.UserID)
		if err != nil {
			return fmt.Errorf("delete agent: %w", err)
		}
		if n != 1 {
			return httpx.NotFound("agent")
		}
		out = DeletedAgent{ID: m.UserID, Username: m.Username}
		// The audit row commits with the delete (decisions-T126 #1). The
		// subject id has no foreign key, so it outlives the user.
		return audit.Write(ctx, q, audit.Entry{OrgID: &org.ID, Action: audit.AgentDeleted, ActorID: &actor, Via: via,
			SubjectType: audit.SubjectUser, SubjectID: &m.UserID})
	})
	if err != nil {
		return DeletedAgent{}, err
	}
	return out, nil
}

// AgentPatch is the PATCH /agents/{user} body: a display name and the active
// state. An absent field keeps its value; at least one is required.
type AgentPatch struct {
	Name   *string `json:"name"`
	Active *bool   `json:"active"`
}

// UpdateAgent renames and/or deactivates (or reactivates) the agent userRef of
// org (decisions-T47 #11). Admin scope. A human, an unknown user and another
// org's user are 404. A deactivated agent keeps its rows and tokens, but auth
// refuses every token of a deactivated user. A request that changes nothing
// writes no audit row. An agent that is a member of another org is 409 (as
// the delete). No event (T10 #5). changed is false for such a no-op.
func (s *Service) UpdateAgent(ctx context.Context, org *auth.Org, actor uuid.UUID, via, userRef string, in AgentPatch) (m Member, changed bool, err error) {
	if in.Name == nil && in.Active == nil {
		return Member{}, false, httpx.Invalid("name or active is required")
	}
	var name *string
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if c := utf8.RuneCountInString(n); c < 1 || c > 200 {
			return Member{}, false, httpx.Invalid("name must be 1-200 characters")
		}
		name = &n
	}
	err = database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		ref := memberRef(userRef)
		ref.OrgID = org.ID
		acc, err := q.GetMemberForAccess(ctx, ref)
		if err != nil {
			return notFound(err, "agent")
		}
		if !acc.IsAgent {
			return httpx.NotFound("agent")
		}
		// Same guard as the delete (#4): the write is install-wide.
		others, err := q.CountOtherOrgMemberships(ctx, dbq.CountOtherOrgMembershipsParams{OrgID: org.ID, UserID: acc.UserID})
		if err != nil {
			return fmt.Errorf("count memberships: %w", err)
		}
		if others > 0 {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "this agent is a member of another org and cannot be changed here")
		}
		before, err := q.GetUserForAgentUpdate(ctx, acc.UserID)
		if err != nil {
			return notFound(err, "agent")
		}
		u, err := q.UpdateAgentUser(ctx, dbq.UpdateAgentUserParams{ID: acc.UserID, Name: name, Active: in.Active})
		if err != nil {
			return notFound(err, "agent")
		}
		var keys []string
		if acc.TeamAccess != TeamAccessAll {
			rows, err := q.ListOrgMemberTeamKeys(ctx, org.ID)
			if err != nil {
				return fmt.Errorf("member teams: %w", err)
			}
			for _, k := range rows {
				if k.UserID == u.ID {
					keys = append(keys, k.Key)
				}
			}
		}
		m = Member{ID: u.ID, Username: u.Username, Name: u.Name, Email: u.Email, IsAgent: true,
			Role: acc.Role, CreatedAt: u.CreatedAt, DeactivatedAt: u.DeactivatedAt}
		m.TeamAccess, m.Teams = memberAccess(acc.Role, acc.TeamAccess, keys)
		renamed := before.Name != u.Name
		wasOff, isOff := before.DeactivatedAt != nil, u.DeactivatedAt != nil
		detail := ""
		switch {
		case renamed && wasOff != isOff:
			detail = audit.DetailChanged
		case renamed:
			detail = audit.DetailRenamed
		case !wasOff && isOff:
			detail = audit.DetailDeactivated
		case wasOff && !isOff:
			detail = audit.DetailReactivated
		}
		if detail == "" {
			return nil
		}
		changed = true
		return audit.Write(ctx, q, audit.Entry{OrgID: &org.ID, Action: audit.AgentUpdated, ActorID: &actor, Via: via,
			SubjectType: audit.SubjectUser, SubjectID: &u.ID, Detail: detail})
	})
	if err != nil {
		return Member{}, false, err
	}
	return m, changed, nil
}

// RemovedMember is what RemoveMember tells the audit line: ids and a name,
// never an email or a secret.
type RemovedMember struct {
	ID          uuid.UUID
	Username    string
	AccountGone bool // true when it was the user's last org and the user row went
}

// RemoveMember removes the human member userRef (an id or a username) from org
// (decisions-T54, LAUN-332). Admin scope. One transaction, under the team
// access lock (so two admins cannot remove each other). Refused: the caller
// itself, a platform admin and the org's last admin (409); an agent (own
// route), an unknown name and another org's user are 404. The user's rows in
// this org that name them (assignee, creator, author, lead, actor) become
// null, their org tokens are revoked and the membership goes (its foreign keys
// remove the per-member rows). When it was their last org the users row goes
// too, so the email and username are free. No event (#8).
func (s *Service) RemoveMember(ctx context.Context, org *auth.Org, actor uuid.UUID, via, userRef string) (RemovedMember, error) {
	var out RemovedMember
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := LockTeamAccessGuard(ctx, q, org.ID); err != nil {
			return err
		}
		// The caller may have lost its admin role or membership since the
		// middleware read it.
		role, err := q.GetOrgMemberRoleShared(ctx, dbq.GetOrgMemberRoleSharedParams{OrgID: org.ID, UserID: actor})
		if err != nil {
			return notFound(err, "org")
		}
		if role != "admin" {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "admin access is required")
		}
		ref := memberRef(userRef)
		m, err := q.GetMemberForRemoval(ctx, dbq.GetMemberForRemovalParams{OrgID: org.ID, UserID: ref.UserID, Username: ref.Username})
		if err != nil {
			return notFound(err, "member")
		}
		if m.IsAgent {
			return httpx.NotFound("member")
		}
		if m.UserID == actor {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "you cannot remove yourself")
		}
		if m.IsPlatformAdmin {
			return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "a platform admin cannot be removed; remove the platform admin role first")
		}
		if m.Role == "admin" {
			n, err := q.CountOrgAdmins(ctx, org.ID)
			if err != nil {
				return fmt.Errorf("count admins: %w", err)
			}
			if n <= 1 {
				return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the last admin of the org cannot be removed")
			}
		}
		u := m.UserID
		if err := removeMembershipTx(ctx, q, org.ID, u); err != nil {
			return err
		}
		gone, err := q.DeleteHumanUser(ctx, u)
		if err != nil {
			return fmt.Errorf("delete user: %w", err)
		}
		out = RemovedMember{ID: u, Username: m.Username, AccountGone: gone == 1}
		// The audit row commits with the removal (decisions-T89 #6).
		detail := ""
		if out.AccountGone {
			detail = audit.DetailAccountDeleted
		}
		return audit.Write(ctx, q, audit.Entry{OrgID: &org.ID, Action: audit.MemberRemoved, ActorID: &actor, Via: via,
			SubjectType: audit.SubjectUser, SubjectID: &u, Detail: detail})
	})
	if err != nil {
		return RemovedMember{}, err
	}
	return out, nil
}

// removeMembershipTx ends the membership of userID in the org inside the caller's
// transaction (the caller holds the team access lock and the member rows): the
// org tokens are revoked, every row of the org that names the user gets a null
// author, the membership goes and its foreign keys remove the per-member rows
// (decisions-T54 #5 to #7). The users row is never touched here. Shared by the
// admin removal and by leaving (decisions-T88 #19).
func removeMembershipTx(ctx context.Context, q *dbq.Queries, orgID, userID uuid.UUID) error {
	o, u := orgID, userID
	if _, err := q.RevokeOrgTokensOfUser(ctx, dbq.RevokeOrgTokensOfUserParams{OrgID: &o, UserID: u}); err != nil {
		return fmt.Errorf("revoke tokens: %w", err)
	}
	for name, run := range map[string]func() error{
		"issue assignee": func() error {
			return q.ClearIssueAssigneeOfUser(ctx, dbq.ClearIssueAssigneeOfUserParams{OrgID: o, AssigneeID: &u})
		},
		"issue creator": func() error {
			return q.ClearIssueCreatorOfUser(ctx, dbq.ClearIssueCreatorOfUserParams{OrgID: o, CreatorID: &u})
		},
		"comment author": func() error {
			return q.ClearCommentAuthorOfUser(ctx, dbq.ClearCommentAuthorOfUserParams{OrgID: o, AuthorID: &u})
		},
		"document creator": func() error {
			return q.ClearDocumentCreatorOfUser(ctx, dbq.ClearDocumentCreatorOfUserParams{OrgID: o, CreatorID: &u})
		},
		"project lead": func() error {
			return q.ClearProjectLeadOfUser(ctx, dbq.ClearProjectLeadOfUserParams{OrgID: o, LeadID: &u})
		},
		"project update author": func() error {
			return q.ClearProjectUpdateAuthorOfUser(ctx, dbq.ClearProjectUpdateAuthorOfUserParams{OrgID: o, AuthorID: &u})
		},
		"initiative update author": func() error {
			return q.ClearInitiativeUpdateAuthorOfUser(ctx, dbq.ClearInitiativeUpdateAuthorOfUserParams{OrgID: o, AuthorID: &u})
		},
		"attachment creator": func() error {
			return q.ClearAttachmentCreatorOfUser(ctx, dbq.ClearAttachmentCreatorOfUserParams{OrgID: o, CreatorID: &u})
		},
		"activity actor": func() error {
			return q.ClearIssueActivityActorOfUser(ctx, dbq.ClearIssueActivityActorOfUserParams{OrgID: o, ActorID: &u})
		},
		"state change actor": func() error {
			return q.ClearIssueStateChangeActorOfUser(ctx, dbq.ClearIssueStateChangeActorOfUserParams{OrgID: o, ActorID: &u})
		},
		"relation creator": func() error {
			return q.ClearIssueRelationCreatorOfUser(ctx, dbq.ClearIssueRelationCreatorOfUserParams{OrgID: o, CreatedBy: &u})
		},
		"event actor": func() error {
			return q.ClearEventActorOfUser(ctx, dbq.ClearEventActorOfUserParams{OrgID: o, ActorID: &u})
		},
		"notification actor": func() error {
			return q.ClearNotificationActorOfUser(ctx, dbq.ClearNotificationActorOfUserParams{OrgID: o, ActorID: &u})
		},
	} {
		if err := run(); err != nil {
			return fmt.Errorf("clear %s: %w", name, err)
		}
	}
	n, err := q.DeleteOrgMember(ctx, dbq.DeleteOrgMemberParams{OrgID: o, UserID: u})
	if err != nil {
		return fmt.Errorf("delete membership: %w", err)
	}
	if n != 1 {
		return httpx.NotFound("member")
	}
	return nil
}

// MemberRoleInput is the PUT /users/{user}/role body (decisions-T54 #12).
type MemberRoleInput struct {
	// Role is "admin" or "member"; required.
	Role string `json:"role"`
}

// MemberRoleResult is the answer: ids, words and a flag, never an email.
type MemberRoleResult struct {
	UserID     uuid.UUID `json:"userId"`
	Username   string    `json:"username"`
	Role       string    `json:"role"`
	TeamAccess string    `json:"teamAccess"`
	Changed    bool      `json:"changed"`
}

// SetMemberRole sets the role of the human member userRef of org (decisions-T54
// #12 to #17, LAUN-405). Admin scope. One transaction under the team access
// lock: the caller is re-read (gone 404, no longer admin 403), the target is
// locked. An agent, an unknown name and another org's user are 404; a platform
// admin and the org's last admin are 409 (a demotion only). A promotion sets
// team access to "all" and drops the team rows (an admin sees every team). A
// repeat changes nothing and writes nothing. No event; one audit row.
func (s *Service) SetMemberRole(ctx context.Context, org *auth.Org, actor uuid.UUID, via, userRef string, in MemberRoleInput) (MemberRoleResult, error) {
	if in.Role != "admin" && in.Role != "member" {
		return MemberRoleResult{}, httpx.Invalid(`role must be "admin" or "member"`)
	}
	var out MemberRoleResult
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := LockTeamAccessGuard(ctx, q, org.ID); err != nil {
			return err
		}
		role, err := q.GetOrgMemberRoleShared(ctx, dbq.GetOrgMemberRoleSharedParams{OrgID: org.ID, UserID: actor})
		if err != nil {
			return notFound(err, "org")
		}
		if role != "admin" {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "admin access is required")
		}
		ref := memberRef(userRef)
		m, err := q.GetMemberForRemoval(ctx, dbq.GetMemberForRemovalParams{OrgID: org.ID, UserID: ref.UserID, Username: ref.Username})
		if err != nil {
			return notFound(err, "member")
		}
		if m.IsAgent {
			return httpx.NotFound("member")
		}
		access := "all"
		if m.Role == in.Role {
			// A no-op; the access of a member is read for the answer.
			if in.Role == "member" {
				ra, err := q.GetMemberForAccess(ctx, dbq.GetMemberForAccessParams{OrgID: org.ID, UserID: &m.UserID})
				if err != nil {
					return notFound(err, "member")
				}
				access = ra.TeamAccess
			}
			out = MemberRoleResult{UserID: m.UserID, Username: m.Username, Role: m.Role, TeamAccess: access}
			return nil
		}
		if in.Role == "member" {
			if m.IsPlatformAdmin {
				return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "a platform admin cannot be made a member; remove the platform admin role first")
			}
			n, err := q.CountOrgAdmins(ctx, org.ID)
			if err != nil {
				return fmt.Errorf("count admins: %w", err)
			}
			if n <= 1 {
				return httpx.Errorf(http.StatusConflict, httpx.CodeConflict, "the last admin of the org cannot be made a member")
			}
		}
		if n, err := q.SetOrgMemberRole(ctx, dbq.SetOrgMemberRoleParams{OrgID: org.ID, UserID: m.UserID, Role: in.Role}); err != nil {
			return fmt.Errorf("set role: %w", err)
		} else if n != 1 {
			return httpx.NotFound("member")
		}
		if in.Role == "admin" {
			if err := q.SetMemberTeamAccess(ctx, dbq.SetMemberTeamAccessParams{OrgID: org.ID, UserID: m.UserID, TeamAccess: TeamAccessAll}); err != nil {
				return fmt.Errorf("set team access: %w", err)
			}
			if _, err := q.DeleteMemberTeamsExcept(ctx, dbq.DeleteMemberTeamsExceptParams{OrgID: org.ID, UserID: m.UserID, KeepTeamIds: []uuid.UUID{}}); err != nil {
				return fmt.Errorf("delete team rows: %w", err)
			}
		} else {
			// A demoted admin was always "all" and stays so.
			access = "all"
		}
		u := m.UserID
		out = MemberRoleResult{UserID: u, Username: m.Username, Role: in.Role, TeamAccess: access, Changed: true}
		return audit.Write(ctx, q, audit.Entry{OrgID: &org.ID, Action: audit.MemberRoleChanged, ActorID: &actor, Via: via,
			SubjectType: audit.SubjectUser, SubjectID: &u, Detail: in.Role})
	})
	if err != nil {
		return MemberRoleResult{}, err
	}
	return out, nil
}
