-- LAUN-274 (decisions-T76-project-dependencies.md): project dependencies.
-- One row is "blocker blocks blocked". An edge is violated while BOTH projects
-- are open (not completed or canceled), both dates are set, and the blocked
-- project starts before the blocker's target date (no clock involved).

-- name: ListProjectDependencies :many
-- scope: project
-- The edges that touch any of the given projects, only where BOTH ends are
-- visible to the caller (T20 #36, as the issue relation list #41): an edge to
-- a hidden project is left out, no placeholder, no count.
SELECT d.id, d.blocker_id, d.blocked_id, d.created_at, d.created_by,
       u.username AS creator_username, u.name AS creator_name,
       br.name AS blocker_name, br.state AS blocker_state, br.emoji AS blocker_emoji,
       br.start_date AS blocker_start_date, br.target_date AS blocker_target_date,
       bd.name AS blocked_name, bd.state AS blocked_state, bd.emoji AS blocked_emoji,
       bd.start_date AS blocked_start_date, bd.target_date AS blocked_target_date,
       (bd.start_date IS NOT NULL AND br.target_date IS NOT NULL AND bd.start_date < br.target_date
        AND br.state NOT IN ('completed', 'canceled') AND bd.state NOT IN ('completed', 'canceled'))::bool AS violated
FROM project_dependencies d
JOIN projects br ON br.org_id = d.org_id AND br.id = d.blocker_id
JOIN projects bd ON bd.org_id = d.org_id AND bd.id = d.blocked_id
LEFT JOIN users u ON u.id = d.created_by
WHERE d.org_id = $1
  AND (d.blocker_id = ANY(sqlc.arg(project_ids)::uuid[]) OR d.blocked_id = ANY(sqlc.arg(project_ids)::uuid[]))
  AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = br.org_id AND pst.project_id = br.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = br.org_id AND pst.project_id = br.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
  AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = bd.org_id AND pst.project_id = bd.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = bd.org_id AND pst.project_id = bd.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
ORDER BY d.created_at, d.id;

-- name: DeleteProjectDependency :one
-- scope: project
-- Deletes only an edge that touches the project in the path (resolved) and
-- whose other end the caller sees: else it is not found (T20 #41 rule).
DELETE FROM project_dependencies d
WHERE d.org_id = $1 AND d.id = $2
  AND (d.blocker_id = sqlc.arg(project_id) OR d.blocked_id = sqlc.arg(project_id))
  AND EXISTS (SELECT 1 FROM projects o WHERE o.org_id = d.org_id
    AND o.id = CASE WHEN d.blocker_id = sqlc.arg(project_id) THEN d.blocked_id ELSE d.blocker_id END
    AND (sqlc.arg(all_teams)::bool
      OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = o.org_id AND pst.project_id = o.id)
      OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = o.org_id AND pst.project_id = o.id
                 AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
RETURNING d.id, d.blocker_id, d.blocked_id;

-- name: InsertProjectDependency :one
-- scope: resolved
-- Both projects were resolved with the caller's scope first.
INSERT INTO project_dependencies (org_id, blocker_id, blocked_id, created_by)
VALUES ($1, $2, $3, $4)
RETURNING id, created_at;

-- name: LockProjectDependencies :exec
-- scope: none
-- One writer at a time per org, so the cap and the loop check hold under
-- concurrency. The lock ends with the transaction.
SELECT pg_advisory_xact_lock(hashtextextended('project_dependencies:' || sqlc.arg(org_id)::text, 0));

-- name: ProjectDependencyPairExists :one
-- scope: resolved
-- An edge between the two projects in either direction (the pair index).
SELECT EXISTS (
    SELECT 1 FROM project_dependencies
    WHERE org_id = $1 AND ((blocker_id = $2 AND blocked_id = $3) OR (blocker_id = $3 AND blocked_id = $2))
) AS found;

-- name: CountProjectDependencies :one
-- scope: resolved
-- Every edge of the project, hidden ends included (the cap is a fixed number,
-- the answer names no project).
SELECT count(*)::int FROM project_dependencies
WHERE org_id = $1 AND (blocker_id = $2 OR blocked_id = $2);

-- name: ProjectDependencyReaches :one
-- scope: resolved
-- True when `from` already blocks `target`, directly or through other projects
-- (any visibility): adding "target blocks from" would then make a loop.
WITH RECURSIVE walk(id) AS (
    SELECT sqlc.arg(from_id)::uuid
  UNION
    SELECT d.blocked_id FROM project_dependencies d JOIN walk w ON d.blocker_id = w.id
    WHERE d.org_id = $1
)
SELECT EXISTS (SELECT 1 FROM walk WHERE id = sqlc.arg(target_id)::uuid) AS found;
