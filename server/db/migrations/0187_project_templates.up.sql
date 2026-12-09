-- LAUN-278 (docs/internal/decisions-T98-project-templates.md): project templates.
--
-- A template is DATA: starting values for a project (description, content,
-- emoji, status, lead, teams, labels, date offsets) plus preset milestones and
-- preset issues (one level of sub-issues). It grants nothing. Creating a
-- project with a template reads these rows; a project keeps no link back.
--
-- Scope: team_id NULL is an org template, a team id a team template (the scope
-- team is also one of the template's teams, kept by the service). Every
-- reference is a composite (org_id, x_id) key, so another org's row cannot be
-- named. A deleted status, lead, assignee, state or milestone clears that
-- value; a deleted team or label takes its rows with it.
CREATE TABLE project_templates (
    id                  uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id              uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id             uuid,
    name                text        NOT NULL,
    description         text        NOT NULL DEFAULT '',
    content             text        NOT NULL DEFAULT '',
    emoji               text,
    status_id           uuid,
    lead_id             uuid,
    start_offset_days   integer,
    target_offset_days  integer,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_templates_name_chk CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT project_templates_description_chk CHECK (char_length(description) <= 20000),
    CONSTRAINT project_templates_content_chk CHECK (char_length(content) <= 100000),
    CONSTRAINT project_templates_emoji_chk CHECK (emoji IS NULL OR (emoji <> '' AND octet_length(emoji) <= 32)),
    CONSTRAINT project_templates_start_chk CHECK (start_offset_days IS NULL OR start_offset_days BETWEEN 0 AND 3650),
    CONSTRAINT project_templates_target_chk CHECK (target_offset_days IS NULL OR target_offset_days BETWEEN 0 AND 3650),
    CONSTRAINT project_templates_order_chk CHECK (start_offset_days IS NULL OR target_offset_days IS NULL OR target_offset_days >= start_offset_days),
    CONSTRAINT project_templates_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT project_templates_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_templates_status_fk FOREIGN KEY (org_id, status_id)
        REFERENCES project_statuses (org_id, id) ON DELETE SET NULL (status_id),
    CONSTRAINT project_templates_lead_fk FOREIGN KEY (org_id, lead_id)
        REFERENCES org_members (org_id, user_id) ON DELETE SET NULL (lead_id)
);

-- A name is unique in its scope, ignoring case.
CREATE UNIQUE INDEX project_templates_org_name_uq ON project_templates (org_id, lower(name)) WHERE team_id IS NULL;
CREATE UNIQUE INDEX project_templates_team_name_uq ON project_templates (org_id, team_id, lower(name)) WHERE team_id IS NOT NULL;
CREATE INDEX project_templates_team_idx ON project_templates (org_id, team_id);

CREATE TABLE project_template_teams (
    org_id      uuid NOT NULL,
    template_id uuid NOT NULL,
    team_id     uuid NOT NULL,
    PRIMARY KEY (template_id, team_id),
    CONSTRAINT project_template_teams_uq UNIQUE (org_id, template_id, team_id),
    CONSTRAINT project_template_teams_template_fk FOREIGN KEY (org_id, template_id)
        REFERENCES project_templates (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_template_teams_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE
);

CREATE INDEX project_template_teams_team_idx ON project_template_teams (org_id, team_id);

CREATE TABLE project_template_labels (
    org_id      uuid NOT NULL,
    template_id uuid NOT NULL,
    label_id    uuid NOT NULL,
    PRIMARY KEY (template_id, label_id),
    CONSTRAINT project_template_labels_template_fk FOREIGN KEY (org_id, template_id)
        REFERENCES project_templates (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_template_labels_label_fk FOREIGN KEY (org_id, label_id)
        REFERENCES project_labels (org_id, id) ON DELETE CASCADE
);

CREATE INDEX project_template_labels_label_idx ON project_template_labels (org_id, label_id);

CREATE TABLE project_template_milestones (
    id                 uuid    PRIMARY KEY DEFAULT uuidv7(),
    org_id             uuid    NOT NULL,
    template_id        uuid    NOT NULL,
    position           integer NOT NULL,
    name               text    NOT NULL,
    description        text    NOT NULL DEFAULT '',
    target_offset_days integer,
    CONSTRAINT project_template_milestones_name_chk CHECK (char_length(name) BETWEEN 1 AND 255),
    CONSTRAINT project_template_milestones_description_chk CHECK (char_length(description) <= 20000),
    CONSTRAINT project_template_milestones_target_chk CHECK (target_offset_days IS NULL OR target_offset_days BETWEEN 0 AND 3650),
    CONSTRAINT project_template_milestones_uq UNIQUE (org_id, template_id, id),
    CONSTRAINT project_template_milestones_pos_uq UNIQUE (template_id, position),
    CONSTRAINT project_template_milestones_template_fk FOREIGN KEY (org_id, template_id)
        REFERENCES project_templates (org_id, id) ON DELETE CASCADE
);

-- A preset issue. team_id is one of the template's teams (the key below). A
-- sub-issue names its parent; the service keeps it to one level. The state is
-- a state of the issue's team.
CREATE TABLE project_template_issues (
    id              uuid     PRIMARY KEY DEFAULT uuidv7(),
    org_id          uuid     NOT NULL,
    template_id     uuid     NOT NULL,
    team_id         uuid     NOT NULL,
    parent_id       uuid,
    milestone_id    uuid,
    position        integer  NOT NULL,
    title           text     NOT NULL,
    description     text     NOT NULL DEFAULT '',
    priority        smallint,
    estimate        integer,
    state_id        uuid,
    assignee_id     uuid,
    due_offset_days integer,
    CONSTRAINT project_template_issues_title_chk CHECK (char_length(title) BETWEEN 1 AND 500),
    CONSTRAINT project_template_issues_description_chk CHECK (char_length(description) <= 20000),
    CONSTRAINT project_template_issues_priority_chk CHECK (priority IS NULL OR priority BETWEEN 0 AND 4),
    CONSTRAINT project_template_issues_estimate_chk CHECK (estimate IS NULL OR estimate BETWEEN 0 AND 1000),
    CONSTRAINT project_template_issues_due_chk CHECK (due_offset_days IS NULL OR due_offset_days BETWEEN 0 AND 3650),
    CONSTRAINT project_template_issues_not_own_parent CHECK (parent_id IS DISTINCT FROM id),
    CONSTRAINT project_template_issues_uq UNIQUE (org_id, template_id, id),
    CONSTRAINT project_template_issues_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT project_template_issues_pos_uq UNIQUE (template_id, position),
    CONSTRAINT project_template_issues_template_fk FOREIGN KEY (org_id, template_id)
        REFERENCES project_templates (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_template_issues_team_fk FOREIGN KEY (org_id, template_id, team_id)
        REFERENCES project_template_teams (org_id, template_id, team_id) ON DELETE CASCADE,
    CONSTRAINT project_template_issues_parent_fk FOREIGN KEY (org_id, template_id, parent_id)
        REFERENCES project_template_issues (org_id, template_id, id) ON DELETE CASCADE,
    CONSTRAINT project_template_issues_milestone_fk FOREIGN KEY (org_id, template_id, milestone_id)
        REFERENCES project_template_milestones (org_id, template_id, id) ON DELETE SET NULL (milestone_id),
    CONSTRAINT project_template_issues_state_fk FOREIGN KEY (team_id, state_id)
        REFERENCES workflow_states (team_id, id) ON DELETE SET NULL (state_id),
    CONSTRAINT project_template_issues_assignee_fk FOREIGN KEY (org_id, assignee_id)
        REFERENCES org_members (org_id, user_id) ON DELETE SET NULL (assignee_id)
);

CREATE INDEX project_template_issues_team_idx ON project_template_issues (org_id, team_id);

CREATE TABLE project_template_issue_labels (
    org_id   uuid NOT NULL,
    issue_id uuid NOT NULL,
    label_id uuid NOT NULL,
    PRIMARY KEY (issue_id, label_id),
    CONSTRAINT project_template_issue_labels_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES project_template_issues (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_template_issue_labels_label_fk FOREIGN KEY (org_id, label_id)
        REFERENCES labels (org_id, id) ON DELETE CASCADE
);

CREATE INDEX project_template_issue_labels_label_idx ON project_template_issue_labels (org_id, label_id);
