-- LAUN-305: dashboards (docs/internal/decisions-T120-dashboards.md). A dashboard
-- and its widgets hold queries, never an issue or a result. Visibility: a
-- personal dashboard is its owner's, an org dashboard every member's, a team
-- dashboard the members who see that team (T20): the team predicate is in the
-- statement, so a hidden team's dashboard is no row.

-- name: ListDashboards :many
-- scope: team
SELECT d.id, d.org_id, d.owner_id, d.scope, d.team_id, t.key AS team_key, d.name, d.description, d.filters,
       d.created_at, d.updated_at,
       (SELECT count(*) FROM dashboard_widgets w WHERE w.org_id = d.org_id AND w.dashboard_id = d.id)::int AS widget_count
FROM dashboards d
LEFT JOIN teams t ON t.org_id = d.org_id AND t.id = d.team_id
WHERE d.org_id = $1
  AND ((d.scope = 'personal' AND d.owner_id = $2)
    OR d.scope = 'org'
    OR (d.scope = 'team' AND (sqlc.arg(all_teams)::bool OR d.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
ORDER BY lower(d.name), d.id;

-- name: GetDashboard :one
-- scope: team
SELECT d.id, d.org_id, d.owner_id, d.scope, d.team_id, t.key AS team_key, d.name, d.description, d.filters,
       d.created_at, d.updated_at,
       (SELECT count(*) FROM dashboard_widgets w WHERE w.org_id = d.org_id AND w.dashboard_id = d.id)::int AS widget_count
FROM dashboards d
LEFT JOIN teams t ON t.org_id = d.org_id AND t.id = d.team_id
WHERE d.org_id = $1 AND d.id = $2
  AND ((d.scope = 'personal' AND d.owner_id = $3)
    OR d.scope = 'org'
    OR (d.scope = 'team' AND (sqlc.arg(all_teams)::bool OR d.team_id = ANY(sqlc.arg(team_ids)::uuid[]))));

-- name: LockDashboard :one
-- scope: team
-- As GetDashboard, and locks the row: a change reads the scope it writes from.
SELECT d.id, d.org_id, d.owner_id, d.scope, d.team_id, d.name, d.description, d.filters
FROM dashboards d
WHERE d.org_id = $1 AND d.id = $2
  AND ((d.scope = 'personal' AND d.owner_id = $3)
    OR d.scope = 'org'
    OR (d.scope = 'team' AND (sqlc.arg(all_teams)::bool OR d.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
FOR UPDATE OF d;

-- name: CountDashboards :one
-- scope: own
-- The dashboards one member owns in the org (the cap).
SELECT count(*)::int FROM dashboards WHERE org_id = $1 AND owner_id = $2;

-- name: InsertDashboard :one
-- scope: resolved
-- The caller resolved the team through the scoped resolver.
INSERT INTO dashboards (org_id, owner_id, scope, team_id, name, description, filters)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id;

-- name: UpdateDashboard :exec
-- scope: resolved
UPDATE dashboards
SET owner_id = $3, scope = $4, team_id = $5, name = $6, description = $7, filters = $8, updated_at = now()
WHERE org_id = $1 AND id = $2;

-- name: TouchDashboard :exec
-- scope: resolved
UPDATE dashboards SET updated_at = now() WHERE org_id = $1 AND id = $2;

-- name: DeleteDashboard :exec
-- scope: resolved
DELETE FROM dashboards WHERE org_id = $1 AND id = $2;

-- name: ListDashboardWidgets :many
-- scope: resolved
-- The dashboard was read through GetDashboard.
SELECT id, org_id, dashboard_id, kind, title, query, position, created_at, updated_at
FROM dashboard_widgets
WHERE org_id = $1 AND dashboard_id = $2
ORDER BY position, id;

-- name: LockDashboardWidgets :many
-- scope: resolved
SELECT id, org_id, dashboard_id, kind, title, query, position, created_at, updated_at
FROM dashboard_widgets
WHERE org_id = $1 AND dashboard_id = $2
ORDER BY position, id
FOR UPDATE;

-- name: InsertDashboardWidget :one
-- scope: resolved
INSERT INTO dashboard_widgets (org_id, dashboard_id, kind, title, query, position)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, org_id, dashboard_id, kind, title, query, position, created_at, updated_at;

-- name: UpdateDashboardWidget :exec
-- scope: resolved
UPDATE dashboard_widgets SET kind = $4, title = $5, query = $6, position = $7, updated_at = now()
WHERE org_id = $1 AND dashboard_id = $2 AND id = $3;

-- name: DeleteDashboardWidget :exec
-- scope: resolved
DELETE FROM dashboard_widgets WHERE org_id = $1 AND dashboard_id = $2 AND id = $3;
