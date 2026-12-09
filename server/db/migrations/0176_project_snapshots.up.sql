-- LAUN-306 (docs/internal/decisions-T84-project-graph.md): a daily snapshot
-- of a project's issues, per team of the issues, so the project graph can
-- show scope, started and completed over time and scope that left.
--
-- Per team because a viewer counts only issues of teams they see (T20 #37);
-- the API sums the rows of the viewer's teams. Points count an issue's
-- estimate, or 1 when it has none.
CREATE TABLE project_snapshots (
    id               uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id           uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    project_id       uuid        NOT NULL,
    team_id          uuid        NOT NULL,
    snapshot_date    date        NOT NULL,
    scope_count      integer     NOT NULL DEFAULT 0,
    started_count    integer     NOT NULL DEFAULT 0,
    completed_count  integer     NOT NULL DEFAULT 0,
    canceled_count   integer     NOT NULL DEFAULT 0,
    scope_points     bigint      NOT NULL DEFAULT 0,
    started_points   bigint      NOT NULL DEFAULT 0,
    completed_points bigint      NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_snapshots_counts_check CHECK (
        scope_count >= 0 AND started_count >= 0 AND completed_count >= 0 AND canceled_count >= 0
        AND scope_points >= 0 AND started_points >= 0 AND completed_points >= 0),
    CONSTRAINT project_snapshots_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_snapshots_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_snapshots_day_key UNIQUE (project_id, team_id, snapshot_date)
);

CREATE INDEX project_snapshots_org_project_idx ON project_snapshots (org_id, project_id, snapshot_date);
