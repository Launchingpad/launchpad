-- LAUN-383: document templates (docs/internal/decisions-T144-document-templates.md).
-- team_id NULL is an org template (every member reads it); a team template is
-- read by the members who see its team (T20). Writes are admin scope.

-- name: ListDocumentTemplates :many
-- scope: team (decisions-T144 #5)
-- The org templates plus the templates of the teams the caller sees.
--   team_id   the ?team= filter: org templates plus that team's. NULL: all.
--   all_teams, team_ids  the caller's access (T20 #15).
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.title, t.content, t.created_at, t.updated_at
FROM document_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id)
  AND (t.team_id IS NULL
       OR ((sqlc.narg(team_id)::uuid IS NULL OR t.team_id = sqlc.narg(team_id)::uuid)
           AND (sqlc.arg(all_teams)::bool OR t.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
ORDER BY t.team_id NULLS FIRST, lower(t.name), t.id;

-- name: GetDocumentTemplate :one
-- scope: team (decisions-T144 #5)
-- A template of a hidden team is no row, as a missing one.
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.title, t.content, t.created_at, t.updated_at
FROM document_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND (t.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR t.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: LockDocumentTemplate :one
-- scope: team (decisions-T144 #5)
-- As GetDocumentTemplate, and locks the row for a change or a delete.
SELECT t.id, t.org_id, t.team_id, t.name, t.title, t.content, t.created_at, t.updated_at
FROM document_templates t
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND (t.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR t.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
FOR UPDATE OF t;

-- name: CountDocumentTemplates :one
-- scope: admin
-- The templates of one scope: team_id NULL counts the org templates.
SELECT count(*)::int FROM document_templates
WHERE org_id = $1 AND team_id IS NOT DISTINCT FROM sqlc.narg(team_id)::uuid;

-- name: InsertDocumentTemplate :one
-- scope: admin
INSERT INTO document_templates (org_id, team_id, name, title, content)
VALUES ($1, sqlc.narg(team_id), $2, $3, $4)
RETURNING id, org_id, team_id, name, title, content, created_at, updated_at;

-- name: UpdateDocumentTemplate :one
-- scope: admin
UPDATE document_templates
SET name = $3, title = $4, content = $5, updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING id, org_id, team_id, name, title, content, created_at, updated_at;

-- name: DeleteDocumentTemplate :exec
-- scope: admin
DELETE FROM document_templates WHERE org_id = $1 AND id = $2;
