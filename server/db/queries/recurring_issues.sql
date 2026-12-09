-- Recurring issues (LAUN-263, docs/internal/decisions-T103-recurring-issues.md).

-- name: ListRecurringIssues :many
-- scope: resolved
-- One team's schedules (the team came from a scoped resolver), oldest first.
SELECT * FROM recurring_issues WHERE org_id = $1 AND team_id = $2 ORDER BY created_at, id;

-- name: GetRecurringIssue :one
-- scope: resolved
SELECT * FROM recurring_issues WHERE org_id = $1 AND team_id = $2 AND id = $3;

-- name: GetRecurringIssueForUpdate :one
-- scope: resolved
-- The schedule under its row lock (a PATCH waits for a job run that holds it,
-- then reads what the run wrote; decisions-T103 #19).
SELECT * FROM recurring_issues WHERE org_id = $1 AND team_id = $2 AND id = $3 FOR UPDATE;

-- name: CountRecurringIssues :one
-- scope: resolved
SELECT count(*) FROM recurring_issues WHERE org_id = $1 AND team_id = $2;

-- name: InsertRecurringIssue :one
-- scope: resolved
INSERT INTO recurring_issues (
    org_id, team_id, creator_id, title, description, priority, estimate, assignee_id,
    due_in_days, frequency, interval_count, start_date, paused, paused_reason, next_run_at,
    run_minute, weekdays, wait_for_done
) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)
RETURNING *;

-- name: UpdateRecurringIssue :one
-- scope: resolved
UPDATE recurring_issues SET
    title = $4, description = $5, priority = $6, estimate = $7, assignee_id = $8,
    due_in_days = $9, frequency = $10, interval_count = $11, start_date = $12,
    paused = $13, paused_reason = $14, next_run_at = $15, fail_count = $16, last_error = $17,
    run_minute = $18, weekdays = $19, wait_for_done = $20, updated_at = now()
WHERE org_id = $1 AND team_id = $2 AND id = $3
RETURNING *;

-- name: DeleteRecurringIssue :execrows
-- scope: resolved
DELETE FROM recurring_issues WHERE org_id = $1 AND team_id = $2 AND id = $3;

-- name: ListDueRecurringIssues :many
-- scope: system
-- The job's start list: schedules due at or before now (oldest due first),
-- capped. The job locks and re-tests each row.
SELECT org_id, team_id, id FROM recurring_issues
WHERE NOT paused AND next_run_at <= sqlc.arg(now)::timestamptz
ORDER BY next_run_at, id
LIMIT sqlc.arg(max_rows)::int;

-- name: LockDueRecurringIssue :one
-- scope: system
-- One schedule under its row lock, only while it is still due and not paused
-- (a second instance or a run that finished first leaves no row).
SELECT * FROM recurring_issues
WHERE org_id = $1 AND id = $2 AND NOT paused AND next_run_at <= sqlc.arg(now)::timestamptz
FOR UPDATE SKIP LOCKED;

-- name: LockTeamRecurringIssues :many
-- scope: admin
-- A team delete locks the team's schedules BEFORE the rank lock, the job's
-- order (schedule row, then rank lock), so the two never deadlock (LAUN-418).
-- It waits for a running job; the job's SKIP LOCKED skips rows this holds.
SELECT id FROM recurring_issues WHERE org_id = $1 AND team_id = $2 ORDER BY id FOR UPDATE;

