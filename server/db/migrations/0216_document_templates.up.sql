-- LAUN-383 (docs/internal/decisions-T144-document-templates.md): document templates.
--
-- A template is DATA: a name, a title and a body that the create-document dialog
-- starts from, and that POST /documents applies to an empty body. It grants
-- nothing. team_id NULL is an org template (every member reads it); a team_id
-- is a team template (read by the members who see that team, T20). A deleted
-- team takes its templates with it. The reference is a composite FK on org_id,
-- so another org's team cannot be named.
CREATE TABLE document_templates (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id     uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id    uuid,
    name       text        NOT NULL,
    title      text        NOT NULL DEFAULT '',
    content    text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT document_templates_name_chk CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT document_templates_title_chk CHECK (char_length(title) <= 255),
    CONSTRAINT document_templates_content_chk CHECK (char_length(content) <= 20000),
    CONSTRAINT document_templates_org_id_uq UNIQUE (org_id, id),
    CONSTRAINT document_templates_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE
);

-- A name is unique in its scope, ignoring case.
CREATE UNIQUE INDEX document_templates_org_name_uq ON document_templates (org_id, lower(name)) WHERE team_id IS NULL;
CREATE UNIQUE INDEX document_templates_team_name_uq ON document_templates (org_id, team_id, lower(name)) WHERE team_id IS NOT NULL;
CREATE INDEX document_templates_team_idx ON document_templates (org_id, team_id);
