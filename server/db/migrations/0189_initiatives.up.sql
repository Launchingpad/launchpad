-- LAUN-271 (docs/internal/decisions-T99-initiatives.md): initiatives group
-- projects under a goal (Linear's roadmap level). Merge order: develop ends at
-- 0070. The numbers 0071 to 0083 belong to other open merge requests, so this
-- migration must merge AFTER all of them, or be renumbered at merge time (up,
-- down, decisions-T99, db/schema.sql, and `make sqlc schema`). Never auto-merge.
--
-- team_id is the lead team and the T20 access boundary: an initiative with no
-- team is org-level; otherwise a member who cannot see the team cannot see the
-- initiative. The FK is NO ACTION on purpose: SET NULL would turn a restricted
-- initiative into an org-wide one when its team is deleted (the service answers
-- 409 team_in_use first). parent_id is reserved for sub-initiatives (LAUN-273);
-- nothing reads or writes it yet.
ALTER TABLE orgs ADD COLUMN initiatives_enabled boolean NOT NULL DEFAULT false;

CREATE TABLE initiatives (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id       uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    name         text        NOT NULL,
    description  text        NOT NULL DEFAULT '',
    content      text        NOT NULL DEFAULT '',
    status       text        NOT NULL DEFAULT 'planned',
    priority     smallint,
    owner_id     uuid        REFERENCES users (id) ON DELETE SET NULL,
    team_id      uuid,
    target_date  date,
    emoji        text,
    parent_id    uuid,
    version      integer     NOT NULL DEFAULT 1,
    archived_at  timestamptz,
    created_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT initiatives_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT initiatives_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id),
    CONSTRAINT initiatives_parent_fk FOREIGN KEY (org_id, parent_id)
        REFERENCES initiatives (org_id, id) ON DELETE SET NULL (parent_id),
    CONSTRAINT initiatives_name_len CHECK (char_length(name) BETWEEN 1 AND 255),
    CONSTRAINT initiatives_status_check CHECK (status IN ('proposed', 'planned', 'active', 'completed', 'canceled')),
    CONSTRAINT initiatives_priority_check CHECK (priority IS NULL OR priority BETWEEN 1 AND 4),
    CONSTRAINT initiatives_emoji_check CHECK (emoji IS NULL OR (emoji <> '' AND octet_length(emoji) <= 32)),
    CONSTRAINT initiatives_version_check CHECK (version >= 1),
    CONSTRAINT initiatives_not_own_parent CHECK (parent_id IS DISTINCT FROM id)
);
CREATE INDEX initiatives_org_updated_idx ON initiatives (org_id, updated_at DESC, id DESC);
CREATE INDEX initiatives_team_idx ON initiatives (org_id, team_id) WHERE team_id IS NOT NULL;
CREATE INDEX initiatives_owner_idx ON initiatives (org_id, owner_id) WHERE owner_id IS NOT NULL;
CREATE INDEX initiatives_parent_idx ON initiatives (org_id, parent_id) WHERE parent_id IS NOT NULL;

-- A project may sit in many initiatives. A project delete or an initiative
-- delete removes the link only.
CREATE TABLE initiative_projects (
    org_id         uuid        NOT NULL,
    initiative_id  uuid        NOT NULL,
    project_id     uuid        NOT NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (initiative_id, project_id),
    CONSTRAINT initiative_projects_initiative_fk FOREIGN KEY (org_id, initiative_id)
        REFERENCES initiatives (org_id, id) ON DELETE CASCADE,
    CONSTRAINT initiative_projects_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE
);
CREATE INDEX initiative_projects_project_idx ON initiative_projects (org_id, project_id);

-- Labels are the org-wide project labels (decisions-T28).
CREATE TABLE initiative_label_assignments (
    org_id         uuid NOT NULL,
    initiative_id  uuid NOT NULL,
    label_id       uuid NOT NULL,
    PRIMARY KEY (initiative_id, label_id),
    CONSTRAINT initiative_label_assignments_initiative_fk FOREIGN KEY (org_id, initiative_id)
        REFERENCES initiatives (org_id, id) ON DELETE CASCADE,
    CONSTRAINT initiative_label_assignments_label_fk FOREIGN KEY (org_id, label_id)
        REFERENCES project_labels (org_id, id) ON DELETE CASCADE
);
CREATE INDEX initiative_label_assignments_label_idx ON initiative_label_assignments (org_id, label_id);

-- Resources: an external link (the server never fetches it) or a document.
-- Exactly one of url and document_id is set. The service checks the URL and the
-- label (decisions-T99 #22); the CHECKs are the backstops. The cap of 20 per
-- initiative is checked by the service under the initiative row lock.
CREATE TABLE initiative_resources (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id         uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    initiative_id  uuid        NOT NULL,
    label          text        NOT NULL,
    url            text,
    document_id    uuid,
    created_by     uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT initiative_resources_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT initiative_resources_initiative_fk FOREIGN KEY (org_id, initiative_id)
        REFERENCES initiatives (org_id, id) ON DELETE CASCADE,
    CONSTRAINT initiative_resources_document_fk FOREIGN KEY (org_id, document_id)
        REFERENCES documents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT initiative_resources_one_target CHECK (num_nonnulls(url, document_id) = 1),
    CONSTRAINT initiative_resources_label_len CHECK (char_length(label) BETWEEN 1 AND 100),
    CONSTRAINT initiative_resources_url_check CHECK (url IS NULL OR (octet_length(url) BETWEEN 1 AND 2048 AND url ~* '^https?://'))
);
CREATE INDEX initiative_resources_initiative_idx ON initiative_resources (org_id, initiative_id, created_at, id);
CREATE INDEX initiative_resources_document_idx ON initiative_resources (org_id, document_id) WHERE document_id IS NOT NULL;
