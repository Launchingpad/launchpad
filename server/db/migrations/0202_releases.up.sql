-- LAUN-308 (decisions-T119-releases.md): release pipelines and releases.
-- One pipeline per team: its ordered stages are the rows of release_stages
-- (no pipeline row; the stage list is the pipeline). A stage may name a state
-- of the same team: when a release enters the stage, the issues linked to it
-- move to that state (forward only). A release is one version of a team,
-- in one stage, with linked issues of the same team.
CREATE TABLE release_stages (
    id              uuid        NOT NULL DEFAULT uuidv7(),
    org_id          uuid        NOT NULL,
    team_id         uuid        NOT NULL,
    name            text        NOT NULL,
    position        integer     NOT NULL,
    target_state_id uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT release_stages_pkey PRIMARY KEY (id),
    CONSTRAINT release_stages_team_id_id_key UNIQUE (team_id, id),
    CONSTRAINT release_stages_name_check CHECK (char_length(name) BETWEEN 1 AND 60),
    CONSTRAINT release_stages_position_check CHECK (position >= 0),
    -- Deferred: one PUT may reorder every stage. Names are unique per team in
    -- the service (a PUT holds the team lock), not here, so a PUT may swap two names.
    CONSTRAINT release_stages_team_position_key UNIQUE (team_id, position) DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT release_stages_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT release_stages_target_fk FOREIGN KEY (team_id, target_state_id)
        REFERENCES workflow_states (team_id, id)
);

CREATE INDEX release_stages_org_team_idx ON release_stages (org_id, team_id);

CREATE TABLE releases (
    id         uuid        NOT NULL DEFAULT uuidv7(),
    org_id     uuid        NOT NULL,
    team_id    uuid        NOT NULL,
    stage_id   uuid        NOT NULL,
    name       text        NOT NULL,
    version    text        NOT NULL,
    created_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT releases_pkey PRIMARY KEY (id),
    CONSTRAINT releases_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT releases_team_version_key UNIQUE (team_id, version),
    CONSTRAINT releases_name_check CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT releases_version_check CHECK (char_length(version) BETWEEN 1 AND 64),
    CONSTRAINT releases_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT releases_stage_fk FOREIGN KEY (team_id, stage_id)
        REFERENCES release_stages (team_id, id),
    CONSTRAINT releases_created_by_fk FOREIGN KEY (created_by)
        REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX releases_org_team_created_idx ON releases (org_id, team_id, created_at DESC, id);
CREATE INDEX releases_stage_idx ON releases (team_id, stage_id);

CREATE TABLE release_issues (
    org_id     uuid        NOT NULL,
    release_id uuid        NOT NULL,
    issue_id   uuid        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT release_issues_pkey PRIMARY KEY (release_id, issue_id),
    CONSTRAINT release_issues_release_fk FOREIGN KEY (org_id, release_id)
        REFERENCES releases (org_id, id) ON DELETE CASCADE,
    CONSTRAINT release_issues_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE
);

CREATE INDEX release_issues_issue_idx ON release_issues (org_id, issue_id);
