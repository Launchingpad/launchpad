-- LAUN-253: saved issue views (docs/internal/decisions-T58-views.md). A view holds
-- no issue; the tag is org because the predicate is the owner or the workspace scope.

-- name: ListSavedViews :many
-- scope: org
-- The caller's personal views and every workspace view of the org.
SELECT id, org_id, owner_id, scope, name, description, version, config, created_at, updated_at
FROM saved_views
WHERE org_id = $1 AND (scope = 'workspace' OR owner_id = $2)
ORDER BY lower(name), id;

-- name: GetSavedView :one
-- scope: org
-- A personal view of another member is no row, as a missing one.
SELECT id, org_id, owner_id, scope, name, description, version, config, created_at, updated_at
FROM saved_views
WHERE org_id = $1 AND id = $2 AND (scope = 'workspace' OR owner_id = $3);

-- name: GetSavedViewForUpdate :one
-- scope: org
-- As GetSavedView, and locks the row: a change or a delete reads the scope it
-- writes from, so two writers cannot undo each other (decisions-T58 #5).
SELECT id, org_id, owner_id, scope, name, description, version, config, created_at, updated_at
FROM saved_views
WHERE org_id = $1 AND id = $2 AND (scope = 'workspace' OR owner_id = $3)
FOR UPDATE;

-- name: CountSavedViews :one
-- scope: org
-- The views one member owns in the org (the cap).
SELECT count(*)::int FROM saved_views WHERE org_id = $1 AND owner_id = $2;

-- name: InsertSavedView :one
-- scope: org
INSERT INTO saved_views (org_id, owner_id, scope, name, description, version, config)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING id, org_id, owner_id, scope, name, description, version, config, created_at, updated_at;

-- name: UpdateSavedView :one
-- scope: org
UPDATE saved_views
SET scope = $3, name = $4, description = $5, version = $6, config = $7, updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING id, org_id, owner_id, scope, name, description, version, config, created_at, updated_at;

-- name: DeleteSavedView :exec
-- scope: org
DELETE FROM saved_views WHERE org_id = $1 AND id = $2;
