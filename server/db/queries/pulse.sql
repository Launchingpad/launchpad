-- Pulse (LAUN-296, decisions-T87).

-- name: SetPulseLastDue :exec
-- scope: none
UPDATE orgs SET pulse_last_due_at = $2 WHERE id = $1;

-- name: SetPulseDefaultCadence :exec
-- scope: none
UPDATE orgs SET pulse_default_cadence = $2, updated_at = now() WHERE id = $1;

-- name: SetPulseDueHour :exec
-- scope: none
UPDATE orgs SET pulse_due_hour = $2, updated_at = now() WHERE id = $1;

-- name: GetPulseOrgSettings :one
-- scope: none
SELECT pulse_default_cadence, pulse_due_hour FROM orgs WHERE id = $1;

-- name: GetPulsePreferences :one
-- scope: own
-- The caller's own row; no row means the defaults (follow the org, sidebar always).
SELECT cadence, sidebar, seen_at FROM pulse_preferences WHERE org_id = $1 AND user_id = $2;

-- name: UpsertPulsePreferences :exec
-- scope: own
INSERT INTO pulse_preferences (org_id, user_id, cadence, sidebar)
VALUES ($1, $2, sqlc.narg('cadence'), sqlc.arg('sidebar'))
ON CONFLICT (org_id, user_id) DO UPDATE
    SET cadence = EXCLUDED.cadence, sidebar = EXCLUDED.sidebar, updated_at = now();

-- name: MarkPulseSeen :exec
-- scope: own
INSERT INTO pulse_preferences (org_id, user_id, seen_at) VALUES ($1, $2, $3)
ON CONFLICT (org_id, user_id) DO UPDATE SET seen_at = EXCLUDED.seen_at, updated_at = now();

-- name: CountPulseUnseen :one
-- scope: project
-- Updates of the caller's for_me set (a project the caller leads or follows)
-- by other people since the mark, in projects the caller sees (T20 #36).
SELECT count(*)::bigint FROM project_updates pu
JOIN projects p ON p.org_id = pu.org_id AND p.id = pu.project_id
WHERE pu.org_id = $1 AND p.archived_at IS NULL
  AND pu.created_at > sqlc.arg(since)::timestamptz
  AND pu.author_id IS DISTINCT FROM sqlc.arg(user_id)::uuid
  AND (p.lead_id = sqlc.arg(user_id)::uuid
       OR EXISTS (SELECT 1 FROM project_follows f
                  WHERE f.org_id = p.org_id AND f.project_id = p.id AND f.user_id = sqlc.arg(user_id)::uuid)
       OR EXISTS (SELECT 1 FROM project_members pm
                  WHERE pm.org_id = p.org_id AND pm.project_id = p.id AND pm.user_id = sqlc.arg(user_id)::uuid))
  AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: CountPulseUnseenInitiatives :one
-- scope: team
-- Updates of initiatives the caller owns, by other people, since the mark, on
-- initiatives the caller sees (T99 #12: no lead team, or the caller sees it).
SELECT count(*)::bigint FROM initiative_updates iu
JOIN initiatives i ON i.org_id = iu.org_id AND i.id = iu.initiative_id
WHERE iu.org_id = $1 AND i.archived_at IS NULL
  AND iu.created_at > sqlc.arg(since)::timestamptz
  AND iu.author_id IS DISTINCT FROM sqlc.arg(user_id)::uuid
  AND i.owner_id = sqlc.arg(user_id)::uuid
  AND (i.team_id IS NULL OR (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[])));

-- name: ListPulseRecipients :many
-- scope: system
-- Active human members whose cadence is not never: their own choice, else the org default.
SELECT m.user_id, COALESCE(pp.cadence, o.pulse_default_cadence)::text AS cadence
FROM org_members m
JOIN users u ON u.id = m.user_id
JOIN orgs o ON o.id = m.org_id
LEFT JOIN pulse_preferences pp ON pp.org_id = m.org_id AND pp.user_id = m.user_id
WHERE m.org_id = $1 AND u.deactivated_at IS NULL AND NOT u.is_agent
  AND COALESCE(pp.cadence, o.pulse_default_cadence) <> 'never'
ORDER BY m.user_id;

-- name: CountPulseSummary :one
-- scope: system
-- The summary of one person: updates in (since, until] by other people, in
-- projects the person leads or follows with the updates choice on, that the
-- person sees (the member's own team access, as ListNotifyEligibleProjectUsers).
SELECT count(*)::bigint AS updates, count(DISTINCT pu.project_id)::bigint AS projects
FROM project_updates pu
JOIN projects p ON p.org_id = pu.org_id AND p.id = pu.project_id
JOIN org_members m ON m.org_id = pu.org_id AND m.user_id = sqlc.arg(user_id)::uuid
WHERE pu.org_id = $1 AND p.archived_at IS NULL
  AND pu.created_at > sqlc.arg(since)::timestamptz AND pu.created_at <= sqlc.arg(until)::timestamptz
  AND pu.author_id IS DISTINCT FROM sqlc.arg(user_id)::uuid
  AND (p.lead_id = sqlc.arg(user_id)::uuid
       OR EXISTS (SELECT 1 FROM project_follows f
                  WHERE f.org_id = p.org_id AND f.project_id = p.id AND f.user_id = sqlc.arg(user_id)::uuid AND f.updates))
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id)
       OR EXISTS (SELECT 1 FROM project_teams pst
                  JOIN team_members tm ON tm.org_id = pst.org_id AND tm.team_id = pst.team_id
                  WHERE pst.org_id = p.org_id AND pst.project_id = p.id AND tm.user_id = m.user_id));

-- name: GetMailOrgSlug :one
-- scope: none
-- The slug for the links of a Pulse summary mail.
SELECT slug FROM orgs WHERE id = $1;
