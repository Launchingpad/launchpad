-- Notifications (LAUN-31, docs/internal/decisions-T13-notifications.md).
-- Basic reads and writes for the later tickets; no handler uses them yet.

-- name: GetNotificationUserSettings :one
-- scope: own
SELECT * FROM notification_user_settings WHERE org_id = $1 AND user_id = $2;

-- name: UpsertNotificationUserSettings :one
-- scope: own
INSERT INTO notification_user_settings (org_id, user_id, email_enabled, include_excerpt)
VALUES ($1, $2, $3, $4)
ON CONFLICT (org_id, user_id) DO UPDATE
SET email_enabled = EXCLUDED.email_enabled, include_excerpt = EXCLUDED.include_excerpt, updated_at = now()
RETURNING *;

-- name: ListNotificationSettings :many
-- scope: team
-- The caller's rows: the global ones and those of teams the caller sees
-- (T20 #64). A row of a hidden team stays stored and is not listed.
SELECT * FROM notification_settings WHERE org_id = $1 AND user_id = $2
  AND (team_id IS NULL OR (sqlc.arg(all_teams)::bool OR team_id = ANY(sqlc.arg(team_ids)::uuid[])))
ORDER BY event, team_id NULLS FIRST;

-- name: ListNotificationSettingsSystem :many
-- scope: system
-- The unscoped copy: the mail sender and the unsubscribe route resolve a
-- recipient's settings with no caller; their team comes from the issue.
SELECT * FROM notification_settings WHERE org_id = $1 AND user_id = $2 ORDER BY event, team_id NULLS FIRST;

-- name: UpsertGlobalNotificationSetting :one
-- scope: own
-- Overwrites both columns: callers read, merge and then write.
INSERT INTO notification_settings (org_id, user_id, event, email, inbox, push)
VALUES ($1, $2, $3, sqlc.narg('email'), sqlc.narg('inbox'), sqlc.narg('push'))
ON CONFLICT (org_id, user_id, event) WHERE team_id IS NULL DO UPDATE
SET email = EXCLUDED.email, inbox = EXCLUDED.inbox, push = EXCLUDED.push, updated_at = now()
RETURNING *;

-- name: UpsertTeamNotificationSetting :one
-- scope: resolved
-- Overwrites both columns: callers read, merge and then write.
INSERT INTO notification_settings (org_id, user_id, team_id, event, email, inbox, push)
VALUES ($1, $2, $3, $4, sqlc.narg('email'), sqlc.narg('inbox'), sqlc.narg('push'))
ON CONFLICT (org_id, user_id, team_id, event) WHERE team_id IS NOT NULL DO UPDATE
SET email = EXCLUDED.email, inbox = EXCLUDED.inbox, push = EXCLUDED.push, updated_at = now()
RETURNING *;

-- name: DeleteEmptyNotificationSettings :exec
-- scope: own
-- A row with both columns NULL is deleted on write (#3).
DELETE FROM notification_settings WHERE org_id = $1 AND user_id = $2 AND email IS NULL AND inbox IS NULL AND push IS NULL;

-- name: ListTeamFollows :many
-- scope: team
-- The follows of teams the caller sees (T20 #64).
SELECT team_id FROM team_follows WHERE org_id = $1 AND user_id = $2
  AND (sqlc.arg(all_teams)::bool OR team_id = ANY(sqlc.arg(team_ids)::uuid[]))
ORDER BY team_id;

-- name: ListTeamFollowers :many
-- scope: system
SELECT user_id FROM team_follows WHERE org_id = $1 AND team_id = $2;

-- name: InsertTeamFollow :exec
-- scope: resolved
INSERT INTO team_follows (org_id, user_id, team_id) VALUES ($1, $2, $3)
ON CONFLICT (org_id, user_id, team_id) DO NOTHING;

-- name: DeleteTeamFollow :exec
-- scope: resolved
DELETE FROM team_follows WHERE org_id = $1 AND user_id = $2 AND team_id = $3;

-- Project follows (LAUN-277, decisions-T73). A private per-user row; no event.

-- name: ListProjectFollows :many
-- scope: project
-- The caller's follows of the projects the caller sees (T20 #36): a hidden project is not listed.
SELECT f.project_id, p.name AS project_name, f.new_issues, f.closed_issues, f.description_changes, f.updates, f.created_at
FROM project_follows f
JOIN projects p ON p.org_id = f.org_id AND p.id = f.project_id
WHERE f.org_id = $1 AND f.user_id = $2 AND p.archived_at IS NULL
  AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = p.org_id AND pst.project_id = p.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
ORDER BY p.name, f.project_id;

-- name: ListProjectFollowers :many
-- scope: system
-- The consumer: every follow of one project, with its four choices.
SELECT user_id, new_issues, closed_issues, description_changes, updates
FROM project_follows WHERE org_id = $1 AND project_id = $2;

-- name: UpsertProjectFollow :one
-- scope: resolved
-- A new row takes the defaults for a choice not named; a repeat changes only the choices named.
INSERT INTO project_follows (org_id, user_id, project_id, new_issues, closed_issues, description_changes, updates)
VALUES ($1, $2, $3, COALESCE(sqlc.narg('new_issues')::bool, true), COALESCE(sqlc.narg('closed_issues')::bool, true),
        COALESCE(sqlc.narg('description_changes')::bool, false), COALESCE(sqlc.narg('updates')::bool, true))
ON CONFLICT (org_id, user_id, project_id) DO UPDATE SET
    new_issues = COALESCE(sqlc.narg('new_issues')::bool, project_follows.new_issues),
    closed_issues = COALESCE(sqlc.narg('closed_issues')::bool, project_follows.closed_issues),
    description_changes = COALESCE(sqlc.narg('description_changes')::bool, project_follows.description_changes),
    updates = COALESCE(sqlc.narg('updates')::bool, project_follows.updates),
    from_membership = false, -- the member's own choice now (LAUN-357): removing the membership keeps it
    updated_at = now()
RETURNING new_issues, closed_issues, description_changes, updates, created_at;

-- name: DeleteProjectFollow :exec
-- scope: resolved
DELETE FROM project_follows WHERE org_id = $1 AND user_id = $2 AND project_id = $3;

-- name: GetNotifyStateType :one
-- scope: system
-- The type of a workflow state named by an event (completed, canceled, ...).
SELECT type FROM workflow_states WHERE org_id = $1 AND id = $2;

-- name: ListNotifiedUsersForEvent :many
-- scope: system
-- Who already has a notification from this event: a person gets one notification per event.
SELECT recipient_id FROM notifications WHERE org_id = $1 AND event_seq = $2;

-- name: GetIssueSubscription :one
-- scope: resolved
SELECT * FROM issue_subscriptions WHERE org_id = $1 AND issue_id = $2 AND user_id = $3;

-- name: ListIssueSubscriptions :many
-- scope: system
SELECT * FROM issue_subscriptions WHERE org_id = $1 AND issue_id = $2;

-- name: UpsertIssueSubscription :one
-- scope: resolved
INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, issue_id, user_id) DO UPDATE
SET state = EXCLUDED.state, reason = EXCLUDED.reason, updated_at = now()
RETURNING *;

-- name: InsertMentionSubscription :exec
-- scope: system
-- A mention adds a subscribed row only when no row exists (#9).
INSERT INTO issue_subscriptions (org_id, issue_id, user_id, state, reason)
VALUES ($1, $2, $3, 'subscribed', 'mentioned')
ON CONFLICT (org_id, issue_id, user_id) DO NOTHING;

-- name: DeleteIssueSubscription :exec
-- scope: resolved
DELETE FROM issue_subscriptions WHERE org_id = $1 AND issue_id = $2 AND user_id = $3;

-- name: InsertNotification :one
-- scope: system
-- Exactly once per (recipient, dedupe key): a repeat returns no row.
INSERT INTO notifications (org_id, recipient_id, kind, issue_id, project_id, actor_id, data, dedupe_key, event_seq, inbox)
VALUES ($1, $2, $3, sqlc.narg('issue_id'), sqlc.narg('project_id'), sqlc.narg('actor_id'), $4, $5, sqlc.narg('event_seq'), $6)
ON CONFLICT (org_id, recipient_id, dedupe_key) DO NOTHING
RETURNING *;

-- name: InsertNotificationEmail :one
-- scope: system
INSERT INTO notification_emails (org_id, notification_id, recipient_id, issue_id, project_id)
VALUES ($1, $2, $3, sqlc.narg('issue_id'), sqlc.narg('project_id'))
ON CONFLICT (notification_id) DO NOTHING
RETURNING *;

-- name: ListClaimableNotificationEmails :many
-- scope: system
-- No org_id on purpose: the mail worker is install-wide.
SELECT * FROM notification_emails
WHERE state = 'pending' AND next_attempt_at <= now()
ORDER BY next_attempt_at
LIMIT sqlc.arg('max_rows')
FOR UPDATE SKIP LOCKED;

-- name: GetNotificationCursor :one
-- scope: system
SELECT * FROM notification_cursors WHERE org_id = $1;

-- name: InsertNotificationCursor :exec
-- scope: system
INSERT INTO notification_cursors (org_id, last_seq)
VALUES ($1, COALESCE((SELECT max(seq) FROM events WHERE org_id = $1), 0))
ON CONFLICT (org_id) DO NOTHING;

-- name: LockNotificationCursor :one
-- scope: system
SELECT * FROM notification_cursors WHERE org_id = $1 FOR UPDATE;

-- name: AdvanceNotificationCursor :exec
-- scope: system
UPDATE notification_cursors SET last_seq = $2, updated_at = now() WHERE org_id = $1;

-- name: InsertNotificationMailToken :exec
-- scope: system
INSERT INTO notification_mail_tokens (token_hash, org_id, user_id, targets, expires_at)
VALUES ($1, $2, $3, $4, $5);

-- name: GetNotificationMailToken :one
-- scope: system
-- No org_id on purpose (the token is the key). Callers MUST check org_id and user_id on the row.
SELECT * FROM notification_mail_tokens WHERE token_hash = $1;

-- name: MarkNotificationMailTokenUsed :execrows
-- scope: system
-- No org_id on purpose: the token hash is the key.
UPDATE notification_mail_tokens SET used_at = now() WHERE token_hash = $1 AND used_at IS NULL;

-- Retention (decisions-T13 #10). The cutoffs come from internal/notify
-- (retention.go); the job (RunRetention, LAUN-44) called each query in a loop.
-- Each query was one batched DELETE.

-- name: PruneNotifications :execrows
-- scope: system
-- No org_id on purpose: retention is install-wide.
-- Read or archived rows older than read_cutoff, every row older than all_cutoff.
-- Their outbox rows go by CASCADE. At most batch_size rows per statement (LAUN-44).
DELETE FROM notifications
WHERE id IN (
  SELECT n.id FROM notifications n
  WHERE n.created_at < sqlc.arg('read_cutoff') AND n.snoozed_until IS NULL
    AND (n.created_at < sqlc.arg('all_cutoff') OR n.read_at IS NOT NULL OR n.archived_at IS NOT NULL)
  ORDER BY n.created_at
  LIMIT sqlc.arg('batch_size')
);

-- name: PruneNotificationEmails :execrows
-- scope: system
-- No org_id on purpose: retention is install-wide.
-- Sent and skipped rows older than sent_cutoff; dead rows older than dead_cutoff.
-- At most batch_size rows per statement.
DELETE FROM notification_emails
WHERE id IN (
  SELECT e.id FROM notification_emails e
  WHERE (e.state IN ('sent', 'skipped') AND e.created_at < sqlc.arg('sent_cutoff'))
     OR (e.state = 'dead' AND e.created_at < sqlc.arg('dead_cutoff'))
  ORDER BY e.created_at
  LIMIT sqlc.arg('batch_size')
);

-- name: PruneNotificationMailTokens :execrows
-- scope: system
-- No org_id on purpose: retention is install-wide. At most batch_size rows.
DELETE FROM notification_mail_tokens
WHERE token_hash IN (
  SELECT t.token_hash FROM notification_mail_tokens t
  WHERE t.expires_at < sqlc.arg('cutoff')
  ORDER BY t.expires_at
  LIMIT sqlc.arg('batch_size')
);

-- LAUN-32: the preference and subscription API.

-- name: GetIssueSubscriptionFacts :one
-- scope: resolved
-- Why the caller is an implicit subscriber of the issue (#9): creator,
-- assignee, or a commenter. One row, or no row when the issue is not in the org.
SELECT i.creator_id, i.assignee_id,
       EXISTS (SELECT 1 FROM comments c
               WHERE c.org_id = i.org_id AND c.issue_id = i.id AND c.author_id = sqlc.arg('user_id')) AS commenter
FROM issues i WHERE i.org_id = $1 AND i.id = $2;

-- LAUN-33: the consumer (decisions-T13 #15 to #17).

-- name: ListOrgIDs :many
-- scope: none
SELECT id FROM orgs ORDER BY id;

-- name: TryLockNotifyOrg :one
-- scope: none
-- A transaction-level try lock per org: a second instance gets false and skips the org.
SELECT pg_try_advisory_xact_lock(hashtextextended('devops:notify:' || sqlc.arg('org_id')::text, 0)) AS locked;

-- name: GetNotifyIssue :one
-- scope: system
-- The issue as the consumer needs it. No row: the issue is gone (a poison event).
SELECT i.id, i.team_id, i.creator_id, i.assignee_id, i.description, i.project_id,
       i.archived_at AS issue_archived_at, t.archived_at AS team_archived_at
FROM issues i
JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
WHERE i.org_id = $1 AND i.id = $2;

-- name: ListIssueCommenterIDs :many
-- scope: system
-- Commenters as of the event: a comment written after it does not make its
-- author a recipient of it, so a replay decides as the first pass did.
SELECT DISTINCT author_id::uuid AS user_id FROM comments
WHERE org_id = $1 AND issue_id = $2 AND author_id IS NOT NULL AND created_at <= sqlc.arg('as_of');

-- name: ListNotifyEligibleUsers :many
-- scope: system
-- Active, non-agent, current members among user_ids (decisions-T13 #14) who
-- see the team (T20 #61): an org admin, an 'all' member, or a team_members
-- row for it. Any other team_access value fails closed.
SELECT u.id FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = ANY(sqlc.arg('user_ids')::uuid[])
  AND u.deactivated_at IS NULL AND NOT u.is_agent
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR EXISTS (SELECT 1 FROM team_members tm
                  WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id AND tm.team_id = sqlc.arg('team_id')::uuid));

-- name: ListNotifyEligibleProjectUsers :many
-- scope: system
-- As ListNotifyEligibleUsers, for a project (T20 #36, #61): a project with no
-- team is org-level; else the user sees one of its teams.
SELECT u.id FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = ANY(sqlc.arg('user_ids')::uuid[])
  AND u.deactivated_at IS NULL AND NOT u.is_agent
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR NOT EXISTS (SELECT 1 FROM project_teams pt
                      WHERE pt.org_id = m.org_id AND pt.project_id = sqlc.arg('project_id')::uuid)
       OR EXISTS (SELECT 1 FROM project_teams pt
                  JOIN team_members tm ON tm.org_id = pt.org_id AND tm.team_id = pt.team_id
                  WHERE pt.org_id = m.org_id AND pt.project_id = sqlc.arg('project_id')::uuid
                    AND tm.user_id = m.user_id));

-- name: ListActiveHumanMembers :many
-- scope: system
-- Active, non-agent, current members among user_ids, whatever their team
-- access. Only the chat services read it (T20: a shared channel is not a
-- person, so its rules do not depend on one member's access).
SELECT u.id FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = ANY(sqlc.arg('user_ids')::uuid[])
  AND u.deactivated_at IS NULL AND NOT u.is_agent;

-- name: ListMentionableUsers :many
-- scope: system
-- The usernames of a text that name an active, non-agent member of THIS org
-- (#17). sees_team: the member sees the team (T20 #45, #61, the rule of
-- ListNotifyEligibleUsers). Only a member who sees it is notified or
-- subscribed; the chat services read every row (a shared channel).
SELECT u.id, u.username,
       (m.role = 'admin' OR m.team_access = 'all'
        OR EXISTS (SELECT 1 FROM team_members tm
                   WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id AND tm.team_id = sqlc.arg('team_id')::uuid))::bool AS sees_team
FROM users u
JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.username = ANY(sqlc.arg('usernames')::text[])
  AND u.deactivated_at IS NULL AND NOT u.is_agent;

-- name: ListNotificationSettingsForUsers :many
-- scope: system
SELECT * FROM notification_settings
WHERE org_id = $1 AND user_id = ANY(sqlc.arg('user_ids')::uuid[]);

-- name: ListNotificationUserSettingsForUsers :many
-- scope: system
SELECT * FROM notification_user_settings
WHERE org_id = $1 AND user_id = ANY(sqlc.arg('user_ids')::uuid[]);

-- name: GetNotificationEventSeqByKey :one
-- scope: system
-- The event that made a notification (NULL event_seq: none). No row: not made yet.
SELECT event_seq FROM notifications WHERE org_id = $1 AND recipient_id = $2 AND dedupe_key = $3;

-- LAUN-34: the outbox sender and the unsubscribe route (decisions-T13 #19 to #25).
-- The sender is install-wide, so the claim and expiry queries carry no org_id
-- on purpose; every query that touches one row's data does.

-- name: TryLockNotifySender :one
-- scope: none
-- A SESSION-level try lock, held by one connection for the whole pass, so two
-- senders never send the same row.
SELECT pg_try_advisory_lock(hashtextextended('devops:notify-send', 0)) AS locked;

-- name: UnlockNotifySender :one
-- scope: none
SELECT pg_advisory_unlock(hashtextextended('devops:notify-send', 0)) AS unlocked;

-- name: RecoverStuckNotificationEmails :execrows
-- scope: system
-- A row stuck in sending (a crash): the claim time is next_attempt_at.
UPDATE notification_emails SET state = 'pending'
WHERE state = 'sending' AND next_attempt_at <= sqlc.arg('cutoff');

-- name: ExpireNotificationEmails :execrows
-- scope: system
-- Every row expires 24 hours after creation (#20). next_attempt_at holds the
-- time of the decision for a skipped row.
-- LAUN-295 (T97 #11): a held row counts from the later of its creation and its hold end.
UPDATE notification_emails SET state = 'skipped', skip_reason = 'expired', next_attempt_at = sqlc.arg('now')
WHERE state = 'pending' AND GREATEST(created_at, COALESCE(hold_until, created_at)) <= sqlc.arg('cutoff');

-- name: ListDueNotificationEmails :many
-- scope: system
SELECT e.id, e.org_id, e.notification_id, e.recipient_id, e.issue_id, e.project_id, e.attempts, e.batch_id, e.created_at, e.hold_until,
       n.kind, n.actor_id, n.data
FROM notification_emails e
JOIN notifications n ON n.org_id = e.org_id AND n.id = e.notification_id
WHERE e.state = 'pending' AND e.next_attempt_at <= sqlc.arg('now')
ORDER BY e.org_id, e.recipient_id, e.issue_id NULLS LAST, e.project_id NULLS LAST, e.created_at, e.id
LIMIT sqlc.arg('max_rows')
FOR UPDATE OF e SKIP LOCKED;

-- name: ClaimNotificationEmails :execrows
-- scope: system
UPDATE notification_emails SET state = 'sending', next_attempt_at = sqlc.arg('now'), batch_id = sqlc.arg('batch_id')
WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]) AND state = 'pending';

-- name: ReleaseNotificationEmails :execrows
-- scope: system
-- Mail was turned off while the row was claimed: back to pending, no attempt counted.
UPDATE notification_emails SET state = 'pending', next_attempt_at = sqlc.arg('now')
WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]) AND state = 'sending';

-- name: SkipNotificationEmails :execrows
-- scope: system
UPDATE notification_emails SET state = 'skipped', skip_reason = sqlc.arg('reason'), next_attempt_at = sqlc.arg('now')
WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]) AND state = 'sending';

-- name: MarkNotificationEmailsSent :execrows
-- scope: system
UPDATE notification_emails SET state = 'sent', sent_at = sqlc.arg('now'), batch_id = sqlc.arg('batch_id'), last_error = NULL
WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]) AND state = 'sending';

-- name: FailNotificationEmail :execrows
-- scope: system
UPDATE notification_emails
SET attempts = sqlc.arg('attempts'), state = sqlc.arg('state'), next_attempt_at = sqlc.arg('next_attempt_at'), last_error = sqlc.arg('last_error')
WHERE org_id = $1 AND id = $2 AND state = 'sending';

-- name: CountRecentMailBatches :one
-- scope: system
-- The rate cap counts MAILS: distinct batch_id of the recipient's sent rows (#23).
SELECT count(DISTINCT batch_id) FROM notification_emails
WHERE org_id = $1 AND recipient_id = $2 AND state = 'sent' AND sent_at > sqlc.arg('since');

-- name: CountUnreportedRateCapped :one
-- scope: system
-- Updates the rate cap kept out since the recipient's last mail (#23).
SELECT count(*) FROM notification_emails e
WHERE e.org_id = $1 AND e.recipient_id = $2 AND e.state = 'skipped' AND e.skip_reason = 'rate_cap'
  AND e.next_attempt_at >= COALESCE(
      (SELECT max(s.sent_at) FROM notification_emails s
       WHERE s.org_id = $1 AND s.recipient_id = $2 AND s.state = 'sent'),
      'epoch'::timestamptz);

-- name: CountDeadNotificationEmails :one
-- scope: system
SELECT count(*) FROM notification_emails WHERE state = 'dead';

-- name: GetMailRecipient :one
-- scope: system
-- Active, address, proof and role of the recipient; no row: not a member any more.
SELECT u.email, u.is_agent, u.deactivated_at, u.email_unproven
FROM users u JOIN org_members m ON m.user_id = u.id
WHERE m.org_id = $1 AND u.id = $2;

-- name: GetMailIssue :one
-- scope: system
SELECT i.id, i.title, i.number, i.description, i.team_id, t.key AS team_key, s.name AS state_name, o.slug AS org_slug,
       i.archived_at AS issue_archived_at, t.archived_at AS team_archived_at
FROM issues i
JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
JOIN workflow_states s ON s.org_id = i.org_id AND s.id = i.state_id
JOIN orgs o ON o.id = i.org_id
WHERE i.org_id = $1 AND i.id = $2;

-- name: MailRecipientSeesTeam :one
-- scope: system
-- The mail sender's re-check at send time (T20 #63): the recipient still sees
-- the team (the rule of ListNotifyEligibleUsers). false: no membership row.
SELECT EXISTS (SELECT 1 FROM org_members m
               WHERE m.org_id = $1 AND m.user_id = sqlc.arg('user_id')::uuid
                 AND (m.role = 'admin' OR m.team_access = 'all'
                      OR EXISTS (SELECT 1 FROM team_members tm
                                 WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id
                                   AND tm.team_id = sqlc.arg('team_id')::uuid)))::bool AS sees;

-- name: MailRecipientSeesProject :one
-- scope: system
-- The same re-check for a project reminder (T20 #36, #63).
SELECT EXISTS (SELECT 1 FROM org_members m
               WHERE m.org_id = $1 AND m.user_id = sqlc.arg('user_id')::uuid
                 AND (m.role = 'admin' OR m.team_access = 'all'
                      OR NOT EXISTS (SELECT 1 FROM project_teams pt
                                     WHERE pt.org_id = m.org_id AND pt.project_id = sqlc.arg('project_id')::uuid)
                      OR EXISTS (SELECT 1 FROM project_teams pt
                                 JOIN team_members tm ON tm.org_id = pt.org_id AND tm.team_id = pt.team_id
                                 WHERE pt.org_id = m.org_id AND pt.project_id = sqlc.arg('project_id')::uuid
                                   AND tm.user_id = m.user_id)))::bool AS sees;

-- name: GetMailProject :one
-- scope: system
SELECT p.id, p.name, p.archived_at AS project_archived_at, o.slug AS org_slug
FROM projects p JOIN orgs o ON o.id = p.org_id
WHERE p.org_id = $1 AND p.id = $2;

-- name: ListStateNamesByIDs :many
-- scope: system
SELECT id, name FROM workflow_states WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]);

-- name: ListUserNamesByIDs :many
-- scope: none
-- Actor names. The ids come from notification rows of one org. The username too (LAUN-375): a mail names the
-- actor as the recipient's names setting says.
SELECT id, name, username FROM users WHERE id = ANY(sqlc.arg('ids')::uuid[]);

-- Inbox API (LAUN-35, decisions-T13 #27-#31). Every query takes the caller's
-- org and user and only reads rows with inbox = true: an email-only row is
-- never returned.

-- name: ListInbox :many
-- scope: team
-- Newest first by (created_at, id); the keyset is the pair. Never ORDER BY id
-- alone (uuidv7 is not monotonic within a millisecond).
SELECT n.id, n.kind, n.created_at, n.read_at, n.archived_at, n.snoozed_until, n.data,
       i.id AS issue_id, COALESCE(t.key || '-' || i.number, '')::text AS identifier, i.title AS issue_title,
       t.key AS team_key, st.name AS state_name,
       pr.id AS project_id, pr.name AS project_name,
       dc.id AS document_id, dc.title AS document_title,
       a.id AS actor_id, a.username AS actor_username, a.name AS actor_name,
       fs.name AS from_state_name, ts.name AS to_state_name,
       i.priority AS issue_priority,
       asg.id AS assignee_id, asg.username AS assignee_username, asg.name AS assignee_name
FROM notifications n
LEFT JOIN issues i ON i.org_id = n.org_id AND i.id = n.issue_id
LEFT JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
LEFT JOIN workflow_states st ON st.org_id = i.org_id AND st.id = i.state_id
LEFT JOIN projects pr ON pr.org_id = n.org_id AND pr.id = n.project_id
LEFT JOIN documents dc ON dc.org_id = n.org_id AND dc.id = n.document_id
LEFT JOIN users a ON a.id = n.actor_id
LEFT JOIN users asg ON asg.id = i.assignee_id
LEFT JOIN workflow_states fs ON fs.org_id = n.org_id AND fs.id = NULLIF(n.data ->> 'fromStateId', '')::uuid
LEFT JOIN workflow_states ts ON ts.org_id = n.org_id AND ts.id = NULLIF(n.data ->> 'toStateId', '')::uuid
WHERE n.org_id = sqlc.arg(org_id) AND n.recipient_id = sqlc.arg(user_id) AND n.inbox
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))))
  AND ((sqlc.arg(archived)::bool AND n.archived_at IS NOT NULL)
       OR (NOT sqlc.arg(archived)::bool AND n.archived_at IS NULL
           AND ((sqlc.arg(snoozed)::bool AND n.snoozed_until IS NOT NULL) OR (NOT sqlc.arg(snoozed)::bool AND n.snoozed_until IS NULL))))
  AND (NOT sqlc.arg(unread_only)::bool OR n.read_at IS NULL)
  AND (cardinality(sqlc.arg(kinds)::text[]) = 0 OR n.kind = ANY(sqlc.arg(kinds)::text[]))
  -- LAUN-362: search. Every word (already LIKE-escaped by the caller) must be found in one of: the issue title,
  -- identifier, team key, state name, priority word, assignee, the project name, the kind, the actor.
  AND NOT EXISTS (
    SELECT 1 FROM unnest(sqlc.arg(words)::text[]) AS w(word)
    WHERE NOT (
      concat_ws(E'\n', i.title, t.key || '-' || i.number, t.key, st.name,
                CASE i.priority WHEN 1 THEN 'urgent' WHEN 2 THEN 'high' WHEN 3 THEN 'medium' WHEN 4 THEN 'low' END,
                asg.username, asg.name, pr.name, n.kind, replace(n.kind, '_', ' '), a.username, a.name)
      ILIKE '%' || w.word || '%' ESCAPE '\')
  )
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL
       OR (n.created_at, n.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY n.created_at DESC, n.id DESC
LIMIT sqlc.arg(row_limit);

-- name: GetInboxItem :one
-- scope: team
SELECT n.id, n.kind, n.created_at, n.read_at, n.archived_at, n.snoozed_until, n.data,
       i.id AS issue_id, COALESCE(t.key || '-' || i.number, '')::text AS identifier, i.title AS issue_title,
       t.key AS team_key, st.name AS state_name,
       pr.id AS project_id, pr.name AS project_name,
       dc.id AS document_id, dc.title AS document_title,
       a.id AS actor_id, a.username AS actor_username, a.name AS actor_name,
       fs.name AS from_state_name, ts.name AS to_state_name,
       i.priority AS issue_priority,
       asg.id AS assignee_id, asg.username AS assignee_username, asg.name AS assignee_name
FROM notifications n
LEFT JOIN issues i ON i.org_id = n.org_id AND i.id = n.issue_id
LEFT JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
LEFT JOIN workflow_states st ON st.org_id = i.org_id AND st.id = i.state_id
LEFT JOIN projects pr ON pr.org_id = n.org_id AND pr.id = n.project_id
LEFT JOIN documents dc ON dc.org_id = n.org_id AND dc.id = n.document_id
LEFT JOIN users a ON a.id = n.actor_id
LEFT JOIN users asg ON asg.id = i.assignee_id
LEFT JOIN workflow_states fs ON fs.org_id = n.org_id AND fs.id = NULLIF(n.data ->> 'fromStateId', '')::uuid
LEFT JOIN workflow_states ts ON ts.org_id = n.org_id AND ts.id = NULLIF(n.data ->> 'toStateId', '')::uuid
WHERE n.org_id = $1 AND n.recipient_id = $2 AND n.id = $3 AND n.inbox
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))));

