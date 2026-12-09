-- LAUN-261 (decisions-T60-comment-threads.md): an issue can remember the
-- comment it was made from. (Resolving a thread reuses document_comment_threads
-- from migration 0161; no column on comments.)
--
-- source_comment_id: set only by POST /comments/{comment}/issues. A composite
-- (org_id, x_id) foreign key; deleting the comment clears the link only
-- (the column list keeps org_id, which is NOT NULL).
ALTER TABLE issues
    ADD COLUMN source_comment_id uuid,
    ADD CONSTRAINT issues_source_comment_fk FOREIGN KEY (org_id, source_comment_id)
        REFERENCES comments (org_id, id) ON DELETE SET NULL (source_comment_id);

CREATE INDEX issues_source_comment_idx ON issues (org_id, source_comment_id) WHERE source_comment_id IS NOT NULL;
