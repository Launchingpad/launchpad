-- LAUN-283 (docs/internal/decisions-T106-triage-settings.md): per-team Triage
-- settings and the people on duty. Every query filters by org_id.

-- name: UpdateTeamTriageSettings :exec
-- scope: admin
UPDATE teams
SET triage_enabled = $3, triage_require_priority = $4, triage_mode = $5, triage_rotation = $6, updated_at = now()
WHERE org_id = $1 AND id = $2;

-- name: ListTriageSettingsDuty :many
-- scope: resolved
-- The team id comes from resolveTeam (a hidden team is 404) or from the
-- issue's own team under its row lock. In rotation order.
SELECT user_id FROM team_triage_duty
WHERE org_id = $1 AND team_id = $2
ORDER BY position, user_id;

-- name: DeleteTriageSettingsDuty :exec
-- scope: admin
DELETE FROM team_triage_duty WHERE org_id = $1 AND team_id = $2;

-- name: InsertTriageSettingsDuty :exec
-- scope: admin
INSERT INTO team_triage_duty (org_id, team_id, user_id, position) VALUES ($1, $2, $3, $4);

-- name: FilterTriageSettingsDutyUsers :many
-- scope: system
-- Of user_ids, those who may be on duty for the team: active members of THIS
-- org (a person or an agent) who see the team (an org admin, an 'all' member
-- or a team_members row; any other value fails closed). A PUT refuses an id
-- that is not returned (another org, a deactivated user, a hidden team).
SELECT u.id FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = ANY(sqlc.arg('user_ids')::uuid[])
  AND u.deactivated_at IS NULL
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR EXISTS (SELECT 1 FROM team_members tm
                  WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id AND tm.team_id = sqlc.arg('team_id')::uuid));