-- name: CountUnreadInbox :one
-- scope: team
-- Counts only rows the caller can see (T20 #62), so the bell matches the list.
SELECT count(*) FROM notifications n
WHERE n.org_id = $1 AND n.recipient_id = $2 AND n.inbox AND n.read_at IS NULL AND n.archived_at IS NULL AND n.snoozed_until IS NULL
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))));

-- name: SetInboxItemState :one
-- scope: team
-- Sets a state, never toggles: read = true keeps the first read_at, false
-- clears it; archived works the same way. A flag that is not named is left
-- alone. Returns the id, or no row when the caller has no such inbox row.
UPDATE notifications n SET
  read_at = CASE WHEN sqlc.arg(set_read)::bool
                 THEN (CASE WHEN sqlc.arg(read)::bool THEN COALESCE(read_at, now()) ELSE NULL END)
                 ELSE read_at END,
  archived_at = CASE WHEN sqlc.arg(set_archived)::bool
                     THEN (CASE WHEN sqlc.arg(archived)::bool THEN COALESCE(archived_at, now()) ELSE NULL END)
                     ELSE archived_at END,
  snoozed_until = CASE WHEN sqlc.arg(set_archived)::bool AND sqlc.arg(archived)::bool THEN NULL ELSE snoozed_until END
