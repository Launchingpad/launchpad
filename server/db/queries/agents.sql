-- Agent users (decisions-T10, decisions-T47): the delete.

-- name: CountOtherOrgMemberships :one
-- scope: admin
-- Memberships of the user in orgs other than $1. An agent made by POST
-- /agents has none; a user with some is not deleted here (decisions-T47 #4).
SELECT count(*) FROM org_members WHERE org_id <> $1 AND user_id = $2;

-- name: DeleteAgentUser :execrows
-- scope: admin
-- Hard delete of an agent user. The foreign keys do the rest: tokens,
-- memberships and every row keyed by the membership go (CASCADE); authors,
-- assignees, creators, leads and actors become NULL (SET NULL). The caller
-- has checked that the user is a member of its org.
DELETE FROM users WHERE id = $1 AND is_agent;

-- name: UpdateAgentUser :one
-- scope: admin
-- LAUN-417 (decisions-T47 #11): rename and/or (de)activate an agent. The caller
-- has checked that the user is an agent and a member of its org. A deactivated
-- agent keeps its rows; auth refuses its tokens while deactivated_at is set.
UPDATE users SET
  name = COALESCE(sqlc.narg('name')::text, name),
  deactivated_at = CASE
    WHEN sqlc.narg('active')::boolean IS NULL THEN deactivated_at
    WHEN sqlc.narg('active')::boolean THEN NULL
    ELSE COALESCE(deactivated_at, now()) END,
  updated_at = now()
WHERE id = sqlc.arg('id') AND is_agent
RETURNING id, username, name, email, is_agent, created_at, deactivated_at;

-- name: GetUserForAgentUpdate :one
-- scope: admin
-- The agent's name and deactivation before the update (to tell what changed).
-- The caller has checked that the user is a member of its org.
SELECT name, deactivated_at FROM users WHERE id = $1 AND is_agent FOR UPDATE;
