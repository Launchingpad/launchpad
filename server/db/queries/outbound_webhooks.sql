-- LAUN-312 (T90): an org's outbound webhooks, their delivery log (the outbox)
-- and the dispatcher cursor. Admin routes filter by org_id; the dispatcher and
-- the sender have no caller and are tagged system.

-- name: ListOutboundWebhooks :many
-- scope: admin
SELECT * FROM outbound_webhooks WHERE org_id = $1 ORDER BY created_at, id;

-- name: GetOutboundWebhook :one
-- scope: admin
SELECT * FROM outbound_webhooks WHERE org_id = $1 AND id = $2;

-- name: GetOutboundWebhookForUpdate :one
-- scope: admin
SELECT * FROM outbound_webhooks WHERE org_id = $1 AND id = $2 FOR UPDATE;

-- name: CountOutboundWebhooks :one
-- scope: admin
SELECT count(*) FROM outbound_webhooks WHERE org_id = $1;

-- name: CountTeamOutboundWebhooks :one
-- scope: admin
SELECT count(*) FROM outbound_webhooks WHERE org_id = $1 AND team_id = $2;

-- name: LockOrgForWebhook :one
-- scope: none
-- Serialises creates of one org, so the cap holds under concurrent POSTs.
SELECT id FROM orgs WHERE id = $1 FOR NO KEY UPDATE;

-- name: InsertOutboundWebhook :one
-- scope: admin
INSERT INTO outbound_webhooks (id, org_id, team_id, name, host, url_enc, secret_enc, seal_scope, resources, event_types, enabled, updated_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, sqlc.arg('resources')::text[], sqlc.arg('event_types')::text[], $9, $10)
RETURNING *;

