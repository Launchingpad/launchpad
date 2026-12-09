-- LAUN-318 (docs/internal/decisions-T109-inbound-hooks.md): the generic inbound
-- webhook. One row is one hook of one team: POST /api/v1/hooks/{id} with the
-- secret in the X-Launchpad-Hook-Secret header makes an issue in the team.
--
-- Only the sha256 of the secret is stored (as the GitLab webhook token is,
-- T5): the check needs no plaintext, and the secret is shown once, at create
-- and at rotate. No sealed column, so no keyring.
--
-- team_id is a composite FK (org_id, team_id): a hook cannot name another
-- org's team. A team delete cascades its hooks (they hold configuration only).
-- created_by is kept for display; a deleted user leaves the hook in place.
CREATE TABLE inbound_hooks (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id     uuid        NOT NULL,
    name        text        NOT NULL,
    kind        text        NOT NULL DEFAULT 'generic',
    secret_hash bytea       NOT NULL,
    enabled     boolean     NOT NULL DEFAULT true,
    created_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT inbound_hooks_name_len CHECK (char_length(name) BETWEEN 1 AND 100),
    CONSTRAINT inbound_hooks_kind_check CHECK (kind IN ('generic', 'sentry')),
    CONSTRAINT inbound_hooks_secret_hash_len CHECK (octet_length(secret_hash) = 32),
    CONSTRAINT inbound_hooks_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE
);

CREATE INDEX inbound_hooks_org_team_idx ON inbound_hooks (org_id, team_id);
