-- name: LatestDescriptionVersion :one
-- scope: resolved
-- The newest version of an issue the caller already resolved and row-locked.
SELECT id, author_id, created_at, description FROM issue_description_versions
WHERE org_id = $1 AND issue_id = $2
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: InsertDescriptionVersion :exec
-- scope: resolved
INSERT INTO issue_description_versions (org_id, issue_id, author_id, description, created_at)
VALUES (@org_id, @issue_id, sqlc.narg(author_id), @description, @created_at);

-- name: FoldDescriptionVersion :exec
-- scope: resolved
-- An edit by the same author within the fold window replaces the text of the
-- newest row. created_at stays: the window is anchored at its first edit.
UPDATE issue_description_versions SET description = @description
WHERE org_id = @org_id AND id = @id;

-- name: PruneDescriptionVersions :exec
-- scope: resolved
-- Keeps the newest max_count rows and at most max_bytes of text, and ALWAYS
-- the newest row (the live description), however large it is.
DELETE FROM issue_description_versions d
WHERE d.org_id = @org_id AND d.issue_id = @issue_id AND d.id IN (
    SELECT t.id FROM (
        SELECT v.id,
               row_number() OVER w AS rn,
               sum(octet_length(v.description)) OVER w AS running
        FROM issue_description_versions v
        WHERE v.org_id = @org_id AND v.issue_id = @issue_id
        WINDOW w AS (ORDER BY v.created_at DESC, v.id DESC)
    ) t
    WHERE t.rn > 1 AND (t.rn > @max_count::int OR t.running > @max_bytes::bigint)
);

-- name: ListDescriptionVersions :many
-- scope: resolved
-- Newest first, no text. The caller resolved the issue with its own access.
SELECT v.id, v.author_id, u.username AS author_username, u.name AS author_name,
       v.created_at, octet_length(v.description)::int AS size_bytes
FROM issue_description_versions v
LEFT JOIN users u ON u.id = v.author_id
WHERE v.org_id = $1 AND v.issue_id = $2
ORDER BY v.created_at DESC, v.id DESC;

-- name: GetDescriptionVersion :one
-- scope: resolved
SELECT v.id, v.author_id, u.username AS author_username, u.name AS author_name,
       v.created_at, octet_length(v.description)::int AS size_bytes, v.description
FROM issue_description_versions v
LEFT JOIN users u ON u.id = v.author_id
WHERE v.org_id = $1 AND v.issue_id = $2 AND v.id = $3;

-- name: ClearDescriptionVersions :exec
-- scope: admin
-- Clear history (admin scope): deletes every version of the issue except the
-- newest. The caller resolved the issue and holds its row lock.
DELETE FROM issue_description_versions d
WHERE d.org_id = @org_id AND d.issue_id = @issue_id AND d.id <> @keep_id;

-- name: CountPurgeableDescriptionVersions :one
-- scope: admin
-- Org-wide purge, dry run (LAUN-359): the versions older than @before that are
-- not the newest of their issue (the newest is the live text), optionally in
-- one team. Counts only.
SELECT count(*)::int AS versions, count(DISTINCT v.issue_id)::int AS issues
FROM issue_description_versions v
JOIN issues i ON i.org_id = v.org_id AND i.id = v.issue_id
WHERE v.org_id = @org_id AND v.created_at < @before
  AND (sqlc.narg(team_id)::uuid IS NULL OR i.team_id = sqlc.narg(team_id)::uuid)
  AND EXISTS (SELECT 1 FROM issue_description_versions n
              WHERE n.org_id = v.org_id AND n.issue_id = v.issue_id
                AND (n.created_at, n.id) > (v.created_at, v.id));

-- name: PurgeDescriptionVersions :many
-- scope: admin
-- Org-wide purge (LAUN-359): the same rows the count query counts. Returns
-- the issue id of each deleted row.
DELETE FROM issue_description_versions d
USING issues i
WHERE d.org_id = @org_id AND d.created_at < @before
  AND i.org_id = d.org_id AND i.id = d.issue_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR i.team_id = sqlc.narg(team_id)::uuid)
  AND EXISTS (SELECT 1 FROM issue_description_versions n
              WHERE n.org_id = d.org_id AND n.issue_id = d.issue_id
                AND (n.created_at, n.id) > (d.created_at, d.id))
RETURNING d.issue_id;

-- name: RefreshStaleNewestDescriptionVersions :exec
-- scope: admin
-- After a purge: a newest row older than @before that no longer equals the
-- live text (a direct writer changed the issue) is set to the live text, so
-- no removed text survives in the kept row.
UPDATE issue_description_versions v SET description = i.description
FROM issues i
WHERE v.org_id = @org_id AND v.created_at < @before
  AND i.org_id = v.org_id AND i.id = v.issue_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR i.team_id = sqlc.narg(team_id)::uuid)
  AND v.description <> i.description
  AND NOT EXISTS (SELECT 1 FROM issue_description_versions n
                  WHERE n.org_id = v.org_id AND n.issue_id = v.issue_id
                    AND (n.created_at, n.id) > (v.created_at, v.id));

-- name: LockPurgeableDescriptionIssues :many
-- scope: admin
-- Org-wide purge: row-locks (in id order, so two purges cannot deadlock) the
-- issues the purge touches, before it deletes, so a concurrent edit of one of
-- them waits and the kept row is never older than the live text.
SELECT i.id FROM issues i
WHERE i.org_id = @org_id
  AND (sqlc.narg(team_id)::uuid IS NULL OR i.team_id = sqlc.narg(team_id)::uuid)
  AND EXISTS (SELECT 1 FROM issue_description_versions v
              WHERE v.org_id = i.org_id AND v.issue_id = i.id AND v.created_at < @before)
ORDER BY i.id
FOR UPDATE OF i;
