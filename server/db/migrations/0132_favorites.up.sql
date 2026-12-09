-- Number note: origin/develop ended at 0106 and open MR branches held numbers up to 0130
-- when this was numbered 0132 (first 0051, then 0092). golang-migrate skips a version
-- below the database's current one, so a number must be above develop's head at merge:
-- renumber at merge if develop has moved past it.
-- LAUN-252 (docs/internal/decisions-T53-favorites.md): a member's favourites,
-- the shortcuts in the sidebar. One row is one member's one favourite in one
-- org: a project or a team. The table is per-user and private: no event.
--
-- Exactly the column of the kind is set (CHECK). A member has each target once
-- (partial unique indexes). Every FK is composite (org_id, x_id): a favourite
-- cannot point at another org's row. A deleted project or team takes its
-- favourites with it; a member who leaves the org (or an agent that is
-- deleted) takes theirs. A favourite of a team the member can no longer see
-- stays in the table and is left out of the list (T20); it returns with the
-- access.
--
-- position is the member's own manual order (0, 1, 2, ...); ties (a gap left
-- by a delete) are read in created_at order, never by id.
CREATE TABLE favorites (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id     uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL,
    kind       text        NOT NULL,
    project_id uuid,
    team_id    uuid,
    position   integer     NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT favorites_kind CHECK (
        (kind = 'project' AND project_id IS NOT NULL AND team_id IS NULL)
        OR (kind = 'team' AND team_id IS NOT NULL AND project_id IS NULL)),
    CONSTRAINT favorites_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT favorites_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT favorites_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT favorites_org_id_id_key UNIQUE (org_id, id)
);

CREATE UNIQUE INDEX favorites_project_uq ON favorites (org_id, user_id, project_id) WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX favorites_team_uq ON favorites (org_id, user_id, team_id) WHERE team_id IS NOT NULL;
-- The member's list, in order; also serves the member FK.
CREATE INDEX favorites_member_idx ON favorites (org_id, user_id, position, created_at);
-- The target FKs cascade on delete.
CREATE INDEX favorites_project_idx ON favorites (org_id, project_id) WHERE project_id IS NOT NULL;
CREATE INDEX favorites_team_idx ON favorites (org_id, team_id) WHERE team_id IS NOT NULL;
