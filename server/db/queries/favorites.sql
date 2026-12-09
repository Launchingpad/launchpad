-- LAUN-252 (T53): a member's favourites. The member routes read and write the
-- caller's own rows (org_id AND user_id). A favourite of a project or team the
-- caller cannot see is left out of the list (T20); the rows stay.

-- name: ListMyFavoriteProjects :many
-- scope: project
-- The caller's project favourites whose project the caller sees (T20 #36).
SELECT f.id, f.project_id, f.position, f.created_at, p.name, p.emoji
FROM favorites f
JOIN projects p ON p.org_id = f.org_id AND p.id = f.project_id
WHERE f.org_id = $1 AND f.user_id = $2 AND f.kind = 'project'
  AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: ListMyFavoriteTeams :many
-- scope: team
-- The caller's team favourites whose team the caller sees (T20 #14).
SELECT f.id, f.team_id, f.position, f.created_at, t.key, t.name
FROM favorites f
JOIN teams t ON t.org_id = f.org_id AND t.id = f.team_id
WHERE f.org_id = $1 AND f.user_id = $2 AND f.kind = 'team'
  AND (sqlc.arg(all_teams)::bool OR t.id = ANY(sqlc.arg(team_ids)::uuid[]));

-- name: LockMemberForFavorite :one
-- scope: own
-- Serialises the writes of one member, so the cap and the position hold under
-- concurrent requests. No row: the caller is not a member (any more).
SELECT user_id FROM org_members WHERE org_id = $1 AND user_id = $2 FOR NO KEY UPDATE;

-- name: CountMyFavorites :one
-- scope: own
SELECT count(*)::int FROM favorites WHERE org_id = $1 AND user_id = $2;

-- name: NextMyFavoritePosition :one
-- scope: own
SELECT (COALESCE(max(position), -1) + 1)::int FROM favorites WHERE org_id = $1 AND user_id = $2;

-- name: InsertFavorite :one
-- scope: own
-- A repeat of the same (member, target) inserts nothing: no row.
INSERT INTO favorites (org_id, user_id, kind, project_id, team_id, position)
VALUES (@org_id, @user_id, @kind, sqlc.narg(project_id), sqlc.narg(team_id), @position)
ON CONFLICT DO NOTHING
RETURNING id;

-- name: DeleteMyFavorite :one
-- scope: own
DELETE FROM favorites WHERE org_id = $1 AND user_id = $2 AND id = $3 RETURNING id;

-- name: ListMyFavoriteIDs :many
-- scope: own
-- Every own row, hidden targets too, in the stored order.
SELECT id FROM favorites WHERE org_id = $1 AND user_id = $2 ORDER BY position, created_at, id;

-- name: SetMyFavoritePositions :exec
-- scope: own
UPDATE favorites SET position = o.pos
FROM (SELECT x.id, y.pos FROM unnest(@ids::uuid[]) WITH ORDINALITY AS x(id, n)
      JOIN unnest(@positions::int[]) WITH ORDINALITY AS y(pos, n) ON y.n = x.n) AS o
WHERE favorites.org_id = $1 AND favorites.user_id = $2 AND favorites.id = o.id;