WHERE n.org_id = sqlc.arg(org_id) AND n.recipient_id = sqlc.arg(user_id) AND n.id = sqlc.arg(id) AND n.inbox
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))))
RETURNING n.id;

-- name: MarkInboxReadBefore :execrows
-- scope: team
-- Only unread, unarchived rows made at or before the cut-off: a retry marks
-- the same rows and never one that arrived later.
UPDATE notifications n SET read_at = now()
WHERE n.org_id = $1 AND n.recipient_id = $2 AND n.inbox AND n.read_at IS NULL AND n.archived_at IS NULL AND n.snoozed_until IS NULL
  AND n.created_at <= $3
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))));

-- name: ListInboxStreamRows :many
-- scope: team
-- The live stream: new rows after the connection's cursor, in inbox_seq order.
SELECT n.id, n.kind, n.inbox_seq::bigint AS inbox_seq FROM notifications n
WHERE n.org_id = $1 AND n.recipient_id = $2 AND n.inbox AND n.archived_at IS NULL AND n.snoozed_until IS NULL AND n.inbox_seq > sqlc.arg(after_seq)::bigint
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))))
ORDER BY n.inbox_seq
LIMIT sqlc.arg(row_limit);

-- name: MaxInboxSeq :one
-- scope: own
SELECT COALESCE(max(inbox_seq), 0)::bigint FROM notifications WHERE org_id = $1 AND recipient_id = $2;

