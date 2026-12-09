-- LAUN-278: project templates (docs/internal/decisions-T98-project-templates.md).
-- team_id NULL is an org template. A caller reads a template only when it sees
-- EVERY team the template names (#9); the writes are admin scope.

-- name: ListProjectTemplates :many
-- scope: team (decisions-T98 #9)
-- The templates whose teams the caller all sees.
--   team_id   the ?team= filter: org templates plus that team's. NULL: all.
--   all_teams, team_ids  the caller's access (T20 #15).
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.description, t.content, t.emoji, t.status_id,
       t.lead_id, t.start_offset_days, t.target_offset_days, t.created_at, t.updated_at
FROM project_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id)
  AND (sqlc.narg(team_id)::uuid IS NULL OR t.team_id IS NULL OR t.team_id = sqlc.narg(team_id)::uuid)
  AND NOT EXISTS (SELECT 1 FROM project_template_teams pt
                  WHERE pt.org_id = t.org_id AND pt.template_id = t.id
                    AND NOT (sqlc.arg(all_teams)::bool OR pt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
ORDER BY t.team_id NULLS FIRST, lower(t.name), t.id;

-- name: GetProjectTemplate :one
-- scope: team (decisions-T98 #9)
-- A template with a hidden team is no row, as a missing one.
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.description, t.content, t.emoji, t.status_id,
       t.lead_id, t.start_offset_days, t.target_offset_days, t.created_at, t.updated_at
FROM project_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND NOT EXISTS (SELECT 1 FROM project_template_teams pt
                  WHERE pt.org_id = t.org_id AND pt.template_id = t.id
                    AND NOT (sqlc.arg(all_teams)::bool OR pt.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: LockProjectTemplate :one
-- scope: team (decisions-T98 #9)
-- As GetProjectTemplate, and locks the row for a change or a delete.
SELECT t.id, t.org_id, t.team_id, t.name, t.description, t.content, t.emoji, t.status_id,
       t.lead_id, t.start_offset_days, t.target_offset_days, t.created_at, t.updated_at
FROM project_templates t
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND NOT EXISTS (SELECT 1 FROM project_template_teams pt
                  WHERE pt.org_id = t.org_id AND pt.template_id = t.id
                    AND NOT (sqlc.arg(all_teams)::bool OR pt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
FOR UPDATE OF t;

-- name: ShareProjectTemplate :one
-- scope: team (decisions-T98 #9)
-- As GetProjectTemplate, and share-locks the template row for a create from it, so a change or a delete (FOR UPDATE) cannot commit between the reads of its children.
SELECT t.id, t.org_id, t.team_id, tm.key AS team_key, t.name, t.description, t.content, t.emoji, t.status_id,
       t.lead_id, t.start_offset_days, t.target_offset_days, t.created_at, t.updated_at
FROM project_templates t
LEFT JOIN teams tm ON tm.org_id = t.org_id AND tm.id = t.team_id
WHERE t.org_id = sqlc.arg(org_id) AND t.id = sqlc.arg(id)
  AND NOT EXISTS (SELECT 1 FROM project_template_teams pt
                  WHERE pt.org_id = t.org_id AND pt.template_id = t.id
                    AND NOT (sqlc.arg(all_teams)::bool OR pt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
FOR SHARE OF t;

-- name: CountProjectTemplates :one
-- scope: admin
-- The templates of one scope: team_id NULL counts the org templates.
SELECT count(*)::int FROM project_templates
WHERE org_id = $1 AND team_id IS NOT DISTINCT FROM sqlc.narg(team_id)::uuid;

-- name: InsertProjectTemplate :one
-- scope: admin
INSERT INTO project_templates (org_id, team_id, name, description, content, emoji, status_id, lead_id,
                               start_offset_days, target_offset_days)
VALUES ($1, sqlc.narg(team_id), $2, $3, $4, sqlc.narg(emoji), sqlc.narg(status_id), sqlc.narg(lead_id),
        sqlc.narg(start_offset_days), sqlc.narg(target_offset_days))
RETURNING id;

-- name: UpdateProjectTemplate :exec
-- scope: admin
UPDATE project_templates
SET name = $3, description = $4, content = $5, emoji = sqlc.narg(emoji), status_id = sqlc.narg(status_id),
    lead_id = sqlc.narg(lead_id), start_offset_days = sqlc.narg(start_offset_days),
    target_offset_days = sqlc.narg(target_offset_days), updated_at = now()
WHERE org_id = $1 AND id = $2;

-- name: DeleteProjectTemplate :exec
-- scope: admin
DELETE FROM project_templates WHERE org_id = $1 AND id = $2;

-- name: ListProjectTemplateTeamRows :many
-- scope: resolved
-- The team ids of templates the caller already read with its own scope.
SELECT template_id, team_id FROM project_template_teams
WHERE org_id = $1 AND template_id = ANY(sqlc.arg(template_ids)::uuid[])
ORDER BY template_id, team_id;

-- name: ListProjectTemplateLabelRows :many
-- scope: resolved
SELECT template_id, label_id FROM project_template_labels
WHERE org_id = $1 AND template_id = ANY(sqlc.arg(template_ids)::uuid[])
ORDER BY template_id, label_id;

-- name: ListProjectTemplateMilestoneRows :many
-- scope: resolved
SELECT id, template_id, position, name, description, target_offset_days FROM project_template_milestones
WHERE org_id = $1 AND template_id = ANY(sqlc.arg(template_ids)::uuid[])
ORDER BY template_id, position;

-- name: ListProjectTemplateIssueRows :many
-- scope: resolved
SELECT id, template_id, team_id, parent_id, milestone_id, position, title, description, priority, estimate,
       state_id, assignee_id, due_offset_days
FROM project_template_issues
WHERE org_id = $1 AND template_id = ANY(sqlc.arg(template_ids)::uuid[])
ORDER BY template_id, position;

-- name: ListProjectTemplateIssueLabelRows :many
-- scope: resolved
SELECT issue_id, label_id FROM project_template_issue_labels
WHERE org_id = $1 AND issue_id = ANY(sqlc.arg(issue_ids)::uuid[])
ORDER BY issue_id, label_id;

-- name: DeleteProjectTemplateTeams :exec
-- scope: admin
-- Also deletes the preset issues of the teams (cascade): the service writes the
-- whole template, so it inserts them again.
DELETE FROM project_template_teams WHERE org_id = $1 AND template_id = $2;

-- name: InsertProjectTemplateTeam :exec
-- scope: admin
INSERT INTO project_template_teams (org_id, template_id, team_id) VALUES ($1, $2, $3);

-- name: DeleteProjectTemplateLabels :exec
-- scope: admin
DELETE FROM project_template_labels WHERE org_id = $1 AND template_id = $2;

-- name: InsertProjectTemplateLabel :exec
-- scope: admin
INSERT INTO project_template_labels (org_id, template_id, label_id) VALUES ($1, $2, $3);

-- name: DeleteProjectTemplateMilestones :exec
-- scope: admin
DELETE FROM project_template_milestones WHERE org_id = $1 AND template_id = $2;

-- name: InsertProjectTemplateMilestone :one
-- scope: admin
INSERT INTO project_template_milestones (org_id, template_id, position, name, description, target_offset_days)
VALUES ($1, $2, $3, $4, $5, sqlc.narg(target_offset_days))
RETURNING id;

-- name: DeleteProjectTemplateIssues :exec
-- scope: admin
DELETE FROM project_template_issues WHERE org_id = $1 AND template_id = $2;

-- name: InsertProjectTemplateIssue :one
-- scope: admin
INSERT INTO project_template_issues (org_id, template_id, team_id, parent_id, milestone_id, position, title, description,
                                     priority, estimate, state_id, assignee_id, due_offset_days)
VALUES ($1, $2, $3, sqlc.narg(parent_id), sqlc.narg(milestone_id), $4, $5, $6, sqlc.narg(priority), sqlc.narg(estimate),
        sqlc.narg(state_id), sqlc.narg(assignee_id), sqlc.narg(due_offset_days))
RETURNING id;

-- name: InsertProjectTemplateIssueLabel :exec
-- scope: admin
INSERT INTO project_template_issue_labels (org_id, issue_id, label_id) VALUES ($1, $2, $3);

-- name: ProjectTemplateMember :one
-- scope: org
-- A member of the org: the username to assign, and whether the account is
-- deactivated (such a lead or assignee is dropped at use, #10). No row: not a member.
SELECT u.username, (u.deactivated_at IS NOT NULL)::bool AS deactivated FROM org_members m
JOIN users u ON u.id = m.user_id
WHERE m.org_id = $1 AND m.user_id = $2;

-- name: ProjectTemplateIssueLabelsFound :many
-- scope: admin
-- The ids among ids that are labels an issue of team_id may carry: an org label
-- or a label of that team (archived ones count: they are dropped at use, #7).
SELECT id FROM labels
WHERE org_id = $1 AND id = ANY(sqlc.arg(ids)::uuid[])
  AND (team_id IS NULL OR team_id = sqlc.arg(team_id));
