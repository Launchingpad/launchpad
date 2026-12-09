-- LAUN-321 (decisions-T89): the audit log. audit_log holds actions that emit
-- no change-feed event; the read UNIONs an allowlist of feed types. A row has
-- ids and fixed words only (the table CHECKs). Every org query filters by
-- org_id.

-- name: InsertAuditLog :exec
-- scope: system
-- org_id NULL is an install-level row. No caller address, no User-Agent.
INSERT INTO audit_log (org_id, action, actor_id, via, subject_type, subject_id, detail)
VALUES (sqlc.narg(org_id), sqlc.arg(action), sqlc.narg(actor_id), sqlc.arg(via),
        sqlc.narg(subject_type), sqlc.narg(subject_id), sqlc.narg(detail));

-- name: ListAuditRows :many
-- scope: admin
-- One org's audit_log rows, newest first, for an org admin. The three
-- ListAudit queries share the filters; the server merges them by
-- (created_at, key), where key is 'a' + id here and 'e' + the zero padded seq
-- for a feed row, 'b' + id for a backup change.
SELECT a.id, a.action, a.actor_id, u.username AS actor_username, u.name AS actor_name,
       a.via, a.subject_type, a.subject_id, a.detail, a.created_at
FROM audit_log a
LEFT JOIN users u ON u.id = a.actor_id
WHERE a.org_id = sqlc.arg(org_id)
  AND a.created_at >= sqlc.arg(cutoff)
  AND (sqlc.narg(actor_id)::uuid IS NULL OR a.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR a.action = sqlc.narg(action))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR a.created_at >= sqlc.narg(from_at))
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR a.created_at < sqlc.narg(to_at))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (a.created_at, ('a' || a.id::text) COLLATE "C") < (sqlc.narg(cursor_at), sqlc.narg(cursor_key)::text))
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg(row_limit);

-- name: ListAuditFeedRows :many
-- scope: admin
-- The allowlisted feed types of one org: type, entity, actor and time, NEVER
-- the payload. The literal list equals events_audit_idx (migration 0180) and
-- audit.FeedTypes (a test keeps them equal).
SELECT e.seq, e.type AS action, e.actor_id, u.username AS actor_username, u.name AS actor_name,
       e.entity_type, e.entity_id, e.created_at
FROM events e
LEFT JOIN users u ON u.id = e.actor_id
WHERE e.org_id = sqlc.arg(org_id)
  AND e.type IN ('org.updated', 'team.created', 'team.updated', 'team.deleted',
                 'member.access_changed', 'chat_service.updated', 'push.updated',
                 'agent_guidance.updated', 'git_identity.removed')
  AND e.created_at >= sqlc.arg(cutoff)
  AND (sqlc.narg(actor_id)::uuid IS NULL OR e.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR e.type = sqlc.narg(action))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR e.created_at >= sqlc.narg(from_at))
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR e.created_at < sqlc.narg(to_at))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL
       OR (e.created_at, ('e' || lpad(e.seq::text, 20, '0')) COLLATE "C") < (sqlc.narg(cursor_at), sqlc.narg(cursor_key)::text))
ORDER BY e.created_at DESC, e.seq DESC
LIMIT sqlc.arg(row_limit);

-- name: ListPlatformAuditRows :many
-- scope: system
-- The install-level audit_log rows (no org) for a platform admin.
SELECT a.id, a.action, a.actor_id, u.username AS actor_username, u.name AS actor_name,
       a.via, a.subject_type, a.subject_id, a.detail, a.created_at
FROM audit_log a
LEFT JOIN users u ON u.id = a.actor_id
WHERE a.org_id IS NULL
  AND a.created_at >= sqlc.arg(cutoff)
  AND (sqlc.narg(actor_id)::uuid IS NULL OR a.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR a.action = sqlc.narg(action))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR a.created_at >= sqlc.narg(from_at))
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR a.created_at < sqlc.narg(to_at))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (a.created_at, ('a' || a.id::text) COLLATE "C") < (sqlc.narg(cursor_at), sqlc.narg(cursor_key)::text))
ORDER BY a.created_at DESC, a.id DESC
LIMIT sqlc.arg(row_limit);

