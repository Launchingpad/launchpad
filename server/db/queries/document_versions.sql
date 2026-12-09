-- name: LatestDocumentVersion :one
-- scope: resolved
-- The newest version of a document the caller already resolved and row-locked.
SELECT id, author_id, created_at, title, content FROM document_versions
WHERE org_id = $1 AND document_id = $2
ORDER BY created_at DESC, id DESC
LIMIT 1;

-- name: InsertDocumentVersion :exec
-- scope: resolved
INSERT INTO document_versions (org_id, document_id, author_id, title, content, created_at)
VALUES (@org_id, @document_id, sqlc.narg(author_id), @title, @content, @created_at);

-- name: FoldDocumentVersion :exec
-- scope: resolved
-- An edit by the same author within the fold window replaces the text of the
-- newest row. created_at stays: the window is anchored at its first edit.
UPDATE document_versions SET title = @title, content = @content
WHERE org_id = @org_id AND id = @id;

-- name: PruneDocumentVersions :exec
-- scope: resolved
-- Keeps the newest max_count rows and at most max_bytes of text, and ALWAYS
-- the newest row (the live document), however large it is.
DELETE FROM document_versions d
WHERE d.org_id = @org_id AND d.document_id = @document_id AND d.id IN (
    SELECT t.id FROM (
        SELECT v.id,
               row_number() OVER w AS rn,
               sum(octet_length(v.title) + octet_length(v.content)) OVER w AS running
        FROM document_versions v
        WHERE v.org_id = @org_id AND v.document_id = @document_id
        WINDOW w AS (ORDER BY v.created_at DESC, v.id DESC)
    ) t
    WHERE t.rn > 1 AND (t.rn > @max_count::int OR t.running > @max_bytes::bigint)
);

-- name: ListDocumentVersions :many
-- scope: resolved
-- Newest first, no text. The caller resolved the document with its own access.
SELECT v.id, v.author_id, u.username AS author_username, u.name AS author_name,
       v.created_at, v.title, (octet_length(v.title) + octet_length(v.content))::int AS size_bytes
FROM document_versions v
LEFT JOIN users u ON u.id = v.author_id
WHERE v.org_id = $1 AND v.document_id = $2
ORDER BY v.created_at DESC, v.id DESC;

-- name: GetDocumentVersion :one
-- scope: resolved
SELECT v.id, v.author_id, u.username AS author_username, u.name AS author_name,
       v.created_at, v.title, (octet_length(v.title) + octet_length(v.content))::int AS size_bytes, v.content
FROM document_versions v
LEFT JOIN users u ON u.id = v.author_id
WHERE v.org_id = $1 AND v.document_id = $2 AND v.id = $3;

-- name: ClearDocumentVersions :exec
-- scope: admin
-- Clear history (admin scope): deletes every version of the document except
-- the newest. The caller resolved the document and holds its row lock.
DELETE FROM document_versions d
WHERE d.org_id = @org_id AND d.document_id = @document_id AND d.id <> @keep_id;

-- name: InsertCommentThread :exec
-- scope: resolved
-- A root comment made on a quoted passage; the comment was just inserted.
INSERT INTO document_comment_threads (org_id, comment_id, quote)
VALUES (@org_id, @comment_id, @quote);

-- name: SetCommentResolved :exec
-- scope: resolved
-- Resolve (resolved_by set) or reopen (NULL) a root comment of a document.
INSERT INTO document_comment_threads (org_id, comment_id, resolved_at, resolved_by)
VALUES (@org_id, @comment_id, CASE WHEN sqlc.narg(resolved_by)::uuid IS NULL THEN NULL ELSE now() END, sqlc.narg(resolved_by))
ON CONFLICT (org_id, comment_id) DO UPDATE
SET resolved_at = EXCLUDED.resolved_at, resolved_by = EXCLUDED.resolved_by;

-- name: ListDocumentThreads :many
-- scope: resolved
-- Thread state of every comment of a document the caller already resolved.
SELECT t.comment_id, t.quote, t.resolved_at, t.resolved_by,
       u.username AS resolver_username, u.name AS resolver_name
FROM document_comment_threads t
JOIN comments c ON c.org_id = t.org_id AND c.id = t.comment_id
LEFT JOIN users u ON u.id = t.resolved_by
WHERE t.org_id = $1 AND c.document_id = $2;

-- name: ListIssueThreads :many
-- scope: resolved
-- Thread state of every comment of an issue the caller already resolved
-- (LAUN-261: issue threads reuse document_comment_threads).
SELECT t.comment_id, t.quote, t.resolved_at, t.resolved_by,
       u.username AS resolver_username, u.name AS resolver_name
FROM document_comment_threads t
JOIN comments c ON c.org_id = t.org_id AND c.id = t.comment_id
LEFT JOIN users u ON u.id = t.resolved_by
WHERE t.org_id = $1 AND c.issue_id = $2;
