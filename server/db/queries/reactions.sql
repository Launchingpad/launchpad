-- name: InsertReaction :one
-- scope: resolved
-- The caller resolved the target with its own scope first (an issue by
-- reference, a comment by GetComment, a project update by project and id).
-- A repeat of the same (member, target, emoji) inserts nothing: no row, no event.
INSERT INTO reactions (org_id, user_id, emoji, issue_id, comment_id, project_update_id)
VALUES (@org_id, @user_id, @emoji, sqlc.narg(issue_id), sqlc.narg(comment_id), sqlc.narg(project_update_id))
ON CONFLICT DO NOTHING
RETURNING id;

-- name: DeleteIssueReaction :one
-- scope: resolved
-- The caller's own row only (user_id), on a target the caller resolved. Each target
-- has its own query so the partial unique index of that target serves it.
DELETE FROM reactions
WHERE org_id = @org_id AND issue_id = @target_id AND user_id = @user_id AND emoji = @emoji
RETURNING id;

-- name: DeleteCommentReaction :one
-- scope: resolved
-- The caller's own row only (user_id), on a target the caller resolved. Each target
-- has its own query so the partial unique index of that target serves it.
DELETE FROM reactions
WHERE org_id = @org_id AND comment_id = @target_id AND user_id = @user_id AND emoji = @emoji
RETURNING id;

-- name: DeleteProjectUpdateReaction :one
-- scope: resolved
-- The caller's own row only (user_id), on a target the caller resolved. Each target
-- has its own query so the partial unique index of that target serves it.
DELETE FROM reactions
WHERE org_id = @org_id AND project_update_id = @target_id AND user_id = @user_id AND emoji = @emoji
RETURNING id;

-- name: CountIssueReactionEmoji :one
-- scope: resolved
-- Distinct emoji on one target the caller resolved (the cap).
SELECT count(DISTINCT emoji)::int FROM reactions
WHERE org_id = @org_id AND issue_id = @target_id;

-- name: CountCommentReactionEmoji :one
-- scope: resolved
-- Distinct emoji on one target the caller resolved (the cap).
SELECT count(DISTINCT emoji)::int FROM reactions
WHERE org_id = @org_id AND comment_id = @target_id;

-- name: CountProjectUpdateReactionEmoji :one
-- scope: resolved
-- Distinct emoji on one target the caller resolved (the cap).
SELECT count(DISTINCT emoji)::int FROM reactions
WHERE org_id = @org_id AND project_update_id = @target_id;

-- name: ListReactionRows :many
-- scope: resolved
-- Every reaction on the given targets, oldest first, with who reacted. The ids
-- come from rows the caller already read with its own scope.
SELECT r.issue_id, r.comment_id, r.project_update_id, r.emoji, u.id AS user_id, u.username, u.name
FROM reactions r JOIN users u ON u.id = r.user_id
WHERE r.org_id = @org_id
  AND (r.issue_id = ANY(@issue_ids::uuid[])
    OR r.comment_id = ANY(@comment_ids::uuid[])
    OR r.project_update_id = ANY(@project_update_ids::uuid[]))
ORDER BY r.created_at, r.id;

-- name: ProjectUpdateInProject :one
-- scope: resolved
-- The project was resolved with the caller's scope; this checks the update is its.
SELECT id FROM project_updates WHERE org_id = $1 AND project_id = $2 AND id = $3;
