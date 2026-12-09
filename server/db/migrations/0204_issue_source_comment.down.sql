-- LAUN-261: reverses 0204. The created-from-comment links are lost.
DROP INDEX issues_source_comment_idx;
ALTER TABLE issues DROP CONSTRAINT issues_source_comment_fk, DROP COLUMN source_comment_id;