-- name: ListBackupAuditRows :many
-- scope: none
-- backup_change_log as backup.<kind>: kind, destination id, actor, time; never
-- the destination name or the detail (decisions-T89 #11). The action filter
-- 'backup.' alone means every backup change (decisions-T126 #3).
SELECT b.id, ('backup.' || left(b.kind, 40))::text AS action, b.actor_id, u.username AS actor_username, u.name AS actor_name,
       b.destination_id, b.at AS created_at
FROM backup_change_log b
LEFT JOIN users u ON u.id = b.actor_id
WHERE b.at >= sqlc.arg(cutoff)
  AND (sqlc.narg(actor_id)::uuid IS NULL OR b.actor_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR sqlc.narg(action) = 'backup.' OR 'backup.' || left(b.kind, 40) = sqlc.narg(action))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR b.at >= sqlc.narg(from_at))
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR b.at < sqlc.narg(to_at))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (b.at, ('b' || b.id::text) COLLATE "C") < (sqlc.narg(cursor_at), sqlc.narg(cursor_key)::text))
ORDER BY b.at DESC, b.id DESC
LIMIT sqlc.arg(row_limit);

-- name: GetAuditRetention :one
-- scope: admin
SELECT retention_days, pending_days, pending_effective_at FROM audit_settings WHERE org_id = $1;

-- name: LockAuditRetention :one
-- scope: admin
-- The row of an org, locked, for the PUT (a concurrent PUT waits).
SELECT retention_days, pending_days, pending_effective_at FROM audit_settings WHERE org_id = $1 FOR UPDATE;

-- name: UpsertAuditRetention :exec
-- scope: admin
INSERT INTO audit_settings (org_id, retention_days, pending_days, pending_effective_at, updated_at)
VALUES ($1, $2, sqlc.narg(pending_days), sqlc.narg(pending_effective_at), $3)
ON CONFLICT (org_id) DO UPDATE SET retention_days = EXCLUDED.retention_days, pending_days = EXCLUDED.pending_days,
    pending_effective_at = EXCLUDED.pending_effective_at, updated_at = EXCLUDED.updated_at;

-- name: ListAuditPruneOrgs :many
-- scope: system
-- Every org with its EFFECTIVE retention as of now: a pending lower value
-- counts only after its effective time (365 when no row).
SELECT o.id AS org_id,
       (CASE WHEN s.pending_effective_at IS NOT NULL AND s.pending_effective_at <= sqlc.arg(now)
             THEN s.pending_days ELSE COALESCE(s.retention_days, 365) END)::int AS retention_days
FROM orgs o
LEFT JOIN audit_settings s ON s.org_id = o.id;

-- name: SetAuditPruneFlag :exec
-- scope: none
-- Lets the DELETE trigger of audit_log pass, for this transaction only.
SELECT set_config('launchpad.audit_prune', 'on', true);

-- name: PruneAuditLog :execrows
-- scope: system
-- One batch of at most 5000 rows of one org older than the cutoff.
DELETE FROM audit_log
WHERE id IN (
    SELECT a.id FROM audit_log a
    WHERE a.org_id = sqlc.arg(org_id) AND a.created_at < sqlc.arg(cutoff)
    LIMIT 5000
);

-- name: PruneAuditLogInstall :execrows
-- scope: system
-- The same for the install-level rows (org_id NULL).
DELETE FROM audit_log
WHERE id IN (
    SELECT a.id FROM audit_log a
    WHERE a.org_id IS NULL AND a.created_at < sqlc.arg(cutoff)
    LIMIT 5000
);

-- name: ListUserOrgIDs :many
-- scope: system
-- The orgs a person belongs to: a login or a session revoke is written once for
-- each of them (decisions-T89 #1).
SELECT org_id FROM org_members WHERE user_id = $1;
