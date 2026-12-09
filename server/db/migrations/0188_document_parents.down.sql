-- Reverses 0188. The team, issue and cycle links are lost: those documents
-- stay and become org-level (visible to the whole org). Run it only where that
-- is acceptable. The project column is untouched.
DROP INDEX documents_cycle_idx;
DROP INDEX documents_issue_idx;
DROP INDEX documents_team_idx;
ALTER TABLE documents
    DROP CONSTRAINT documents_one_parent,
    DROP CONSTRAINT documents_cycle_fk,
    DROP CONSTRAINT documents_issue_fk,
    DROP CONSTRAINT documents_team_fk,
    DROP COLUMN cycle_id,
    DROP COLUMN issue_id,
    DROP COLUMN team_id;
