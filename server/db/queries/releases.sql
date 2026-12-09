-- LAUN-308 (decisions-T119-releases.md): release pipelines (a team's ordered
-- stages), releases and their linked issues. Every query filters by org_id.
-- The team id always comes from resolveTeam (a hidden team is 404).

-- name: ListReleaseStages :many
-- scope: resolved
SELECT * FROM release_stages WHERE org_id = $1 AND team_id = $2 ORDER BY position;

-- name: InsertReleaseStage :one
-- scope: admin
INSERT INTO release_stages (org_id, team_id, name, position, target_state_id)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: UpdateReleaseStage :exec
-- scope: admin
UPDATE release_stages SET name = $4, position = $5, target_state_id = $6, updated_at = now()
WHERE org_id = $1 AND team_id = $2 AND id = $3;

-- name: DeleteReleaseStage :exec
-- scope: admin
DELETE FROM release_stages WHERE org_id = $1 AND team_id = $2 AND id = $3;

-- name: CountReleasesInStage :one
-- scope: resolved
SELECT count(*) FROM releases WHERE org_id = $1 AND team_id = $2 AND stage_id = $3;

-- name: InsertRelease :one
-- scope: resolved
INSERT INTO releases (org_id, team_id, stage_id, name, version, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetRelease :one
-- scope: resolved
SELECT * FROM releases WHERE org_id = $1 AND team_id = $2 AND id = $3;

-- name: GetReleaseByVersion :one
-- scope: resolved
SELECT * FROM releases WHERE org_id = $1 AND team_id = $2 AND version = $3;

-- name: ListReleases :many
-- scope: resolved
-- Newest first by created_at (an id is not insertion order). stage_id NULL
-- (the zero uuid is not used) means every stage.
SELECT r.*, (SELECT count(*) FROM release_issues ri WHERE ri.org_id = r.org_id AND ri.release_id = r.id)::bigint AS issue_count
FROM releases r
WHERE r.org_id = sqlc.arg(org_id) AND r.team_id = sqlc.arg(team_id)
  AND (sqlc.narg(stage_id)::uuid IS NULL OR r.stage_id = sqlc.narg(stage_id)::uuid)
  AND (sqlc.narg(after_at)::timestamptz IS NULL OR (r.created_at, r.id) < (sqlc.narg(after_at)::timestamptz, sqlc.narg(after_id)::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT sqlc.arg(row_limit);

-- name: UpdateRelease :one
-- scope: resolved
UPDATE releases SET name = $4, version = $5, stage_id = $6, updated_at = now()
WHERE org_id = $1 AND team_id = $2 AND id = $3
RETURNING *;

-- name: DeleteRelease :exec
-- scope: admin
DELETE FROM releases WHERE org_id = $1 AND team_id = $2 AND id = $3;

-- name: ListReleaseIssues :many
-- scope: resolved
-- The issues of one release (the release is of a resolved team), by number.
SELECT i.id, i.number, i.title, i.state_id, i.archived_at, s.name AS state_name, s.type AS state_type
FROM release_issues ri
JOIN issues i ON i.org_id = ri.org_id AND i.id = ri.issue_id
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
WHERE ri.org_id = $1 AND ri.release_id = $2
ORDER BY i.number;

-- name: InsertReleaseIssue :execrows
-- scope: resolved
INSERT INTO release_issues (org_id, release_id, issue_id) VALUES ($1, $2, $3)
ON CONFLICT (release_id, issue_id) DO NOTHING;

-- name: DeleteReleaseIssue :execrows
-- scope: resolved
DELETE FROM release_issues WHERE org_id = $1 AND release_id = $2 AND issue_id = $3;

-- name: ListReleaseIssueIDs :many
-- scope: resolved
-- Lock order: by id, as linkAndMove locks issues.
SELECT issue_id FROM release_issues WHERE org_id = $1 AND release_id = $2 ORDER BY issue_id;

-- name: ListTeamIssuesByNumber :many
-- scope: resolved
-- The issues of one resolved team with these numbers, in id order (lock order).
SELECT id, number FROM issues
WHERE org_id = $1 AND team_id = $2 AND number = ANY($3::int[])
ORDER BY id;
