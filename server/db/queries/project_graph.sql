-- LAUN-306 (decisions-T84-project-graph.md): the project graph.

-- name: ListSnapshotProjects :many
-- scope: system
-- The projects the snapshot job writes: not archived, started or paused,
-- with the org time zone that decides "today".
SELECT p.org_id, p.id, o.time_zone
FROM projects p JOIN orgs o ON o.id = p.org_id
WHERE p.archived_at IS NULL AND p.state IN ('started', 'paused')
ORDER BY p.org_id, p.id;

-- name: UpsertProjectSnapshots :execrows
-- scope: resolved
-- One row per team of the project's issues per day. Counts are of the
-- non-archived issues in the project now; scope is every issue whose state is
-- not canceled or triage. Points are the estimate, or 1 with none. A team
-- with earlier rows but no issue now gets zeros. A rewrite that changes
-- nothing writes nothing.
WITH src AS (
    SELECT i.team_id,
        count(*) FILTER (WHERE s.type NOT IN ('canceled', 'triage'))::integer AS scope_count,
        count(*) FILTER (WHERE s.type = 'started')::integer AS started_count,
        count(*) FILTER (WHERE s.type = 'completed')::integer AS completed_count,
        count(*) FILTER (WHERE s.type = 'canceled')::integer AS canceled_count,
        COALESCE(sum(COALESCE(i.estimate, 1)) FILTER (WHERE s.type NOT IN ('canceled', 'triage')), 0)::bigint AS scope_points,
        COALESCE(sum(COALESCE(i.estimate, 1)) FILTER (WHERE s.type = 'started'), 0)::bigint AS started_points,
        COALESCE(sum(COALESCE(i.estimate, 1)) FILTER (WHERE s.type = 'completed'), 0)::bigint AS completed_points
    FROM issues i
    JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
    WHERE i.org_id = sqlc.arg(org_id)::uuid AND i.project_id = sqlc.arg(project_id)::uuid AND i.archived_at IS NULL
    GROUP BY i.team_id
), tm AS (
    SELECT team_id FROM src
    UNION
    SELECT ps.team_id FROM project_snapshots ps
    WHERE ps.org_id = sqlc.arg(org_id)::uuid AND ps.project_id = sqlc.arg(project_id)::uuid
)
INSERT INTO project_snapshots (org_id, project_id, team_id, snapshot_date,
    scope_count, started_count, completed_count, canceled_count, scope_points, started_points, completed_points)
SELECT sqlc.arg(org_id)::uuid, sqlc.arg(project_id)::uuid, tm.team_id, sqlc.arg(snapshot_date)::date,
    COALESCE(src.scope_count, 0), COALESCE(src.started_count, 0), COALESCE(src.completed_count, 0),
    COALESCE(src.canceled_count, 0), COALESCE(src.scope_points, 0), COALESCE(src.started_points, 0),
    COALESCE(src.completed_points, 0)
FROM tm LEFT JOIN src ON src.team_id = tm.team_id
ON CONFLICT (project_id, team_id, snapshot_date) DO UPDATE SET
    scope_count = EXCLUDED.scope_count, started_count = EXCLUDED.started_count,
    completed_count = EXCLUDED.completed_count, canceled_count = EXCLUDED.canceled_count,
    scope_points = EXCLUDED.scope_points, started_points = EXCLUDED.started_points,
    completed_points = EXCLUDED.completed_points, updated_at = now()
WHERE (project_snapshots.scope_count, project_snapshots.started_count, project_snapshots.completed_count,
       project_snapshots.canceled_count, project_snapshots.scope_points, project_snapshots.started_points,
       project_snapshots.completed_points)
  IS DISTINCT FROM
      (EXCLUDED.scope_count, EXCLUDED.started_count, EXCLUDED.completed_count, EXCLUDED.canceled_count,
       EXCLUDED.scope_points, EXCLUDED.started_points, EXCLUDED.completed_points);

-- name: ListProjectSnapshotDays :many
-- scope: team
-- The daily series of one project, summed over the teams the caller sees (T20 #37).
SELECT snapshot_date,
       sum(scope_count)::bigint AS scope_count, sum(started_count)::bigint AS started_count,
       sum(completed_count)::bigint AS completed_count,
       sum(scope_points)::bigint AS scope_points, sum(started_points)::bigint AS started_points,
       sum(completed_points)::bigint AS completed_points
FROM project_snapshots
WHERE org_id = $1 AND project_id = sqlc.arg(project_id)::uuid
  AND (sqlc.arg(all_teams)::bool OR team_id = ANY(sqlc.arg(team_ids)::uuid[]))
GROUP BY snapshot_date
ORDER BY snapshot_date;

-- name: ProjectBreakdownByAssignee :many
-- scope: team
-- Scope (not canceled, not triage) and completed issue counts per assignee, for the issues of teams the caller sees.
SELECT i.assignee_id,
       count(*) FILTER (WHERE s.type NOT IN ('canceled', 'triage'))::int AS scope_count,
       count(*) FILTER (WHERE s.type = 'completed')::int AS completed_count
FROM issues i
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
WHERE i.org_id = $1 AND i.project_id = sqlc.arg(project_id)::uuid AND i.archived_at IS NULL
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
GROUP BY i.assignee_id
HAVING count(*) FILTER (WHERE s.type NOT IN ('canceled', 'triage')) > 0
ORDER BY 2 DESC, 1;

-- name: ProjectBreakdownByLabel :many
-- scope: team
-- The same per label; an issue with two labels is in both rows, one with none is the null row.
SELECT l.id AS label_id, l.name AS label_name, l.color AS label_color,
       count(*) FILTER (WHERE s.type NOT IN ('canceled', 'triage'))::int AS scope_count,
       count(*) FILTER (WHERE s.type = 'completed')::int AS completed_count
FROM issues i
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
LEFT JOIN issue_labels il ON il.org_id = i.org_id AND il.issue_id = i.id
LEFT JOIN labels l ON l.org_id = il.org_id AND l.id = il.label_id
WHERE i.org_id = $1 AND i.project_id = sqlc.arg(project_id)::uuid AND i.archived_at IS NULL
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
GROUP BY l.id, l.name, l.color
HAVING count(*) FILTER (WHERE s.type NOT IN ('canceled', 'triage')) > 0
ORDER BY 4 DESC, l.name;

-- name: HasProjectSnapshotSince :one
-- scope: resolved
-- True when a row of the project was written or changed at or after a time: the final snapshot of an ended project.
SELECT EXISTS (SELECT 1 FROM project_snapshots WHERE org_id = $1 AND project_id = $2 AND updated_at >= $3);
