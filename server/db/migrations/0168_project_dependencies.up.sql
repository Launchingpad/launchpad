-- LAUN-274 (docs/internal/decisions-T76-project-dependencies.md): a project
-- can block another project. One row is one edge "blocker blocks blocked".
--
-- Both FKs are composite (org_id, x_id): an edge cannot join two orgs. A
-- project delete cascades its edges (T26). A user who is deleted leaves the
-- edge with no creator. The CHECK refuses a self link; the unique index on the
-- unordered pair refuses a duplicate in either direction (the reverse edge
-- would be a loop anyway). Longer loops are refused by the server, under an
-- org lock, because a CHECK cannot see other rows.
CREATE TABLE project_dependencies (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id     uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    blocker_id uuid        NOT NULL,
    blocked_id uuid        NOT NULL,
    created_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_dependencies_not_self CHECK (blocker_id <> blocked_id),
    CONSTRAINT project_dependencies_blocker_fk FOREIGN KEY (org_id, blocker_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_dependencies_blocked_fk FOREIGN KEY (org_id, blocked_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX project_dependencies_pair_key
    ON project_dependencies (LEAST(blocker_id, blocked_id), GREATEST(blocker_id, blocked_id));
CREATE INDEX project_dependencies_blocker_idx ON project_dependencies (org_id, blocker_id);
CREATE INDEX project_dependencies_blocked_idx ON project_dependencies (org_id, blocked_id);
CREATE INDEX project_dependencies_created_by_idx ON project_dependencies (created_by) WHERE created_by IS NOT NULL;
