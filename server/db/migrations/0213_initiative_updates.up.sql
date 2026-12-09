-- LAUN-272 (docs/internal/decisions-T136-initiative-updates.md): a status post
-- on an initiative with a health word, as project_updates (0028, 0162). The FK
-- is composite (org_id, initiative_id) and cascades: an initiative delete
-- removes its updates. author_id is SET NULL on a user delete (the member
-- removal clears it by hand, as for a project update). The initiative's own
-- health is NOT stored: it is read from the latest row of this table.
CREATE TABLE initiative_updates (
    id                    uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id                uuid        NOT NULL,
    initiative_id         uuid        NOT NULL,
    author_id             uuid        REFERENCES users (id) ON DELETE SET NULL,
    health                text        NOT NULL,
    body                  text        NOT NULL DEFAULT '',
    created_at            timestamptz NOT NULL DEFAULT now(),
    edited_at             timestamptz,
    edited_health_changed boolean     NOT NULL DEFAULT false,
    CONSTRAINT initiative_updates_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT initiative_updates_initiative_fk FOREIGN KEY (org_id, initiative_id)
        REFERENCES initiatives (org_id, id) ON DELETE CASCADE,
    CONSTRAINT initiative_updates_health_check CHECK (health IN ('on_track', 'at_risk', 'off_track')),
    CONSTRAINT initiative_updates_body_len CHECK (char_length(body) <= 50000)
);
CREATE INDEX initiative_updates_initiative_idx ON initiative_updates (org_id, initiative_id, created_at DESC, id DESC);
CREATE INDEX initiative_updates_author_idx ON initiative_updates (author_id) WHERE author_id IS NOT NULL;
