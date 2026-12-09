-- LAUN-351 (T113): a person's own saved comment drafts, one per issue. Every
-- query acts on the caller's own rows (org_id AND user_id); a draft older than
-- 6 months is never read (the cutoff is an argument: the clock is the service's).

-- name: ListMyCommentDrafts :many
-- scope: team
-- Own rows; a draft whose issue sits in a team the caller cannot see (T20) is left out.
SELECT d.id, d.body, d.created_at, d.updated_at, i.id AS issue_id, i.number AS issue_number, i.title AS issue_title, t.key AS team_key
FROM comment_drafts d
JOIN issues i ON i.org_id = d.org_id AND i.id = d.issue_id
JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
WHERE d.org_id = sqlc.arg(org_id) AND d.user_id = sqlc.arg(user_id)
  AND d.updated_at > sqlc.arg(cutoff)::timestamptz
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
ORDER BY d.updated_at DESC, d.id DESC
LIMIT 100;

-- name: CountMyCommentDrafts :one
-- scope: own
SELECT count(*) FROM comment_drafts WHERE org_id = $1 AND user_id = $2 AND updated_at > $3;

-- name: LockMemberForCommentDraft :one
-- scope: own
-- Serialises the writes of one member, so the cap holds under concurrent PUTs.
SELECT user_id FROM org_members WHERE org_id = $1 AND user_id = $2 FOR NO KEY UPDATE;

-- name: UpsertMyCommentDraft :one
-- scope: own
INSERT INTO comment_drafts (id, org_id, user_id, issue_id, body)
VALUES (sqlc.arg(id), sqlc.arg(org_id), sqlc.arg(user_id), sqlc.arg(issue_id), sqlc.arg(body))
ON CONFLICT (org_id, user_id, issue_id) DO UPDATE SET body = EXCLUDED.body, updated_at = now()
RETURNING *;

-- name: DeleteMyCommentDraft :execrows
-- scope: own
DELETE FROM comment_drafts WHERE org_id = $1 AND user_id = $2 AND issue_id = $3;

-- name: DeleteMyExpiredCommentDrafts :execrows
-- scope: own
-- The expiry: the caller's drafts not touched since the cutoff go at the caller's next save.
DELETE FROM comment_drafts WHERE org_id = $1 AND user_id = $2 AND updated_at <= $3;

-- name: HasMyCommentDraft :one
-- scope: own
SELECT EXISTS (SELECT 1 FROM comment_drafts WHERE org_id = $1 AND user_id = $2 AND issue_id = $3);

-- name: GetIssueRefForDraft :one
-- scope: team
-- The identifier parts of one issue the caller can see.
SELECT i.number, t.key AS team_key, i.title FROM issues i
JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
WHERE i.org_id = sqlc.arg(org_id) AND i.id = sqlc.arg(id)
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]));