-- name: LockRecurringIssuesByLastIssue :many
-- scope: admin
-- An issue delete locks the schedules whose last_issue_id points at the issue
-- BEFORE the rank lock (the job's order: schedule row, then rank lock). The
-- ON DELETE SET NULL action would otherwise meet the schedule row after the
-- rank lock is held (LAUN-420).
SELECT id FROM recurring_issues WHERE org_id = $1 AND last_issue_id = $2 ORDER BY id FOR UPDATE;

-- name: AdvanceRecurringIssue :exec
-- scope: system
-- A good run: the next due time, and the failure count back to zero.
UPDATE recurring_issues SET next_run_at = $3, last_run_at = $4, fail_count = 0, last_error = NULL, updated_at = now()
WHERE org_id = $1 AND id = $2;

-- name: PauseRecurringIssue :exec
-- scope: system
UPDATE recurring_issues SET paused = true, paused_reason = $3, updated_at = now() WHERE org_id = $1 AND id = $2;

-- name: FailRecurringIssue :one
-- scope: system
-- A failed run (its own transaction, after the run rolled back): one more
-- failure, a fixed word, the next try pushed out (10 minutes, then x4 each
-- time, so a poison schedule never fills the front of the queue), and at the
-- limit a pause.
-- Returns whether this call paused it.
UPDATE recurring_issues SET
    fail_count = fail_count + 1, last_error = 'failed',
    next_run_at = sqlc.arg(now)::timestamptz + (interval '10 minutes' * power(4, LEAST(fail_count, 4))),
    paused = (fail_count + 1 >= sqlc.arg(max_fails)::int),
    paused_reason = CASE WHEN fail_count + 1 >= sqlc.arg(max_fails)::int THEN 'errors' ELSE NULL END,
    updated_at = now()
WHERE org_id = $1 AND id = $2 AND NOT paused
RETURNING paused;

-- name: GetRecurringMember :one
-- scope: system
-- The creator's standing for a run: the org role, the team access flag and
-- whether the user is an active human (the job re-checks all of it, T103 #16).
SELECT m.role, m.team_access, u.username, u.is_agent, (u.deactivated_at IS NOT NULL)::boolean AS deactivated
FROM org_members m JOIN users u ON u.id = m.user_id
WHERE m.org_id = $1 AND m.user_id = $2;

-- name: CountOrgRecurringIssues :one
-- scope: resolved
SELECT count(*) FROM recurring_issues WHERE org_id = $1;

-- name: ListRecurringIssueLabels :many
-- scope: resolved
-- The label ids of the schedules of one team.
SELECT rl.recurring_id, rl.label_id FROM recurring_issue_labels rl
JOIN recurring_issues r ON r.org_id = rl.org_id AND r.id = rl.recurring_id
WHERE r.org_id = $1 AND r.team_id = $2
ORDER BY rl.recurring_id, rl.created_at, rl.label_id;

-- name: ReplaceRecurringIssueLabels :exec
-- scope: resolved
-- Sets the labels of one schedule (an empty array clears them).
WITH del AS (
    DELETE FROM recurring_issue_labels WHERE org_id = $1 AND recurring_id = $2 AND NOT (label_id = ANY(sqlc.arg(label_ids)::uuid[]))
)
INSERT INTO recurring_issue_labels (org_id, recurring_id, label_id)
SELECT $1, $2, x FROM unnest(sqlc.arg(label_ids)::uuid[]) AS x
ON CONFLICT DO NOTHING;

-- name: ListRecurringLabelIDsSystem :many
-- scope: system
-- The labels of a schedule that still exist, are not archived and fit the team (the job).
SELECT l.id FROM recurring_issue_labels rl
JOIN labels l ON l.org_id = rl.org_id AND l.id = rl.label_id
WHERE rl.org_id = $1 AND rl.recurring_id = $2 AND l.archived_at IS NULL
  AND (l.team_id IS NULL OR l.team_id = $3)
ORDER BY rl.created_at, l.id;

-- name: GetRecurringLastIssueOpen :one
-- scope: system
-- Whether the last issue made is still open (not completed, not canceled).
SELECT (ws.type NOT IN ('completed', 'canceled'))::boolean AS open
FROM issues i JOIN workflow_states ws ON ws.org_id = i.org_id AND ws.id = i.state_id
WHERE i.org_id = $1 AND i.id = $2;

-- name: SetRecurringLastIssue :exec
-- scope: system
UPDATE recurring_issues SET last_issue_id = $3 WHERE org_id = $1 AND id = $2;

-- name: ListRecurringLastIssues :many
-- scope: resolved
-- The numbers of the last issues made by a team's schedules (identifier = team key + number).
SELECT id, number FROM issues WHERE org_id = $1 AND team_id = $2 AND id = ANY(sqlc.arg(ids)::uuid[]);

-- name: SkipRecurringIssue :exec
-- scope: system
-- A due time skipped by "wait until done": only the next due time moves; last_run_at stays.
UPDATE recurring_issues SET next_run_at = $3, updated_at = now() WHERE org_id = $1 AND id = $2;

-- name: LockOrgRecurring :exec
-- scope: resolved
-- Serialises the creates of one org for the 200-per-org cap (transaction-scoped advisory lock;
-- taken BEFORE the team lock).
SELECT pg_advisory_xact_lock(hashtextextended('recurring_issues:' || (sqlc.arg(org_id)::uuid)::text, 0));
