-- LAUN-276 (decisions-T69): external links on a project. Every caller resolved
-- the project with ProjectExists (project scope, T20 #36) first, so a hidden
-- project is 404 before any of these run.

-- name: LockProjectForResources :one
-- scope: resolved
-- Serialises the cap check and the order of one project's resources.
SELECT id FROM projects WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: ListProjectResources :many
-- scope: resolved
SELECT * FROM project_resources WHERE org_id = $1 AND project_id = $2
ORDER BY sort_order, created_at, id;

-- name: GetProjectResource :one
-- scope: resolved
SELECT * FROM project_resources WHERE org_id = $1 AND project_id = $2 AND id = $3;

-- name: CountProjectResources :one
-- scope: resolved
SELECT count(*) FROM project_resources WHERE org_id = $1 AND project_id = $2;

-- name: InsertProjectResource :one
-- scope: resolved
INSERT INTO project_resources (org_id, project_id, label, url, sort_order, created_by)
VALUES (@org_id, @project_id, @label, @url,
        (SELECT COALESCE(max(r.sort_order) + 1, 0) FROM project_resources r WHERE r.org_id = @org_id AND r.project_id = @project_id),
        @created_by)
RETURNING *;

-- name: UpdateProjectResource :one
-- scope: resolved
UPDATE project_resources
SET label = COALESCE(sqlc.narg(label), label), url = COALESCE(sqlc.narg(url), url), updated_at = now()
WHERE org_id = @org_id AND project_id = @project_id AND id = @id
RETURNING *;

-- name: DeleteProjectResource :one
-- scope: resolved
DELETE FROM project_resources WHERE org_id = $1 AND project_id = $2 AND id = $3
RETURNING id;

-- name: SetProjectResourceOrder :exec
-- scope: resolved
UPDATE project_resources SET sort_order = @sort_order
WHERE org_id = @org_id AND project_id = @project_id AND id = @id;
