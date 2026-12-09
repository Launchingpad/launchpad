-- LAUN-269 (docs/internal/decisions-T77-cycle-calendar-feed.md): the secret
-- URL of a member's cycle calendar feed (.ics). One row is one member's feed in
-- one org. The token is the credential: only its sha256 is stored, it is shown
-- once when it is made, and a new one replaces the old (rotate) or the row is
-- deleted (revoke). The row holds no address, no User-Agent and no fetch time.
--
-- The FK is composite (org_id, user_id) to org_members: a member who leaves the
-- org, or an agent or user that is deleted, takes the feed with them.
CREATE TABLE calendar_feeds (
    id         uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id     uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL,
    token_hash bytea       NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT calendar_feeds_hash_len CHECK (octet_length(token_hash) = 32),
    CONSTRAINT calendar_feeds_hash_key UNIQUE (token_hash),
    CONSTRAINT calendar_feeds_member_key UNIQUE (org_id, user_id),
    CONSTRAINT calendar_feeds_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);
