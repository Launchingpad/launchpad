-- Project members (LAUN-357, decisions-T114). Membership grants no access (T20):
-- every caller resolves the project with its own scope first.

-- name: ListProjectMembers :many
-- scope: resolved
SELECT u.id, u.username, u.name, m.created_at
FROM project_members m
JOIN users u ON u.id = m.user_id
WHERE m.org_id = @org_id AND m.project_id = @project_id AND u.deactivated_at IS NULL
ORDER BY m.created_at, u.username, u.id;

-- name: InsertProjectMember :one
-- scope: resolved
-- A repeat inserts nothing: no row returned, so no event.
INSERT INTO project_members (org_id, project_id, user_id)
VALUES (@org_id, @project_id, @user_id)
ON CONFLICT DO NOTHING
RETURNING created_at;

-- name: GetProjectMemberCreatedAt :one
-- scope: resolved
SELECT created_at FROM project_members WHERE org_id = @org_id AND project_id = @project_id AND user_id = @user_id;

-- name: DeleteProjectMember :one
-- scope: resolved
DELETE FROM project_members
WHERE org_id = @org_id AND project_id = @project_id AND user_id = @user_id
RETURNING user_id;

-- name: InsertMembershipFollow :exec
-- scope: resolved
-- The follow a new member gets, with the default choices. An existing follow is
-- the member's own and stays as it is (not marked as from the membership).
INSERT INTO project_follows (org_id, user_id, project_id, from_membership)
VALUES (@org_id, @user_id, @project_id, true)
ON CONFLICT DO NOTHING;

-- name: DeleteMembershipFollow :exec
-- scope: resolved
-- Removes the follow only when the membership made it and the member did not touch it since.
DELETE FROM project_follows
WHERE org_id = @org_id AND user_id = @user_id AND project_id = @project_id AND from_membership;

-- name: GetProjectMembershipFacts :one
-- scope: resolved
-- The lead (who may change others) and whether the project is archived (no change then).
SELECT lead_id, archived_at FROM projects WHERE org_id = @org_id AND id = @project_id;

-- name: GetOrgMemberByID :one
-- scope: org
-- An active member of the org by user id (a human or an agent; the caller checks).
SELECT u.id, u.username, u.name, u.is_agent
FROM org_members m
JOIN users u ON u.id = m.user_id
WHERE m.org_id = @org_id AND u.id = @user_id AND u.deactivated_at IS NULL;
