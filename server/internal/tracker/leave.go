package tracker

import (
	"context"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"devops/internal/audit"
	"devops/internal/auth"
	"devops/internal/database"
	"devops/internal/dbq"
	"devops/internal/httpx"
)

// LeftOrg is what LeaveOrg tells the audit line: ids and a name, never an email.
type LeftOrg struct {
	ID       uuid.UUID
	Username string
}

// LeaveOrg removes the human userID from org on their own request
// (decisions-T88 #15 to #20, LAUN-298). One transaction. Lock order: the team
// access lock (T20 #65), the platform-admin advisory lock (T12 #24), then the
// caller's membership and user rows. Refused with 409: the org's last admin,
// the caller's only org (the account would go: not done here), and the last
// active platform admin. An agent is 403 (it has no such route). The shared
// T54 body ends the membership: org tokens revoked, authorship cleared, the
// member foreign keys remove the per-member rows. The users row stays. No event (the audit row, T89, is written in the transaction).
func (s *Service) LeaveOrg(ctx context.Context, org *auth.Org, userID uuid.UUID, via string) (LeftOrg, error) {
	var out LeftOrg
	err := database.InTx(ctx, s.pool, func(tx pgx.Tx) error {
		q := dbq.New(tx)
		if err := LockTeamAccessGuard(ctx, q, org.ID); err != nil {
			return err
		}
		if err := q.LockPlatformAdmins(ctx); err != nil {
			return fmt.Errorf("platform admin lock: %w", err)
		}
		m, err := q.GetMemberForRemoval(ctx, dbq.GetMemberForRemovalParams{OrgID: org.ID, UserID: &userID})
		if err != nil {
			return notFound(err, "org")
		}
		if m.IsAgent {
			return httpx.Errorf(http.StatusForbidden, httpx.CodeForbidden, "an agent cannot leave an org")
		}
		if m.Role == "admin" {
			n, err := q.CountOrgAdmins(ctx, org.ID)
			if err != nil {
				return fmt.Errorf("count admins: %w", err)
			}
			if n <= 1 {
				return conflict("you are the last admin of this org; make another member an admin first")
			}
		}
		others, err := q.CountOtherOrgMemberships(ctx, dbq.CountOtherOrgMembershipsParams{OrgID: org.ID, UserID: userID})
		if err != nil {
			return fmt.Errorf("count memberships: %w", err)
		}
		if others == 0 {
			return conflict("this is your only org; ask an admin to remove you")
		}
		if m.IsPlatformAdmin {
			n, err := q.CountActivePlatformAdmins(ctx)
			if err != nil {
				return fmt.Errorf("count platform admins: %w", err)
			}
			if n <= 1 {
				return conflict("you are the last active platform admin; add another platform admin first")
			}
		}
		if err := removeMembershipTx(ctx, q, org.ID, userID); err != nil {
			return err
		}
		out = LeftOrg{ID: userID, Username: m.Username}
		// The audit row commits with the removal (decisions-T89 #6): ids only
		// (actor and subject are the person), never an email (decisions-T126 #7).
		return audit.Write(ctx, q, audit.Entry{OrgID: &org.ID, Action: audit.MemberLeft, ActorID: &userID, Via: via,
			SubjectType: audit.SubjectUser, SubjectID: &userID})
	})
	if err != nil {
		return LeftOrg{}, err
	}
	return out, nil
}
