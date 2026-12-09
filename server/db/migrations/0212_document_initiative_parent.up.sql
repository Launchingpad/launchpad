-- LAUN-382 (docs/internal/decisions-T135-document-initiative-parent.md): a
-- document may belong to an initiative, as well as a project, a team, an issue
-- or a cycle (T100). At most one parent column is set (CHECK widened).
--
-- The FK is composite (org_id, initiative_id), so a document cannot point at
-- another org's initiative. NO ACTION on purpose: SET NULL would publish a
-- document of a team-led initiative to the whole org, and CASCADE would delete
-- text T99 #11 says an initiative delete never touches. The service answers 409
-- before the delete while a document hangs on the initiative.
ALTER TABLE documents
    ADD COLUMN initiative_id uuid,
    ADD CONSTRAINT documents_initiative_fk FOREIGN KEY (org_id, initiative_id) REFERENCES initiatives (org_id, id),
    DROP CONSTRAINT documents_one_parent,
    ADD CONSTRAINT documents_one_parent CHECK (num_nonnulls(project_id, team_id, issue_id, cycle_id, initiative_id) <= 1);

CREATE INDEX documents_initiative_idx ON documents (org_id, initiative_id) WHERE initiative_id IS NOT NULL;
