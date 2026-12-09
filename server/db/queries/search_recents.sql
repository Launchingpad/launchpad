-- LAUN-371: a person's own recent searches and recent issues (docs/internal/decisions-T123-search-ui.md).
-- Own rows only (org_id AND user_id). The issue list for the answer is handwritten in
-- internal/tracker/recents.go because it must pass the team scope (T20).

-- name: UpsertRecentQuery :exec
-- scope: own
INSERT INTO search_recents (org_id, user_id, kind, query) VALUES ($1, $2, 'query', $3)
ON CONFLICT (org_id, user_id, lower(query)) WHERE kind = 'query' DO UPDATE SET used_at = now(), query = EXCLUDED.query;

-- name: UpsertRecentIssue :exec
-- scope: own
INSERT INTO search_recents (org_id, user_id, kind, issue_id) VALUES ($1, $2, 'issue', $3)
ON CONFLICT (org_id, user_id, issue_id) WHERE kind = 'issue' DO UPDATE SET used_at = now();

-- name: ListRecentQueries :many
-- scope: own
SELECT query, used_at FROM search_recents
WHERE org_id = $1 AND user_id = $2 AND kind = 'query'
ORDER BY used_at DESC, id DESC LIMIT $3;

-- name: TrimRecents :exec
-- scope: own
-- Keeps the newest $4 rows of one kind of the person in the org.
DELETE FROM search_recents r
WHERE r.org_id = $1 AND r.user_id = $2 AND r.kind = $3
  AND r.id IN (
    SELECT s.id FROM search_recents s
    WHERE s.org_id = $1 AND s.user_id = $2 AND s.kind = $3
    ORDER BY s.used_at DESC, s.id DESC OFFSET $4);

-- name: ClearRecents :exec
-- scope: own
DELETE FROM search_recents WHERE org_id = $1 AND user_id = $2;