-- name: GetNotifyProject :one
-- scope: system
SELECT id, name, archived_at FROM projects WHERE org_id = $1 AND id = $2;

-- T20 #50 (LAUN-223): the cleanup of a member's own notification rows for the
-- teams they lose. The access setter (ticket 9, admin scope) calls them in its
-- transaction through tracker.RemoveLostTeamNotifyRows. Hard deletes; no event
-- (per-user private rows). Inbox rows are kept and hidden at read time (#51).

-- name: DeleteMemberSubscriptionsInTeams :execrows
-- scope: admin
DELETE FROM issue_subscriptions s
USING issues i
WHERE s.org_id = $1 AND s.user_id = sqlc.arg('user_id')::uuid
  AND i.org_id = s.org_id AND i.id = s.issue_id AND i.team_id = ANY(sqlc.arg('lost_team_ids')::uuid[]);

-- name: DeleteMemberTeamFollowsInTeams :execrows
-- scope: admin
DELETE FROM team_follows
WHERE org_id = $1 AND user_id = sqlc.arg('user_id')::uuid AND team_id = ANY(sqlc.arg('lost_team_ids')::uuid[]);

-- name: DeleteMemberTeamSettingsInTeams :execrows
-- scope: admin
DELETE FROM notification_settings
WHERE org_id = $1 AND user_id = sqlc.arg('user_id')::uuid AND team_id = ANY(sqlc.arg('lost_team_ids')::uuid[]);

-- LAUN-295 (T97): email digest and quiet hours.

-- name: UpsertNotificationSchedule :one
-- scope: own
-- The delivery mode, digest hour, time zone and quiet window of one person and
-- org. The other columns of the row keep their value (a new row takes the defaults).
INSERT INTO notification_user_settings (org_id, user_id, delivery, digest_hour, time_zone, quiet_start, quiet_end, quiet_days, quiet2_start, quiet2_end, quiet2_days)
VALUES ($1, $2, sqlc.arg('delivery'), sqlc.narg('digest_hour'), sqlc.narg('time_zone'), sqlc.narg('quiet_start'), sqlc.narg('quiet_end'), sqlc.arg('quiet_days'),
        sqlc.narg('quiet2_start'), sqlc.narg('quiet2_end'), sqlc.arg('quiet2_days'))
ON CONFLICT (org_id, user_id) DO UPDATE
SET delivery = EXCLUDED.delivery, digest_hour = EXCLUDED.digest_hour, time_zone = EXCLUDED.time_zone,
    quiet_start = EXCLUDED.quiet_start, quiet_end = EXCLUDED.quiet_end, quiet_days = EXCLUDED.quiet_days,
    quiet2_start = EXCLUDED.quiet2_start, quiet2_end = EXCLUDED.quiet2_end, quiet2_days = EXCLUDED.quiet2_days,
    updated_at = now()
RETURNING *;

-- name: HoldNotificationEmails :execrows
-- scope: system
-- Held rows: not read again before the hold ends (next_attempt_at), and the
-- expiry counts from it (hold_until).
-- Guarded by the hold the caller read (old_hold, NULL for none): a row whose
-- hold changed since (a settings change released it) is left alone.
UPDATE notification_emails SET next_attempt_at = sqlc.arg('until'), hold_until = sqlc.arg('until')
WHERE org_id = $1 AND id = ANY(sqlc.arg('ids')::uuid[]) AND state = 'pending'
  AND hold_until IS NOT DISTINCT FROM sqlc.narg('old_hold')::timestamptz;

-- name: ReleaseHeldNotificationEmails :execrows
-- scope: own
-- A change of the person's delivery or quiet setting: their held rows are due
-- again. hold_until STAYS: it marks the row as held, so in immediate mode the
-- released rows go out as one digest, not one mail per issue (T97 #6, #10).
UPDATE notification_emails SET next_attempt_at = sqlc.arg('now')
WHERE org_id = $1 AND recipient_id = $2 AND state = 'pending' AND hold_until IS NOT NULL AND attempts = 0
  AND next_attempt_at > sqlc.arg('now');

-- name: ListMailRowStates :many
-- scope: system
-- The inbox state of the notification behind each outbox row (an email-only
-- row has inbox = false and is never "read").
SELECT e.id, n.inbox, n.read_at, n.archived_at, n.snoozed_until
FROM notification_emails e
JOIN notifications n ON n.org_id = e.org_id AND n.id = e.notification_id
WHERE e.org_id = $1 AND e.id = ANY(sqlc.arg('ids')::uuid[]);
-- Snooze, reminders and delete-read (LAUN-293, decisions-T86). Per-user private
-- rows: no event.

-- name: SnoozeInboxItem :one
-- scope: team
-- Sets or clears snoozed_until on one live inbox row of the caller. Returns the
-- id, or no row when the caller has no such row (or it is archived: an
-- archived row is not snoozed).
UPDATE notifications n SET snoozed_until = sqlc.narg(snoozed_until)::timestamptz
WHERE n.org_id = sqlc.arg(org_id) AND n.recipient_id = sqlc.arg(user_id) AND n.id = sqlc.arg(id) AND n.inbox
  AND (n.archived_at IS NULL OR sqlc.narg(snoozed_until)::timestamptz IS NULL)
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))))
RETURNING n.id;

