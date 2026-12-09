-- LAUN-266 (T62): a person's own saved new-issue drafts. Every query acts on the
-- caller's own rows (org_id AND user_id); a draft older than 6 months is never
-- read (the cutoff is an argument: the clock is the service's).

-- name: ListMyIssueDrafts :many
-- scope: team
-- Own rows; a draft whose team the caller cannot see (T20) is left out.
SELECT d.*, t.key AS team_key FROM issue_drafts d
LEFT JOIN teams t ON t.org_id = d.org_id AND t.id = d.team_id
WHERE d.org_id = sqlc.arg(org_id) AND d.user_id = sqlc.arg(user_id)
  AND d.updated_at > sqlc.arg(cutoff)::timestamptz
  AND (d.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR d.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
ORDER BY d.updated_at DESC, d.id DESC
LIMIT 100;

-- name: CountMyIssueDrafts :one
-- scope: own
SELECT count(*) FROM issue_drafts WHERE org_id = $1 AND user_id = $2 AND updated_at > $3;

-- name: LockMemberForIssueDraft :one
-- scope: own
-- Serialises the writes of one member, so the cap holds under concurrent PUTs.
-- No row: the caller is not a member (any more).
SELECT user_id FROM org_members WHERE org_id = $1 AND user_id = $2 FOR NO KEY UPDATE;

-- name: UpsertMyIssueDraft :one
-- scope: own
-- The row of another person or org with the same id never matches: the conflict
-- update is bound to the owner, so such an id gives no row (the caller answers 404).
INSERT INTO issue_drafts (id, org_id, user_id, team_id, title, description, state, priority, assignee, labels, due_date, estimate)
VALUES (sqlc.arg(id), sqlc.arg(org_id), sqlc.arg(user_id), sqlc.narg(team_id), sqlc.arg(title), sqlc.arg(description),
        sqlc.narg(state), sqlc.arg(priority), sqlc.narg(assignee), sqlc.arg(labels)::text[], sqlc.narg(due_date), sqlc.narg(estimate))
ON CONFLICT (id) DO UPDATE SET
  team_id = EXCLUDED.team_id, title = EXCLUDED.title, description = EXCLUDED.description,
  state = EXCLUDED.state, priority = EXCLUDED.priority, assignee = EXCLUDED.assignee,
  labels = EXCLUDED.labels, due_date = EXCLUDED.due_date, estimate = EXCLUDED.estimate, updated_at = now()
WHERE issue_drafts.org_id = EXCLUDED.org_id AND issue_drafts.user_id = EXCLUDED.user_id
RETURNING *;

-- name: DeleteMyIssueDraft :execrows
-- scope: own
DELETE FROM issue_drafts WHERE org_id = $1 AND user_id = $2 AND id = $3;

-- name: DeleteMyExpiredIssueDrafts :execrows
-- scope: own
-- The expiry: the caller's drafts not touched since the cutoff go at the caller's next save.
DELETE FROM issue_drafts WHERE org_id = $1 AND user_id = $2 AND updated_at <= $3;

-- name: GetMyIssueDraftID :one
-- scope: own
SELECT id FROM issue_drafts WHERE org_id = $1 AND user_id = $2 AND id = $3;
