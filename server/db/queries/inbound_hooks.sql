-- LAUN-318 (decisions-T109-inbound-hooks.md): the generic inbound webhook.
-- Every query filters by org_id except the public lookup, which has no org
-- yet (the id is the key; the row carries the org).

-- name: GetInboundHookForReceive :one
-- scope: system
-- The public route: the hook id is the only input. The row names its org and
-- team; nothing else is read before the secret is compared.
SELECT id, org_id, team_id, kind, secret_hash, enabled FROM inbound_hooks WHERE id = $1;

-- name: ListInboundHooks :many
-- scope: admin
SELECT * FROM inbound_hooks WHERE org_id = $1 AND team_id = $2 ORDER BY created_at, id;

-- name: CountInboundHooks :one
-- scope: admin
SELECT count(*) FROM inbound_hooks WHERE org_id = $1 AND team_id = $2;

-- name: InsertInboundHook :one
-- scope: admin
INSERT INTO inbound_hooks (org_id, team_id, name, kind, secret_hash, created_by)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetInboundHookForUpdate :one
-- scope: admin
SELECT * FROM inbound_hooks WHERE org_id = $1 AND team_id = $2 AND id = $3 FOR UPDATE;

-- name: UpdateInboundHook :one
-- scope: admin
UPDATE inbound_hooks SET name = $4, kind = $5, enabled = $6, secret_hash = $7, updated_at = now()
WHERE org_id = $1 AND team_id = $2 AND id = $3
RETURNING *;

-- name: DeleteInboundHook :execrows
-- scope: admin
DELETE FROM inbound_hooks WHERE org_id = $1 AND team_id = $2 AND id = $3;