-- name: DeleteReadInbox :execrows
-- scope: team
-- Bulk delete of the caller's READ inbox rows (archived or not) made at or
-- before the cut-off. Snoozed rows stay. A hard delete: the outbox rows go by
-- CASCADE.
DELETE FROM notifications n
WHERE n.org_id = $1 AND n.recipient_id = $2 AND n.inbox AND n.read_at IS NOT NULL AND n.snoozed_until IS NULL
  AND n.created_at <= $3
  AND (n.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = n.org_id AND si.id = n.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (n.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = n.org_id AND sp.id = n.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (n.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = n.org_id AND sd.id = n.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))));

-- name: ReturnDueSnoozes :many
-- scope: system
-- The job (install-wide): a due snoozed row that is not archived comes back
-- as news: unread, at the top (created_at = now), with a new inbox_seq so the
-- stream sends it. Returns the org of each row (to wake the streams).
UPDATE notifications SET snoozed_until = NULL, read_at = NULL, created_at = sqlc.arg(now)::timestamptz, inbox_seq = DEFAULT
WHERE snoozed_until IS NOT NULL AND snoozed_until <= sqlc.arg(now)::timestamptz AND archived_at IS NULL
RETURNING org_id;

-- name: ClearDueArchivedSnoozes :execrows
-- scope: system
-- A due snooze on an archived row only loses the snooze (a guard: archive
-- clears it already).
UPDATE notifications SET snoozed_until = NULL
WHERE snoozed_until IS NOT NULL AND snoozed_until <= sqlc.arg(now)::timestamptz AND archived_at IS NOT NULL;

