-- Remove a member (decisions-T54, LAUN-332).

-- name: GetMemberForRemoval :one
-- scope: admin
-- The target by id or username; the membership and the user row are locked for
-- the transaction, so removals in two orgs serialise. Another org's
-- user is no row (404).
SELECT m.user_id, m.role, u.username, u.is_agent, u.is_platform_admin
FROM org_members m
JOIN users u ON u.id = m.user_id
WHERE m.org_id = sqlc.arg('org_id')
  AND (u.id = sqlc.narg('user_id')::uuid OR u.username = sqlc.narg('username')::text)
FOR UPDATE OF m, u;

-- name: GetOrgMemberRoleShared :one
-- scope: admin
-- The acting admin's own membership, read again under the lock.
SELECT role FROM org_members WHERE org_id = $1 AND user_id = $2 FOR SHARE;

-- name: CountOrgAdmins :one
-- scope: admin
SELECT count(*) FROM org_members WHERE org_id = $1 AND role = 'admin';

-- name: SetOrgMemberRole :execrows
-- scope: admin
-- Role change (decisions-T54 #12). The caller holds the team access lock and
-- the member row (GetMemberForRemoval).
UPDATE org_members SET role = sqlc.arg('role')
WHERE org_id = sqlc.arg('org_id') AND user_id = sqlc.arg('user_id');

-- name: RevokeOrgTokensOfUser :execrows
-- scope: admin
-- Tokens pinned to the org (revoked, not deleted: the row is the audit).
UPDATE api_tokens SET revoked_at = now()
WHERE org_id = $1 AND user_id = $2 AND revoked_at IS NULL;

-- name: ClearIssueAssigneeOfUser :exec
-- scope: admin
UPDATE issues SET assignee_id = NULL WHERE org_id = $1 AND assignee_id = $2;

-- name: ClearIssueCreatorOfUser :exec
-- scope: admin
UPDATE issues SET creator_id = NULL WHERE org_id = $1 AND creator_id = $2;

-- name: ClearCommentAuthorOfUser :exec
-- scope: admin
UPDATE comments SET author_id = NULL WHERE org_id = $1 AND author_id = $2;

-- name: ClearDocumentCreatorOfUser :exec
-- scope: admin
UPDATE documents SET creator_id = NULL WHERE org_id = $1 AND creator_id = $2;

-- name: ClearProjectLeadOfUser :exec
-- scope: admin
UPDATE projects SET lead_id = NULL WHERE org_id = $1 AND lead_id = $2;

-- name: ClearProjectUpdateAuthorOfUser :exec
-- scope: admin
UPDATE project_updates SET author_id = NULL WHERE org_id = $1 AND author_id = $2;

-- name: ClearInitiativeUpdateAuthorOfUser :exec
-- scope: admin
UPDATE initiative_updates SET author_id = NULL WHERE org_id = $1 AND author_id = $2;

-- name: ClearAttachmentCreatorOfUser :exec
-- scope: admin
UPDATE attachments SET creator_id = NULL WHERE org_id = $1 AND creator_id = $2;

-- name: ClearIssueActivityActorOfUser :exec
-- scope: admin
UPDATE issue_activity SET actor_id = NULL WHERE org_id = $1 AND actor_id = $2;

-- name: ClearIssueStateChangeActorOfUser :exec
-- scope: admin
UPDATE issue_state_changes SET actor_id = NULL WHERE org_id = $1 AND actor_id = $2;

-- name: ClearIssueRelationCreatorOfUser :exec
-- scope: admin
UPDATE issue_relations SET created_by = NULL WHERE org_id = $1 AND created_by = $2;

-- name: ClearEventActorOfUser :exec
-- scope: admin
UPDATE events SET actor_id = NULL WHERE org_id = $1 AND actor_id = $2;

-- name: ClearNotificationActorOfUser :exec
-- scope: admin
UPDATE notifications SET actor_id = NULL WHERE org_id = $1 AND actor_id = $2;

-- name: DeleteOrgMember :execrows
-- scope: admin
-- The membership; the member foreign keys remove every per-member row.
DELETE FROM org_members WHERE org_id = $1 AND user_id = $2;

-- name: DeleteHumanUser :execrows
-- scope: admin
-- The install-wide user, only after the last membership is gone. Never an
-- agent (own route) and never a platform admin.
DELETE FROM users WHERE id = $1 AND NOT is_agent AND NOT is_platform_admin
  AND NOT EXISTS (SELECT 1 FROM org_members WHERE user_id = $1);