-- name: UpdateOutboundWebhook :one
-- scope: admin
-- name, team, resources, event_types, enabled keep their value when the argument
-- is NULL. A new URL (blob and host together) clears the status. Any set of the
-- enabled switch clears the auto-disable mark and the dead count (T124 #6).
UPDATE outbound_webhooks SET
  name       = COALESCE(sqlc.narg('name'), name),
  team_id    = COALESCE(sqlc.narg('team_id'), team_id),
  resources  = COALESCE(sqlc.narg('resources')::text[], resources),
  event_types = COALESCE(sqlc.narg('event_types')::text[], event_types),
  enabled    = COALESCE(sqlc.narg('enabled'), enabled),
  consecutive_dead = CASE WHEN sqlc.narg('enabled')::bool IS NOT NULL THEN 0 ELSE consecutive_dead END,
  auto_disabled_at = CASE WHEN sqlc.narg('enabled')::bool IS NOT NULL THEN NULL ELSE auto_disabled_at END,
  url_enc    = COALESCE(sqlc.narg('url_enc'), url_enc),
  host       = COALESCE(sqlc.narg('host'), host),
  last_ok_at  = CASE WHEN sqlc.narg('url_enc')::bytea IS NOT NULL THEN NULL ELSE last_ok_at END,
  last_status = CASE WHEN sqlc.narg('url_enc')::bytea IS NOT NULL THEN NULL ELSE last_status END,
  last_error  = CASE WHEN sqlc.narg('url_enc')::bytea IS NOT NULL THEN NULL ELSE last_error END,
  updated_by = sqlc.arg('updated_by'),
  updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING *;

-- name: RotateOutboundWebhookSecret :one
-- scope: admin
-- The caller re-seals the current secret as the previous one (both prev
-- arguments set, or both NULL when the current one could not be opened).
UPDATE outbound_webhooks SET
  secret_prev_enc = sqlc.narg('prev_enc')::bytea, secret_prev_until = sqlc.narg('prev_until')::timestamptz,
  secret_enc = sqlc.arg('secret_enc'), updated_by = sqlc.arg('updated_by'), updated_at = now()
WHERE org_id = $1 AND id = $2
RETURNING *;

-- name: DeleteOutboundWebhook :execrows
-- scope: admin
DELETE FROM outbound_webhooks WHERE org_id = $1 AND id = $2;

-- name: DeleteOpenOutboundDeliveries :execrows
-- scope: admin
-- A webhook switched off, moved or given a new URL drops its waiting
-- deliveries. Terminal rows stay for the prune. The caller is an admin.
DELETE FROM outbound_webhook_deliveries WHERE org_id = $1 AND webhook_id = $2 AND state IN ('pending', 'sending');

-- name: ListOutboundDeliveries :many
-- scope: admin
SELECT id, event_seq, event_type, state, skip_reason, attempts, next_attempt_at, last_status, last_error, created_at, sent_at, redelivered_at
FROM outbound_webhook_deliveries
WHERE org_id = $1 AND webhook_id = $2
  AND (sqlc.narg('state')::text IS NULL OR state = sqlc.narg('state')::text)
  AND (sqlc.narg('before_at')::timestamptz IS NULL OR (created_at, id) < (sqlc.narg('before_at')::timestamptz, sqlc.narg('before_id')::uuid))
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg('max_rows');

-- name: GetOutboundDelivery :one
-- scope: admin
SELECT id, state FROM outbound_webhook_deliveries WHERE org_id = $1 AND webhook_id = $2 AND id = $3;

-- name: RedeliverOutboundDelivery :one
-- scope: admin
-- A dead or skipped delivery waits again, with the same id (T124 #1). The
-- 24 hour expiry counts from redelivered_at. Any other state is not changed.
UPDATE outbound_webhook_deliveries
SET state = 'pending', skip_reason = NULL, attempts = 0, next_attempt_at = sqlc.arg('now'), redelivered_at = sqlc.arg('now')
WHERE org_id = $1 AND webhook_id = $2 AND id = $3 AND state IN ('dead', 'skipped')
RETURNING id, event_seq, event_type, state, skip_reason, attempts, next_attempt_at, last_status, last_error, created_at, sent_at, redelivered_at;

-- name: CountOutboundRateCapped :one
-- scope: admin
SELECT count(*) FROM outbound_webhook_deliveries
WHERE org_id = $1 AND webhook_id = $2 AND state = 'skipped' AND skip_reason = 'rate_cap' AND next_attempt_at > sqlc.arg('since');

-- name: SetOutboundWebhookResult :execrows
-- scope: admin
-- The outcome of the last delivery: ok clears the error. last_error is a fixed word.
UPDATE outbound_webhooks
SET last_ok_at = CASE WHEN sqlc.arg('ok')::bool THEN sqlc.arg('at')::timestamptz ELSE last_ok_at END,
    consecutive_dead = CASE WHEN sqlc.arg('ok')::bool THEN 0 ELSE consecutive_dead END,
    last_status = sqlc.narg('last_status'),
    last_error = sqlc.narg('last_error')
WHERE org_id = $1 AND id = $2;

-- name: GetOutboundWebhookForSend :one
-- scope: system
SELECT * FROM outbound_webhooks WHERE org_id = $1 AND id = $2;

-- name: ListEnabledOutboundWebhooksForDispatch :many
-- scope: system
-- The dispatcher reads the team, the resources and the age only, never a blob.
SELECT id, team_id, resources, event_types, created_at FROM outbound_webhooks
WHERE org_id = $1 AND enabled
ORDER BY created_at, id;

-- name: ListEventsForWebhooksSystem :many
-- scope: system
-- The whole feed of an org with each event's stored scope, for the webhook
-- dispatcher: it has no viewer and decides by the scope itself (T90 #12).
SELECT seq, type, entity_type, entity_id, actor_id, created_at, scope, team_ids
FROM events
WHERE org_id = $1 AND seq > $2
ORDER BY seq
LIMIT $3;

-- name: GetEventForWebhookSystem :one
-- scope: system
SELECT seq, type, entity_type, entity_id, actor_id, payload, created_at
FROM events WHERE org_id = $1 AND seq = $2;

-- name: InsertOutboundDelivery :one
-- scope: system
-- ON CONFLICT: a replayed event makes no second delivery.
INSERT INTO outbound_webhook_deliveries (org_id, webhook_id, event_seq, event_type)
VALUES ($1, $2, $3, $4)
ON CONFLICT (webhook_id, event_seq) DO NOTHING
RETURNING id;

-- name: InsertWebhookCursor :exec
-- scope: system
INSERT INTO webhook_cursors (org_id, last_seq)
VALUES ($1, COALESCE((SELECT max(seq) FROM events WHERE org_id = $1), 0))
ON CONFLICT (org_id) DO NOTHING;

-- name: LockWebhookCursor :one
-- scope: system
SELECT * FROM webhook_cursors WHERE org_id = $1 FOR UPDATE;

-- name: AdvanceWebhookCursor :exec
-- scope: system
UPDATE webhook_cursors SET last_seq = $2, updated_at = now() WHERE org_id = $1;

-- name: TryLockWebhookDispatchOrg :one
-- scope: none
-- A transaction-level try lock per org: a second instance gets false and skips the org.
SELECT pg_try_advisory_xact_lock(hashtextextended('devops:webhook-dispatch:' || sqlc.arg('org_id')::text, 0)) AS locked;

-- name: TryLockWebhookSender :one
-- scope: none
SELECT pg_try_advisory_lock(hashtextextended('devops:webhook-send', 0)) AS locked;

-- name: UnlockWebhookSender :one
-- scope: none
SELECT pg_advisory_unlock(hashtextextended('devops:webhook-send', 0)) AS unlocked;

-- name: RecoverStuckOutboundDeliveries :execrows
-- scope: system
UPDATE outbound_webhook_deliveries SET state = 'pending'
WHERE state = 'sending' AND next_attempt_at <= sqlc.arg('cutoff');

-- name: ExpireOutboundDeliveries :execrows
-- scope: system
UPDATE outbound_webhook_deliveries SET state = 'skipped', skip_reason = 'expired', next_attempt_at = sqlc.arg('now')
WHERE state = 'pending' AND COALESCE(redelivered_at, created_at) <= sqlc.arg('cutoff')::timestamptz;

-- name: ListDueOutboundDeliveries :many
-- scope: system
-- Install-wide, fair as ListDueChatOutbox: the first row of every webhook of an
-- org before the second row of any, at most per_org rows of each org, taken
-- round-robin across orgs, then max_rows in all.
SELECT id, org_id, webhook_id, event_seq, event_type, attempts, created_at
FROM (
  SELECT a.id, a.org_id, a.webhook_id, a.event_seq, a.event_type, a.attempts, a.created_at,
         row_number() OVER (PARTITION BY a.org_id ORDER BY a.rs, a.created_at, a.id) AS rn
  FROM (
    SELECT o.id, o.org_id, o.webhook_id, o.event_seq, o.event_type, o.attempts, o.created_at,
           row_number() OVER (PARTITION BY o.org_id, o.webhook_id ORDER BY o.created_at, o.id) AS rs
    FROM outbound_webhook_deliveries o
    WHERE o.state = 'pending' AND o.next_attempt_at <= sqlc.arg('now')
  ) a
) t
WHERE rn <= sqlc.arg('per_org')::int
ORDER BY rn, created_at, id
LIMIT sqlc.arg('max_rows');

-- name: ClaimOutboundDelivery :execrows
-- scope: system
UPDATE outbound_webhook_deliveries SET state = 'sending', next_attempt_at = sqlc.arg('now')
WHERE org_id = $1 AND id = $2 AND state = 'pending';

-- name: SkipOutboundDelivery :execrows
-- scope: system
UPDATE outbound_webhook_deliveries SET state = 'skipped', skip_reason = sqlc.arg('reason'), next_attempt_at = sqlc.arg('now')
WHERE org_id = $1 AND id = $2 AND state = 'sending';

-- name: MarkOutboundDeliverySent :execrows
-- scope: system
UPDATE outbound_webhook_deliveries
SET state = 'sent', sent_at = sqlc.arg('now'), last_error = NULL, last_status = sqlc.narg('last_status'),
    attempts = attempts + 1
WHERE org_id = $1 AND id = $2 AND state = 'sending';

-- name: ReleaseOutboundDelivery :execrows
-- scope: system
UPDATE outbound_webhook_deliveries SET state = 'pending'
WHERE org_id = $1 AND id = $2 AND state = 'sending';

-- name: FailOutboundDelivery :execrows
-- scope: system
UPDATE outbound_webhook_deliveries
SET attempts = sqlc.arg('attempts'), state = sqlc.arg('state'), next_attempt_at = sqlc.arg('next_attempt_at'),
    last_error = sqlc.arg('last_error'), last_status = sqlc.narg('last_status')
WHERE org_id = $1 AND id = $2 AND state = 'sending';

-- name: CountDeadOutboundDelivery :one
-- scope: system
-- A delivery died: count it on the webhook and switch the webhook off when the
-- count reaches the limit (T124 #5). auto_disabled_at is set to now only by
-- the call that switches it off, so the caller can tell.
UPDATE outbound_webhooks SET
  consecutive_dead = consecutive_dead + 1,
  enabled = CASE WHEN enabled AND consecutive_dead + 1 >= sqlc.arg('limit')::int THEN false ELSE enabled END,
  auto_disabled_at = CASE WHEN enabled AND consecutive_dead + 1 >= sqlc.arg('limit')::int THEN sqlc.arg('now')::timestamptz ELSE auto_disabled_at END
WHERE org_id = $1 AND id = $2
RETURNING *;

-- name: CountRecentOutboundDeliveries :one
-- scope: system
-- The rate cap is per webhook.
SELECT count(*) FROM outbound_webhook_deliveries
WHERE org_id = $1 AND webhook_id = $2 AND state = 'sent' AND sent_at > sqlc.arg('since');

-- name: PruneOutboundDeliveries :execrows
-- scope: system
-- Install-wide. Terminal rows older than the cutoff, at most batch_size.
DELETE FROM outbound_webhook_deliveries
WHERE id IN (
  SELECT o.id FROM outbound_webhook_deliveries o
  WHERE o.state IN ('sent', 'skipped', 'dead') AND o.created_at < sqlc.arg('cutoff')
  ORDER BY o.created_at
  LIMIT sqlc.arg('batch_size')
);

-- name: ClearExpiredOutboundWebhookPrevSecrets :execrows
-- scope: system
-- After the overlap window the previous secret is dropped for good, so a dump
-- of the database no longer holds a secret the receiver has retired (T90 #8).
UPDATE outbound_webhooks SET secret_prev_enc = NULL, secret_prev_until = NULL
WHERE secret_prev_until IS NOT NULL AND secret_prev_until <= sqlc.arg('now');
