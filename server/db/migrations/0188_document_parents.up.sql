-- LAUN-302 (docs/internal/decisions-T100-document-parents.md): a document may
-- belong to a team, an issue or a cycle, as well as a project.
--
-- At most one parent column is set (CHECK); none set is an org-level document.
-- Every FK is composite (org_id, x_id), so a document cannot point at another
-- org's row. An issue delete cascades its documents (they were written about
-- that issue; SET NULL would publish them org-wide). A team and a cycle use NO
-- ACTION: the service refuses their delete (409) while a document hangs on them.
-- The project FK is unchanged (SET NULL: a project delete detaches).
ALTER TABLE documents
    ADD COLUMN team_id  uuid,
    ADD COLUMN issue_id uuid,
    ADD COLUMN cycle_id uuid,
    ADD CONSTRAINT documents_team_fk  FOREIGN KEY (org_id, team_id)  REFERENCES teams (org_id, id),
    ADD CONSTRAINT documents_issue_fk FOREIGN KEY (org_id, issue_id) REFERENCES issues (org_id, id) ON DELETE CASCADE,
    ADD CONSTRAINT documents_cycle_fk FOREIGN KEY (org_id, cycle_id) REFERENCES cycles (org_id, id),
    ADD CONSTRAINT documents_one_parent CHECK (num_nonnulls(project_id, team_id, issue_id, cycle_id) <= 1);

CREATE INDEX documents_team_idx  ON documents (org_id, team_id)  WHERE team_id IS NOT NULL;
CREATE INDEX documents_issue_idx ON documents (org_id, issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX documents_cycle_idx ON documents (org_id, cycle_id) WHERE cycle_id IS NOT NULL;