-- name: UpsertIssueReminder :one
-- scope: resolved
-- The handler resolved the item with the caller's access. One reminder per
-- member and item: a second call changes remind_at.
INSERT INTO reminders (org_id, user_id, issue_id, remind_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (org_id, user_id, issue_id) WHERE issue_id IS NOT NULL
  DO UPDATE SET remind_at = EXCLUDED.remind_at, updated_at = now()
RETURNING *;

-- name: UpsertProjectReminder :one
-- scope: resolved
INSERT INTO reminders (org_id, user_id, project_id, remind_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (org_id, user_id, project_id) WHERE project_id IS NOT NULL
  DO UPDATE SET remind_at = EXCLUDED.remind_at, updated_at = now()
RETURNING *;

-- name: UpsertDocumentReminder :one
-- scope: resolved
INSERT INTO reminders (org_id, user_id, document_id, remind_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (org_id, user_id, document_id) WHERE document_id IS NOT NULL
  DO UPDATE SET remind_at = EXCLUDED.remind_at, updated_at = now()
RETURNING *;

-- name: CountMemberReminders :one
-- scope: own
SELECT count(*) FROM reminders WHERE org_id = $1 AND user_id = $2;

-- name: DeleteReminder :execrows
-- scope: own
DELETE FROM reminders WHERE org_id = $1 AND user_id = $2 AND id = $3;

-- name: ListMemberReminders :many
-- scope: team
-- The caller's pending reminders for items the caller can see, soonest first.
SELECT r.id, r.issue_id, r.project_id, r.document_id, r.remind_at, r.created_at
FROM reminders r
WHERE r.org_id = $1 AND r.user_id = $2
  AND (r.issue_id IS NULL OR EXISTS (SELECT 1 FROM issues si WHERE si.org_id = r.org_id AND si.id = r.issue_id
        AND (sqlc.arg(all_teams)::bool OR si.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
  AND (r.project_id IS NULL OR EXISTS (SELECT 1 FROM projects sp WHERE sp.org_id = r.org_id AND sp.id = r.project_id
        AND (sqlc.arg(all_teams)::bool
    OR NOT EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id)
    OR EXISTS (SELECT 1 FROM project_teams pst WHERE pst.org_id = sp.org_id AND pst.project_id = sp.id
               AND pst.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
  AND (r.document_id IS NULL OR EXISTS (SELECT 1 FROM documents sd WHERE sd.org_id = r.org_id AND sd.id = r.document_id
        AND ((sd.project_id IS NULL AND sd.team_id IS NULL AND sd.issue_id IS NULL AND sd.cycle_id IS NULL AND sd.initiative_id IS NULL)
          OR (sd.project_id IS NOT NULL AND EXISTS (SELECT 1 FROM projects sdp WHERE sdp.org_id = sd.org_id AND sdp.id = sd.project_id
            AND (sqlc.arg(all_teams)::bool
              OR NOT EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id)
              OR EXISTS (SELECT 1 FROM project_teams dpt WHERE dpt.org_id = sdp.org_id AND dpt.project_id = sdp.id
                         AND dpt.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))
          OR (sd.team_id IS NOT NULL AND (sqlc.arg(all_teams)::bool OR sd.team_id = ANY(sqlc.arg(team_ids)::uuid[])))
          OR (sd.issue_id IS NOT NULL AND EXISTS (SELECT 1 FROM issues sdi WHERE sdi.org_id = sd.org_id AND sdi.id = sd.issue_id
            AND (sqlc.arg(all_teams)::bool OR sdi.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.cycle_id IS NOT NULL AND EXISTS (SELECT 1 FROM cycles sdc WHERE sdc.org_id = sd.org_id AND sdc.id = sd.cycle_id
            AND (sqlc.arg(all_teams)::bool OR sdc.team_id = ANY(sqlc.arg(team_ids)::uuid[]))))
          OR (sd.initiative_id IS NOT NULL AND EXISTS (SELECT 1 FROM initiatives sdn WHERE sdn.org_id = sd.org_id AND sdn.id = sd.initiative_id
            AND (sdn.team_id IS NULL OR sqlc.arg(all_teams)::bool OR sdn.team_id = ANY(sqlc.arg(team_ids)::uuid[])))))))
ORDER BY r.remind_at, r.id;

-- name: ClaimDueReminder :one
-- scope: system
-- The job: one due reminder, locked for this transaction; another instance
-- skips it. Install-wide, no org_id on purpose. skip holds the ids that failed
-- earlier in this run; a reminder with 5 failed attempts is parked (T86 #11).
SELECT * FROM reminders
WHERE remind_at <= sqlc.arg(now)::timestamptz AND attempts < 5
  AND id <> ALL(sqlc.arg(skip)::uuid[])
ORDER BY remind_at, id
LIMIT 1
FOR UPDATE SKIP LOCKED;

-- name: BumpReminderAttempts :exec
-- scope: system
UPDATE reminders SET attempts = attempts + 1 WHERE id = $1;

-- name: DeleteReminderByID :exec
-- scope: system
DELETE FROM reminders WHERE org_id = $1 AND id = $2;

-- name: InsertReminderNotification :one
-- scope: system
-- One reminder row, once per reminder (the dedupe key). created_at is the
-- job's clock, so the row is at the top of the inbox.
INSERT INTO notifications (org_id, recipient_id, kind, issue_id, project_id, document_id, data, dedupe_key, inbox, created_at)
VALUES ($1, $2, 'reminder', sqlc.narg(issue_id), sqlc.narg(project_id), sqlc.narg(document_id), $3, $4, true, sqlc.arg(created_at)::timestamptz)
ON CONFLICT (org_id, recipient_id, dedupe_key) DO NOTHING
RETURNING id;

-- Document subscriptions (LAUN-395, decisions-T134): the subscribe bell on a
-- document. A member's own private row; no event.

-- name: GetDocumentSubscription :one
-- scope: resolved
SELECT created_at FROM document_subscriptions WHERE org_id = $1 AND document_id = $2 AND user_id = $3;

-- name: InsertDocumentSubscription :exec
-- scope: resolved
INSERT INTO document_subscriptions (org_id, document_id, user_id)
VALUES ($1, $2, $3)
ON CONFLICT (org_id, document_id, user_id) DO NOTHING;

-- name: DeleteDocumentSubscription :exec
-- scope: own
DELETE FROM document_subscriptions WHERE org_id = $1 AND document_id = $2 AND user_id = $3;

-- name: ListDocumentSubscribers :many
-- scope: system
-- The consumer's read: who subscribed to a document. Eligibility (access, an
-- active human) is checked after, on the live rows.
SELECT user_id FROM document_subscriptions WHERE org_id = $1 AND document_id = $2;

-- name: InsertDocumentNotification :one
-- scope: system
-- A document_update row (LAUN-395): inbox only, ids and fixed words in data.
-- Exactly once per (recipient, dedupe key): a repeat returns no row.
INSERT INTO notifications (org_id, recipient_id, kind, document_id, actor_id, data, dedupe_key, event_seq, inbox)
VALUES ($1, $2, 'document_update', $3, sqlc.narg('actor_id'), $4, $5, $6, true)
ON CONFLICT (org_id, recipient_id, dedupe_key) DO NOTHING
RETURNING id;

-- name: GetPreferredTimeZone :one
-- scope: none
-- A person's own time zone preference (user_preferences has no org_id): 'auto'
-- or an IANA name. The digest and quiet hours fall back to it when the
-- notification schedule stores no zone (LAUN-402).
SELECT time_zone FROM user_preferences WHERE user_id = $1;

-- name: HasZonelessSchedule :one
-- scope: own
-- True when any of the person's notification schedules needs a zone (a digest or
-- a quiet window) and stores none, so it relies on the time zone preference
-- (LAUN-402). The preference cannot become 'auto' while this is true.
SELECT EXISTS (
  SELECT 1 FROM notification_user_settings
  WHERE user_id = $1 AND time_zone IS NULL AND (delivery <> 'immediate' OR quiet_start IS NOT NULL)
)::bool AS zoneless;
