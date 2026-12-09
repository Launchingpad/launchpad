-- Reverses 0212. The initiative link is lost: those documents stay and become
-- org-level (visible to the whole org, even when the initiative had a lead
-- team). Run it only where that is acceptable. The other parents are untouched.
DROP INDEX documents_initiative_idx;
ALTER TABLE documents
    DROP CONSTRAINT documents_one_parent,
    DROP CONSTRAINT documents_initiative_fk,
    DROP COLUMN initiative_id,
    ADD CONSTRAINT documents_one_parent CHECK (num_nonnulls(project_id, team_id, issue_id, cycle_id) <= 1);
