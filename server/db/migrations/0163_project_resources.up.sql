-- LAUN-276 (docs/internal/decisions-T69-project-resources.md): external links
-- on a project (a design, a spec in another tool, a dashboard). A small ordered
-- list per project: a label and an http(s) URL. The server only stores them; it
-- never fetches one.
--
-- The composite FK (org_id, project_id) keeps a row in its project's org, and a
-- project delete cascades the rows. created_by is a plain user FK that nulls
-- when the user is deleted (a link outlives its author). The URL is checked by
-- the service (tracker.validateLinkURL); the CHECKs here are the backstops:
-- label 1 to 100 characters, URL 1 to 2048 bytes, an http(s) scheme.
-- The cap per project (20) is checked by the service under a project row lock.
CREATE TABLE project_resources (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    project_id  uuid        NOT NULL,
    label       text        NOT NULL,
    url         text        NOT NULL,
    sort_order  integer     NOT NULL,
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_resources_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT project_resources_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_resources_label_len CHECK (char_length(label) BETWEEN 1 AND 100),
    CONSTRAINT project_resources_url_len CHECK (octet_length(url) BETWEEN 1 AND 2048),
    CONSTRAINT project_resources_url_scheme CHECK (url ~* '^https?://')
);
CREATE INDEX project_resources_project_idx ON project_resources (org_id, project_id, sort_order);
