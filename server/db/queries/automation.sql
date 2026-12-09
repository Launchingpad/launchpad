-- Team automations (LAUN-257, docs/internal/decisions-T80-team-automations.md).

-- name: ListAutomationTeams :many
-- scope: system
-- The teams with an automation on (the job's start list). Archived teams are left alone.
SELECT org_id, id FROM teams
WHERE archived_at IS NULL AND (auto_close_days IS NOT NULL OR auto_archive_months IS NOT NULL)
ORDER BY org_id, id;

-- name: UpdateTeamAutomation :exec
-- scope: admin
UPDATE teams SET auto_close_days = $3, auto_archive_months = $4, updated_at = now()
WHERE org_id = $1 AND id = $2;

-- name: ListAutoCloseCandidates :many
-- scope: system
-- Issues of ONE team that the close automation may close: not archived, state
-- type backlog or unstarted, last activity at or before the cutoff (the latest
-- of updated_at, imported_at (LAUN-424), the last comment and the last activity
-- row; a subscription, a mute or a reaction is no activity), no open sub-issue and no open merge
-- request link (decisions-T80 #5). With issue_id the
-- same test for one issue (the re-check under its row lock).
SELECT i.id
FROM issues i
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
WHERE i.org_id = sqlc.arg(org_id) AND i.team_id = sqlc.arg(team_id) AND i.archived_at IS NULL
  AND (sqlc.narg(issue_id)::uuid IS NULL OR i.id = sqlc.narg(issue_id)::uuid)
  AND s.type IN ('backlog', 'unstarted')
  AND i.updated_at <= sqlc.arg(cutoff)::timestamptz -- cheap first test; the latest-activity test below implies it
  AND NOT EXISTS (SELECT 1 FROM mr_links ml WHERE ml.org_id = i.org_id AND ml.issue_id = i.id AND ml.state = 'opened')
  AND GREATEST(
        i.updated_at,
        COALESCE(i.imported_at, i.updated_at),
        COALESCE((SELECT max(c.created_at) FROM comments c WHERE c.org_id = i.org_id AND c.issue_id = i.id), i.updated_at),
        COALESCE((SELECT max(a.created_at) FROM issue_activity a WHERE a.org_id = i.org_id AND a.issue_id = i.id), i.updated_at)
      ) <= sqlc.arg(cutoff)::timestamptz
  AND NOT EXISTS (
        SELECT 1 FROM issues ch JOIN workflow_states cs ON cs.org_id = ch.org_id AND cs.id = ch.state_id
        WHERE ch.org_id = i.org_id AND ch.parent_id = i.id AND ch.archived_at IS NULL
          AND cs.type NOT IN ('completed', 'canceled'))
ORDER BY i.updated_at, i.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListAutoArchiveCandidates :many
-- scope: system
-- Issues of ONE team that the archive automation may archive: not archived,
-- state type completed or canceled, closed (the later of its closing time and
-- updated_at, so a restore or any edit starts the wait again) at or before the
-- cutoff, and no open sub-issue. With issue_id the same test for one issue.
SELECT i.id
FROM issues i
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
WHERE i.org_id = sqlc.arg(org_id) AND i.team_id = sqlc.arg(team_id) AND i.archived_at IS NULL
  AND (sqlc.narg(issue_id)::uuid IS NULL OR i.id = sqlc.narg(issue_id)::uuid)
  AND s.type IN ('completed', 'canceled')
  AND i.updated_at <= sqlc.arg(cutoff)::timestamptz -- cheap first test; GREATEST(..., updated_at) <= cutoff implies it
  AND GREATEST(COALESCE(i.completed_at, i.canceled_at, i.updated_at), i.updated_at, COALESCE(i.imported_at, i.updated_at)) <= sqlc.arg(cutoff)::timestamptz
  AND NOT EXISTS (
        SELECT 1 FROM issues ch JOIN workflow_states cs ON cs.org_id = ch.org_id AND cs.id = ch.state_id
        WHERE ch.org_id = i.org_id AND ch.parent_id = i.id AND ch.archived_at IS NULL
          AND cs.type NOT IN ('completed', 'canceled'))
ORDER BY i.updated_at, i.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ArchiveIssue :one
-- scope: resolved
-- version bump like any change; archived_at and updated_at are the caller's clock.
UPDATE issues SET archived_at = sqlc.arg(at), updated_at = sqlc.arg(at), version = version + 1
WHERE org_id = $1 AND id = $2 AND archived_at IS NULL
RETURNING *;

-- name: UnarchiveIssue :one
-- scope: resolved
UPDATE issues SET archived_at = NULL, updated_at = sqlc.arg(at), version = version + 1
WHERE org_id = $1 AND id = $2 AND archived_at IS NOT NULL
RETURNING *;

-- name: UpdateTeamCycleMeasure :exec
-- scope: admin
UPDATE teams SET cycle_measure = $3, updated_at = now()
WHERE org_id = $1 AND id = $2;

-- name: UpdateTeamCyclePlanning :exec
-- scope: admin
-- LAUN-363: the default estimate (NULL off), the late-completion grace hours
-- and the weekend days.
UPDATE teams SET default_estimate = $3, cycle_late_hours = $4, cycle_weekend_days = $5, updated_at = now()
WHERE org_id = $1 AND id = $2;
