-- LAUN-303 (docs/internal/decisions-T117-document-history.md): earlier
-- versions of a document, and the quote and resolved state of a comment thread.
--
-- One version row is the title and content as an edit left them, with who made
-- the edit and when. The newest row equals the live document. The service
-- writes a row inside the document create and update transaction, folds edits
-- by the same author within 3 minutes into one row, and prunes to 50 rows and
-- 2 MiB per document (never the newest row). The text is never in an event or
-- a log.
--
-- Every FK is composite (org_id, x_id): a row cannot point at another org's
-- row. A document delete cascades its versions. A deleted user keeps the row
-- with a NULL author.
CREATE TABLE document_versions (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    document_id uuid        NOT NULL,
    author_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    title       text        NOT NULL,
    content     text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT document_versions_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT document_versions_document_fk FOREIGN KEY (org_id, document_id)
        REFERENCES documents (org_id, id) ON DELETE CASCADE
);

CREATE INDEX document_versions_document_idx
    ON document_versions (org_id, document_id, created_at DESC, id DESC);

-- Backfill: the live title and content of every document is its first version,
-- so the first later edit does not lose it. The author of that text is not
-- known (NULL); the time is the document's last write.
INSERT INTO document_versions (org_id, document_id, author_id, title, content, created_at)
SELECT org_id, id, NULL, title, content, updated_at
FROM documents;

-- Thread state of a document comment. A row exists for a root comment that was
-- made on a quoted passage, or that was resolved. quote is the text the
-- comment was made on; it never changes when the document text changes.
-- resolved_at is NULL while the thread is open (resolved_by is NULL too, or
-- after the resolver was deleted).
CREATE TABLE document_comment_threads (
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    comment_id  uuid        NOT NULL,
    quote       text,
    resolved_at timestamptz,
    resolved_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    PRIMARY KEY (org_id, comment_id),
    CONSTRAINT document_comment_threads_comment_fk FOREIGN KEY (org_id, comment_id)
        REFERENCES comments (org_id, id) ON DELETE CASCADE,
    CONSTRAINT document_comment_threads_quote_len CHECK (quote IS NULL OR char_length(quote) BETWEEN 1 AND 2000)
);
