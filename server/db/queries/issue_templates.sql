-- LAUN-255: issue templates (docs/internal/decisions-T79-issue-templates.md).
-- team_id NULL is an org template (every member reads it); a team template is
-- read by the members who see its team (T20). Writes are admin scope.

-- name: ListIssueTemplates :many
-- scope: team (decisions-T79 #6)
-- The org templates plus the templates of the teams the caller sees.
--   team_id   the ?team= filter: org templates plus that team's. NULL: all.
--   all_teams, team_ids  the caller's access (T20 #15).
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.title, t.description, t.priority, t.estimate,
       t.assignee_id, t.project_id, t.state_id, t.is_default, t.created_at, t.updated_at
FROM issue_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id)
  AND (t.team_id IS NULL
       OR ((sqlc.narg(team_id)::uuid IS NULL OR t.team_id = sqlc.narg(team_id)::uuid)
           AND (sqlc.arg(all_teams)::bool OR t.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
ORDER BY t.team_id NULLS FIRST, lower(t.name), t.id;

-- name: GetIssueTemplate :one
-- scope: team (decisions-T79 #6)
-- A template of a hidden team is no row, as a missing one.
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.title, t.description, t.priority, t.estimate,
       t.assignee_id, t.project_id, t.state_id, t.is_default, t.created_at, t.updated_at
FROM issue_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND (t.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR t.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: LockIssueTemplate :one
-- scope: team (decisions-T79 #6)
-- As GetIssueTemplate, and locks the row for a change or a delete.
SELECT t.id, t.org_id, t.team_id, t.name, t.title, t.description, t.priority, t.estimate,
       t.assignee_id, t.project_id, t.state_id, t.is_default, t.created_at, t.updated_at
FROM issue_templates t
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND (t.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR t.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
FOR UPDATE OF t;

-- name: CountIssueTemplates :one
-- scope: admin
-- The templates of one scope: team_id NULL counts the org templates.
SELECT count(*)::int FROM issue_templates
WHERE org_id = $1 AND team_id IS NOT DISTINCT FROM sqlc.narg(team_id)::uuid;

-- name: InsertIssueTemplate :one
-- scope: admin
INSERT INTO issue_templates (org_id, team_id, name, title, description, priority, estimate, assignee_id, project_id, state_id, is_default)
VALUES ($1, sqlc.narg(team_id), $2, $3, $4, sqlc.narg(priority), sqlc.narg(estimate), sqlc.narg(assignee_id),
        sqlc.narg(project_id), sqlc.narg(state_id), $5)
RETURNING id, org_id, team_id, name, title, description, priority, estimate, assignee_id, project_id, state_id, is_default, created_at, updated_at;

-- name: UpdateIssueTemplate :one
-- scope: admin
UPDATE issue_templates
SET name = $3, title = $4, description = $5, priority = sqlc.narg(priority), estimate = sqlc.narg(estimate),
    assignee_id = sqlc.narg(assignee_id), project_id = sqlc.narg(project_id), state_id = sqlc.narg(state_id),
    is_default = $6, updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING id, org_id, team_id, name, title, description, priority, estimate, assignee_id, project_id, state_id, is_default, created_at, updated_at;

-- name: ClearTeamDefaultTemplate :exec
-- scope: admin
-- Before one template becomes the team's default, in the same transaction.
UPDATE issue_templates SET is_default = false, updated_at = now()
WHERE org_id = $1 AND team_id = $2 AND is_default AND id <> $3;

-- name: DeleteIssueTemplate :exec
-- scope: admin
DELETE FROM issue_templates WHERE org_id = $1 AND id = $2;

-- name: ListIssueTemplateLabelRows :many
-- scope: resolved
-- The label ids of templates the caller already read with its own scope.
SELECT template_id, label_id FROM issue_template_labels
WHERE org_id = $1 AND template_id = ANY(sqlc.arg(template_ids)::uuid[])
ORDER BY template_id, label_id;

-- name: DeleteIssueTemplateLabels :exec
-- scope: admin
DELETE FROM issue_template_labels WHERE org_id = $1 AND template_id = $2;

-- name: InsertIssueTemplateLabel :exec
-- scope: admin
INSERT INTO issue_template_labels (org_id, template_id, label_id) VALUES ($1, $2, $3)
ON CONFLICT DO NOTHING;

-- name: GetTemplateAssigneeUsername :one
-- scope: org
-- The username of a member who can still be assigned (not deactivated), or no row.
SELECT u.username FROM org_members m
JOIN users u ON u.id = m.user_id
WHERE m.org_id = $1 AND m.user_id = $2 AND u.deactivated_at IS NULL;

-- name: ListIssueTemplateSubRows :many
-- scope: resolved
-- The sub-issue template ids, in order, of templates the caller already read with its own scope.
SELECT template_id, sub_template_id FROM issue_template_subs
WHERE org_id = $1 AND template_id = ANY(sqlc.arg(template_ids)::uuid[])
ORDER BY template_id, position;

-- name: DeleteIssueTemplateSubs :exec
-- scope: admin
DELETE FROM issue_template_subs WHERE org_id = $1 AND template_id = $2;

-- name: InsertIssueTemplateSub :exec
-- scope: admin
INSERT INTO issue_template_subs (org_id, template_id, sub_template_id, position) VALUES ($1, $2, $3, $4);

-- name: IssueTemplateIsSub :one
-- scope: admin
-- True when another template lists this one as a sub-issue template.
SELECT EXISTS (SELECT 1 FROM issue_template_subs WHERE org_id = $1 AND sub_template_id = $2);

-- name: IssueTemplateHasSubs :one
-- scope: admin
SELECT EXISTS (SELECT 1 FROM issue_template_subs WHERE org_id = $1 AND template_id = $2);
