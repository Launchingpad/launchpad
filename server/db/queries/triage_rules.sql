-- LAUN-282 (decisions-T105-triage-rules.md): per-team triage rules.
-- Every query filters by org_id.

-- name: ListTriageRules :many
-- scope: resolved
-- The team id comes from resolveTeam (a hidden team is 404) or from the
-- locked issue's own team (the write path that put the issue in triage).
-- Position order: the first matching rule wins.
SELECT * FROM triage_rules WHERE org_id = $1 AND team_id = $2 ORDER BY position;

-- name: ListTriageRuleLabels :many
-- scope: resolved
-- Every label row of the team's rules, in one statement with the rules'
-- positions, so a rule and its labels are read in one pass.
SELECT l.rule_id, l.label_id, l.kind
FROM triage_rule_labels l
JOIN triage_rules r ON r.org_id = l.org_id AND r.id = l.rule_id
WHERE r.org_id = $1 AND r.team_id = $2
ORDER BY l.rule_id, l.kind, l.label_id;

-- name: DeleteTriageRules :exec
-- scope: admin
-- The label rows go with their rule (ON DELETE CASCADE).
DELETE FROM triage_rules WHERE org_id = $1 AND team_id = $2;

-- name: InsertTriageRule :one
-- scope: admin
INSERT INTO triage_rules (org_id, team_id, position, name, enabled, match_priorities, match_unassigned,
                          match_project_id, set_assignee_id, set_project_id, set_priority)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
RETURNING id;

-- name: InsertTriageRuleLabel :exec
-- scope: admin
INSERT INTO triage_rule_labels (org_id, rule_id, label_id, kind) VALUES ($1, $2, $3, $4);

-- name: TriageUserSeesTeam :one
-- scope: system
-- A rule never gives access (T20): the user is a current, active member of
-- the org (an agent too) and sees the team: an org admin, an 'all' member, or
-- a team_members row. Any other team_access value fails closed.
SELECT u.id FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = sqlc.arg('user_id')::uuid AND u.deactivated_at IS NULL
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR EXISTS (SELECT 1 FROM team_members tm
                  WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id AND tm.team_id = sqlc.arg('team_id')::uuid));

-- name: TriageLabelsLive :many
-- scope: system
-- Of the given label ids, the ones of this org that are not archived and
-- belong to the org or to this team.
SELECT id FROM labels
WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]) AND archived_at IS NULL
  AND (team_id IS NULL OR team_id = sqlc.arg('team_id')::uuid);

-- name: TriageProjectOpenToTeam :one
-- scope: system
-- A project of the org that is open to the team: it has no project_teams
-- rows, or one of them is this team (the rule of a normal create, T20 #36).
-- A rule must never set, or match on, a project the team's members cannot see.
SELECT p.id FROM projects p
WHERE p.org_id = $1 AND p.id = $2
  AND (NOT EXISTS (SELECT 1 FROM project_teams pt WHERE pt.org_id = p.org_id AND pt.project_id = p.id)
       OR EXISTS (SELECT 1 FROM project_teams pt WHERE pt.org_id = p.org_id AND pt.project_id = p.id
                  AND pt.team_id = sqlc.arg('team_id')::uuid));

-- name: GetIssueForTriage :one
-- scope: resolved
-- The preview reads one issue the caller already resolved (a hidden issue is
-- 404 there). No lock: the preview writes nothing.
SELECT * FROM issues WHERE org_id = $1 AND id = $2;

-- name: SetTeamTriageRulesMode :exec
-- scope: admin
-- LAUN-390: first or all (CHECK). The caller holds the team lock.
UPDATE teams SET triage_rules_mode = $3, updated_at = now() WHERE org_id = $1 AND id = $2;
