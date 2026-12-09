-- LAUN-281 (docs/internal/decisions-T94-triage-inbox.md): the triage snooze, a
-- member's private "hide this Triage issue for now". The issue is resolved
-- with the caller's team access before any of these run.

-- name: UpsertTriageSnooze :one
-- scope: own
-- A repeat replaces the row and restarts snoozed_at. snoozed_at is the database clock,
-- the one that stamps comments and activity rows, so "after snoozed_at" compares like with like.
INSERT INTO triage_snoozes (org_id, user_id, issue_id, snoozed_at, until, until_activity)
VALUES (@org_id, @user_id, @issue_id, now(), sqlc.narg(until), @until_activity)
ON CONFLICT (org_id, user_id, issue_id)
DO UPDATE SET snoozed_at = EXCLUDED.snoozed_at, until = EXCLUDED.until, until_activity = EXCLUDED.until_activity
RETURNING snoozed_at, until, until_activity;

-- name: DeleteTriageSnooze :exec
-- scope: own
-- The caller's own row only; none is no error.
DELETE FROM triage_snoozes WHERE org_id = @org_id AND user_id = @user_id AND issue_id = @issue_id;

-- name: DeleteIssueTriageSnoozes :exec
-- scope: resolved
-- Every member's rows of one issue the caller resolved: it left Triage by an action.
DELETE FROM triage_snoozes WHERE org_id = @org_id AND issue_id = @issue_id;

-- name: CountTriageSnoozes :one
-- scope: own
-- The rows one member holds in the org whose issue is in a Triage state now (the cap of 500;
-- an inert row of an issue that left Triage by other means does not count). A row for an issue
-- the member is replacing is not counted twice: the caller checks the row first.
SELECT count(*)::int FROM triage_snoozes sn
JOIN issues i ON i.org_id = sn.org_id AND i.id = sn.issue_id
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
WHERE sn.org_id = @org_id AND sn.user_id = @user_id AND s.type = 'triage';

-- name: HasTriageSnooze :one
-- scope: own
SELECT EXISTS (
    SELECT 1 FROM triage_snoozes WHERE org_id = @org_id AND user_id = @user_id AND issue_id = @issue_id
) AS found;

-- name: IssueIsMarkedDuplicate :one
-- scope: resolved
-- True when the issue (resolved by the caller) already has a duplicate_of edge
-- to another issue. Names nothing, so it cannot confirm a hidden issue.
SELECT EXISTS (
    SELECT 1 FROM issue_relations WHERE org_id = @org_id AND issue_id = @issue_id AND type = 'duplicate_of'
) AS found;

-- name: GetIssueTriageInfo :one
-- scope: resolved
-- The state kind and the archive mark of an issue the caller resolved.
SELECT s.type AS state_type, i.archived_at
FROM issues i
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
WHERE i.org_id = @org_id AND i.id = @issue_id;

-- LAUN-377 (docs/internal/decisions-T121-triage-follow-ups.md): carry-over, chain re-point, undo.

-- name: ListIssueDuplicateRelations :many
-- scope: team
-- The duplicate_of rows that name the issue as the original (resolved by the caller), with
-- whether the caller sees the duplicate's team. Used to re-point a chain (T121 #8).
SELECT r.*, (sqlc.arg(all_teams)::bool OR o.team_id = ANY(sqlc.arg(team_ids)::uuid[]))::bool AS visible
FROM issue_relations r
JOIN issues o ON o.org_id = r.org_id AND o.id = r.issue_id
WHERE r.org_id = @org_id AND r.related_issue_id = @issue_id AND r.type = 'duplicate_of'
ORDER BY r.created_at, r.id;

-- name: RepointRelation :exec
-- scope: resolved
-- A duplicate_of row now names another original. The row id stays.
UPDATE issue_relations SET related_issue_id = @related_issue_id WHERE org_id = @org_id AND id = @id;

-- name: ListIssueCommentsForCarry :many
-- scope: resolved
-- The comments of an issue the caller resolved, oldest first, for a copy (T121 #3).
SELECT id, parent_id, author_id, body, created_at, updated_at, edited_at
FROM comments WHERE org_id = @org_id AND issue_id = @issue_id
ORDER BY created_at, id
LIMIT 501;

-- name: InsertCarriedComment :one
-- scope: resolved
-- A copy keeps the author and the times of the original.
INSERT INTO comments (org_id, issue_id, parent_id, author_id, body, created_at, updated_at, edited_at)
VALUES (@org_id, @issue_id, sqlc.narg(parent_id), sqlc.narg(author_id), @body, @created_at, @updated_at, sqlc.narg(edited_at))
RETURNING id;

-- name: ListSubscribedUserIDs :many
-- scope: resolved
-- Members who follow the issue (state subscribed; a muted row is not a follower).
SELECT user_id FROM issue_subscriptions WHERE org_id = @org_id AND issue_id = @issue_id AND state = 'subscribed';

-- name: InsertCarriedSubscription :exec
-- scope: resolved
-- A person who already has a row on the original (muted too) keeps it.
INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason)
VALUES (@org_id, @issue_id, @user_id, 'subscribed', 'manual')
ON CONFLICT (org_id, issue_id, user_id) DO NOTHING;

-- name: LatestTriageActivity :one
-- scope: resolved
-- The newest triage row of an issue (the one an undo reads).
SELECT id, actor_id, "from" AS from_value, "to" AS to_value, created_at
FROM issue_activity WHERE org_id = @org_id AND issue_id = @issue_id AND kind = 'triage'
ORDER BY created_at DESC, id DESC LIMIT 1;

-- name: LatestStateChange :one
-- scope: resolved
SELECT to_state_id, created_at FROM issue_state_changes
WHERE org_id = @org_id AND issue_id = @issue_id
ORDER BY created_at DESC, id DESC LIMIT 1;
