-- LAUN-255 (docs/internal/decisions-T79-issue-templates.md): issue templates.
--
-- A template is DATA: a name and a set of defaults (title, description,
-- priority, estimate, assignee, project, state, labels) that a new issue takes
-- for every field the request leaves out. It grants nothing.
--
-- Scope: team_id NULL is an org template (no state, no team label: both belong
-- to one team); a team_id is a team template. is_default marks the ONE template
-- a team's create dialog starts from (team templates only, one per team).
-- Every reference is a composite FK on org_id, so another org's row cannot be
-- named. A deleted state, project or assignee clears that default; a deleted
-- team or label takes the template (or the label row) with it.
CREATE TABLE issue_templates (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id     uuid,
    name        text        NOT NULL,
    title       text        NOT NULL DEFAULT '',
    description text        NOT NULL DEFAULT '',
    priority    smallint,
    estimate    integer,
    assignee_id uuid,
    project_id  uuid,
    state_id    uuid,
    is_default  boolean     NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT issue_templates_name_chk CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT issue_templates_title_chk CHECK (char_length(title) <= 500),
    CONSTRAINT issue_templates_description_chk CHECK (char_length(description) <= 20000),
    CONSTRAINT issue_templates_priority_chk CHECK (priority IS NULL OR priority BETWEEN 0 AND 4),
    CONSTRAINT issue_templates_estimate_chk CHECK (estimate IS NULL OR estimate BETWEEN 0 AND 1000),
    CONSTRAINT issue_templates_team_only_chk CHECK (team_id IS NOT NULL OR (state_id IS NULL AND NOT is_default)),
    CONSTRAINT issue_templates_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT issue_templates_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT issue_templates_assignee_fk FOREIGN KEY (org_id, assignee_id)
        REFERENCES org_members (org_id, user_id) ON DELETE SET NULL (assignee_id),
    CONSTRAINT issue_templates_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE SET NULL (project_id),
    CONSTRAINT issue_templates_state_fk FOREIGN KEY (team_id, state_id)
        REFERENCES workflow_states (team_id, id) ON DELETE SET NULL (state_id)
);

-- A name is unique in its scope, ignoring case.
CREATE UNIQUE INDEX issue_templates_org_name_uq ON issue_templates (org_id, lower(name)) WHERE team_id IS NULL;
CREATE UNIQUE INDEX issue_templates_team_name_uq ON issue_templates (org_id, team_id, lower(name)) WHERE team_id IS NOT NULL;
-- At most one default per team.
CREATE UNIQUE INDEX issue_templates_default_uq ON issue_templates (org_id, team_id) WHERE is_default;
CREATE INDEX issue_templates_team_idx ON issue_templates (org_id, team_id);

CREATE TABLE issue_template_labels (
    org_id      uuid NOT NULL,
    template_id uuid NOT NULL,
    label_id    uuid NOT NULL,
    PRIMARY KEY (template_id, label_id),
    CONSTRAINT issue_template_labels_template_fk FOREIGN KEY (org_id, template_id)
        REFERENCES issue_templates (org_id, id) ON DELETE CASCADE,
    CONSTRAINT issue_template_labels_label_fk FOREIGN KEY (org_id, label_id)
        REFERENCES labels (org_id, id) ON DELETE CASCADE
);

CREATE INDEX issue_template_labels_label_idx ON issue_template_labels (org_id, label_id);
