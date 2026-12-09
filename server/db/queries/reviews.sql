-- LAUN-309 (decisions-T57): the Reviews page. The caller's git handles
-- (git_identities, a claim, T34) pick the change requests that are "mine";
-- the page is a filter over rows the caller already sees by team (T20): both
-- queries carry the team predicate. No row of a hidden team is read.

-- Change requests that ask me for a review: my handle (same connection) is in
-- the link's requested reviewers, and the request is not a draft. The GIN index
-- serves the && test; the EXISTS repeats the match per connection.
-- name: ListReviewRequestedLinks :many
-- scope: team
SELECT l.id, l.issue_id, l.integration_id, g.provider, l.repo_path, l.number, l.url, l.title, l.state, l.draft,
       l.review, l.checks, l.author, l.updated_at,
       i.number AS issue_number, i.title AS issue_title, t.id AS team_id, t.key AS team_key
FROM mr_links l
JOIN issues i ON i.org_id = l.org_id AND i.id = l.issue_id
JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
JOIN git_integrations g ON g.org_id = l.org_id AND g.id = l.integration_id
WHERE l.org_id = sqlc.arg(org_id)
  AND l.state = ANY(sqlc.arg(states)::text[])
  AND NOT l.draft
  AND l.requested_reviewers && sqlc.arg(handles)::text[]
  AND EXISTS (SELECT 1 FROM git_identities gi
              WHERE gi.org_id = l.org_id AND gi.user_id = sqlc.arg(user_id) AND gi.integration_id = l.integration_id
                AND gi.handle_key = ANY(l.requested_reviewers))
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
  AND (sqlc.narg(team_id)::uuid IS NULL OR i.team_id = sqlc.narg(team_id))
ORDER BY l.updated_at DESC, l.id DESC
LIMIT 201;

-- Change requests I wrote (author handle equals my handle on the same
-- connection). With needs_action the list keeps the open ones where a reviewer
-- asked for changes or the checks failed. Only an ASCII author is compared:
-- lower() would fold U+212A (Kelvin sign) to 'k' (as ListIssueMRLinks).
-- name: ListAuthoredLinks :many
-- scope: team
SELECT l.id, l.issue_id, l.integration_id, g.provider, l.repo_path, l.number, l.url, l.title, l.state, l.draft,
       l.review, l.checks, l.author, l.updated_at,
       i.number AS issue_number, i.title AS issue_title, t.id AS team_id, t.key AS team_key
FROM mr_links l
JOIN issues i ON i.org_id = l.org_id AND i.id = l.issue_id
JOIN teams t ON t.org_id = i.org_id AND t.id = i.team_id
JOIN git_integrations g ON g.org_id = l.org_id AND g.id = l.integration_id
WHERE l.org_id = sqlc.arg(org_id)
  AND l.state = ANY(sqlc.arg(states)::text[])
  AND l.author ~ '^[\x01-\x7f]+$'
  AND EXISTS (SELECT 1 FROM git_identities gi
              WHERE gi.org_id = l.org_id AND gi.user_id = sqlc.arg(user_id) AND gi.integration_id = l.integration_id
                AND gi.handle_key = lower(l.author))
  AND (NOT sqlc.arg(needs_action)::bool OR (l.state = 'opened' AND (l.review = 'changes_requested' OR l.checks = 'failure')))
  AND (sqlc.arg(all_teams)::bool OR i.team_id = ANY(sqlc.arg(team_ids)::uuid[]))
  AND (sqlc.narg(team_id)::uuid IS NULL OR i.team_id = sqlc.narg(team_id))
ORDER BY l.updated_at DESC, l.id DESC
LIMIT 201;

-- My handles in this org (lower case), every connection. The caller's own rows.
-- name: ListMyGitHandleKeys :many
-- scope: own
SELECT handle_key FROM git_identities WHERE org_id = $1 AND user_id = $2 ORDER BY handle_key;
