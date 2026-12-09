-- Initiatives (LAUN-271, docs/internal/decisions-T99-initiatives.md).
--
-- Every write is admin scope (T99 #14), so these queries carry the admin tag
-- or take ids a scoped resolver returned. The reads (list, get, the rollup,
-- the resource list) are hand-written in internal/tracker/initiatives.go with
-- the initiativeScope, projectScope and documentScope helpers.

-- name: InsertInitiative :one
-- scope: admin
INSERT INTO initiatives (org_id, name, description, content, status, priority, owner_id, team_id, target_date, emoji, parent_id, created_by)
VALUES ($1, $2, $3, $4, $5, sqlc.narg(priority), sqlc.narg(owner_id), sqlc.narg(team_id), sqlc.narg(target_date), sqlc.narg(emoji), sqlc.narg(parent_id), sqlc.narg(created_by))
RETURNING *;

-- name: LockInitiative :one
-- scope: admin
SELECT * FROM initiatives WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: UpdateInitiative :one
-- scope: resolved
UPDATE initiatives
SET name = $3, description = $4, content = $5, status = $6, priority = sqlc.narg(priority), owner_id = sqlc.narg(owner_id),
    team_id = sqlc.narg(team_id), target_date = sqlc.narg(target_date), emoji = sqlc.narg(emoji),
    parent_id = sqlc.narg(parent_id), archived_at = sqlc.narg(archived_at), version = version + 1, updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING *;

-- name: TouchInitiative :one
-- scope: resolved
-- A change to the labels, projects or resources alone still bumps version and updated_at.
UPDATE initiatives SET version = version + 1, updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING *;

-- name: DeleteInitiative :exec
-- scope: resolved
DELETE FROM initiatives WHERE org_id = $1 AND id = $2;

-- name: BumpInitiativeChildren :exec
-- scope: resolved
-- A delete clears parent_id of the children by the foreign key (SET NULL); this gives each child a new
-- version and updated_at, so a client that holds the old row sees the change (LAUN-273, T145 #8).
UPDATE initiatives SET version = version + 1, updated_at = now() WHERE org_id = $1 AND parent_id = $2;

-- name: InitiativeAncestors :many
-- scope: admin
-- The chain from the given initiative up to its root, nearest first (depth 1 is the initiative itself).
-- Read under the org's tree lock to check a new parent for a loop and for the depth limit (T145 #4).
WITH RECURSIVE up(id, parent_id, depth) AS (
  SELECT i.id, i.parent_id, 1 FROM initiatives i WHERE i.org_id = sqlc.arg(org_id) AND i.id = sqlc.arg(id)
  UNION ALL
  SELECT p.id, p.parent_id, u.depth + 1 FROM up u JOIN initiatives p ON p.org_id = sqlc.arg(org_id) AND p.id = u.parent_id
  WHERE u.depth < 50
)
SELECT id, depth::int AS depth FROM up ORDER BY depth;

-- name: InitiativeSubtreeHeight :one
-- scope: admin
-- The number of levels in the subtree under (and including) the initiative: 1 for a leaf.
WITH RECURSIVE down(id, depth) AS (
  SELECT i.id, 1 FROM initiatives i WHERE i.org_id = sqlc.arg(org_id) AND i.id = sqlc.arg(id)
  UNION ALL
  SELECT c.id, d.depth + 1 FROM down d JOIN initiatives c ON c.org_id = sqlc.arg(org_id) AND c.parent_id = d.id
  WHERE d.depth < 50
)
SELECT COALESCE(max(depth), 1)::int AS height FROM down;

-- name: CountInitiativesOfTeam :one
-- scope: admin
-- A team delete checks it: the lead team FK has no SET NULL (T99 #5).
SELECT count(*)::int FROM initiatives WHERE org_id = $1 AND team_id = $2;

-- name: LockProjectsForLink :many
-- scope: admin
-- Share-locks the named projects of the org in id order, so a concurrent project delete waits.
SELECT id FROM projects
WHERE org_id = sqlc.arg(org_id) AND id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY id
FOR SHARE;

-- name: InsertInitiativeProject :execrows
-- scope: resolved
INSERT INTO initiative_projects (org_id, initiative_id, project_id) VALUES ($1, $2, $3)
ON CONFLICT (initiative_id, project_id) DO NOTHING;

-- name: DeleteInitiativeProject :execrows
-- scope: resolved
DELETE FROM initiative_projects WHERE org_id = $1 AND initiative_id = $2 AND project_id = $3;

-- name: ListInitiativeLabelIDs :many
-- scope: resolved
SELECT label_id FROM initiative_label_assignments WHERE org_id = $1 AND initiative_id = $2;

-- name: InsertInitiativeLabelAssignment :exec
-- scope: resolved
INSERT INTO initiative_label_assignments (org_id, initiative_id, label_id) VALUES ($1, $2, $3)
ON CONFLICT (initiative_id, label_id) DO NOTHING;

-- name: DeleteInitiativeLabelAssignment :exec
-- scope: resolved
DELETE FROM initiative_label_assignments WHERE org_id = $1 AND initiative_id = $2 AND label_id = $3;

-- name: ListLabelsForInitiatives :many
-- scope: resolved
SELECT a.initiative_id, l.id, l.name, l.color, l.parent_id
FROM initiative_label_assignments a
JOIN project_labels l ON l.org_id = a.org_id AND l.id = a.label_id
WHERE a.org_id = $1 AND a.initiative_id = ANY(sqlc.arg(initiative_ids)::uuid[])
ORDER BY a.initiative_id, lower(l.name);

-- name: CountInitiativeResources :one
-- scope: resolved
SELECT count(*)::int FROM initiative_resources WHERE org_id = $1 AND initiative_id = $2;

-- name: InsertInitiativeResource :one
-- scope: resolved
INSERT INTO initiative_resources (org_id, initiative_id, label, url, document_id, created_by)
VALUES ($1, $2, $3, sqlc.narg(url), sqlc.narg(document_id), sqlc.narg(created_by))
RETURNING *;

-- name: GetInitiativeResource :one
-- scope: resolved
SELECT * FROM initiative_resources WHERE org_id = $1 AND initiative_id = $2 AND id = $3 FOR UPDATE;

-- name: UpdateInitiativeResource :one
-- scope: resolved
UPDATE initiative_resources SET label = $4, url = sqlc.narg(url), updated_at = now()
WHERE org_id = $1 AND initiative_id = $2 AND id = $3
RETURNING *;

-- name: DeleteInitiativeResource :exec
-- scope: resolved
DELETE FROM initiative_resources WHERE org_id = $1 AND initiative_id = $2 AND id = $3;

-- name: GetDocumentTitleForLink :one
-- scope: admin
SELECT id, title FROM documents WHERE org_id = $1 AND id = $2;

-- name: InitiativeExists :one
-- scope: team
-- Visible when it has no lead team or the caller sees it (T99 #12); the parent check of a document.
SELECT i.id FROM initiatives i WHERE i.org_id = $1 AND i.id = $2
  AND (i.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: CountInitiativeDocuments :one
-- scope: admin
-- The documents attached to the initiative (LAUN-382): its delete is refused while any exists.
SELECT count(*) FROM documents WHERE org_id = $1 AND initiative_id = $2;

-- ---------------------------------------------------------------------------
-- Initiative updates (LAUN-272, decisions-T136)
-- ---------------------------------------------------------------------------

-- name: InsertInitiativeUpdate :one
-- scope: resolved
INSERT INTO initiative_updates (org_id, initiative_id, author_id, health, body)
VALUES ($1, $2, $3, $4, $5)
RETURNING *;

-- name: GetInitiativeUpdateForUpdate :one
-- scope: resolved
SELECT * FROM initiative_updates WHERE org_id = $1 AND initiative_id = $2 AND id = $3 FOR UPDATE;

-- name: EditInitiativeUpdate :exec
-- scope: resolved
UPDATE initiative_updates SET health = $4, body = $5, edited_at = $6, edited_health_changed = edited_health_changed OR sqlc.arg(health_changed)::boolean
WHERE org_id = $1 AND initiative_id = $2 AND id = $3;

-- name: DeleteInitiativeUpdate :exec
-- scope: resolved
DELETE FROM initiative_updates WHERE org_id = $1 AND initiative_id = $2 AND id = $3;

-- name: InitiativeVisibleTeam :one
-- scope: team
-- The lead team (NULL: org-level) and the archive time of an initiative the caller sees (T99 #12): the visibility check, the event scope and the read-only check of an update.
SELECT i.team_id, i.archived_at FROM initiatives i WHERE i.org_id = $1 AND i.id = $2
  AND (i.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[])));
