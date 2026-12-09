-- LAUN-269 (decisions-T77): a member's cycle calendar feed. The member routes
-- read and write the caller's own row (org_id AND user_id); the public feed
-- route has no caller and finds the row by the sha256 of the URL token.

-- name: GetMyCalendarFeed :one
-- scope: own
SELECT id, created_at FROM calendar_feeds WHERE org_id = $1 AND user_id = $2;

-- name: UpsertMyCalendarFeed :one
-- scope: own
-- Make or rotate: the old hash is gone in the same statement.
INSERT INTO calendar_feeds (org_id, user_id, token_hash) VALUES ($1, $2, $3)
ON CONFLICT (org_id, user_id) DO UPDATE SET token_hash = EXCLUDED.token_hash, created_at = now()
RETURNING id, created_at;

-- name: DeleteMyCalendarFeed :execrows
-- scope: own
DELETE FROM calendar_feeds WHERE org_id = $1 AND user_id = $2;

-- name: GetCalendarFeedOwner :one
-- scope: system
-- The owner of a feed token hash, only while the owner is an active human
-- member of the org. Any other case has no row: the route answers 404.
SELECT f.org_id, f.user_id, m.role, m.team_access
FROM calendar_feeds f
JOIN org_members m ON m.org_id = f.org_id AND m.user_id = f.user_id
JOIN users u ON u.id = f.user_id
WHERE f.token_hash = $1 AND u.deactivated_at IS NULL AND NOT u.is_agent;

-- name: ListCalendarCyclesForMember :many
-- scope: system
-- The cycles a member sees, at read time (T20 #61: an org admin, an 'all'
-- member, or a team_members row; any other team_access fails closed): current
-- and upcoming, not archived, of a team that is not archived. At most 500.
SELECT c.id, c.number, c.name, c.starts_at, c.ends_at, c.updated_at,
       t.key AS team_key, t.cycle_timezone AS team_timezone, o.slug AS org_slug
FROM cycles c
JOIN orgs o ON o.id = c.org_id
JOIN teams t ON t.org_id = c.org_id AND t.id = c.team_id
JOIN org_members m ON m.org_id = c.org_id AND m.user_id = sqlc.arg('user_id')::uuid
WHERE c.org_id = $1 AND c.archived_at IS NULL AND t.archived_at IS NULL
  AND c.ends_at > sqlc.arg('now')::timestamptz
  AND (m.role = 'admin' OR m.team_access = 'all'
       OR EXISTS (SELECT 1 FROM team_members tm
                  WHERE tm.org_id = m.org_id AND tm.user_id = m.user_id AND tm.team_id = c.team_id))
ORDER BY c.starts_at, t.key, c.number
LIMIT 500;

-- name: ListCalendarCyclesForCaller :many
-- scope: team
-- The same rows for the signed-in caller (the one-off download): the T20 #15
-- predicate.
SELECT c.id, c.number, c.name, c.starts_at, c.ends_at, c.updated_at,
       t.key AS team_key, t.cycle_timezone AS team_timezone, o.slug AS org_slug
FROM cycles c
JOIN orgs o ON o.id = c.org_id
JOIN teams t ON t.org_id = c.org_id AND t.id = c.team_id
WHERE c.org_id = $1 AND c.archived_at IS NULL AND t.archived_at IS NULL
  AND c.ends_at > sqlc.arg('now')::timestamptz
  AND (sqlc.arg(all_teams)::bool OR c.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
ORDER BY c.starts_at, t.key, c.number
LIMIT 500;
