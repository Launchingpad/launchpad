-- 0181_outbound_webhooks: LAUN-312 (decisions-T90-outbound-webhooks.md). An org
-- admin registers a URL that receives signed change-feed events of ONE team.
-- The URL and the signing secrets are sealed with the webhook keyring and
-- never read back. The delivery table is the outbox and the delivery log: ids,
-- states, counts, HTTP status and fixed words, never a body.
-- This number merges after the migrations 0054 to 0076 of other open merge requests.

CREATE TABLE outbound_webhooks (
    id                uuid        NOT NULL PRIMARY KEY DEFAULT uuidv7(),
    org_id            uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id           uuid        NOT NULL,
    name              text        NOT NULL,
    -- The host name alone, for the admin page. Not secret.
    host              text        NOT NULL,
    -- AES-256-GCM blobs (nonce || ciphertext || tag): the URL, the signing
    -- secret, and the previous secret during a rotation overlap.
    url_enc           bytea       NOT NULL,
    secret_enc        bytea       NOT NULL,
    secret_prev_enc   bytea,
    secret_prev_until timestamptz,
    -- The additional data of the blobs: 'owh.<org id>.<id>'. Checked in code.
    seal_scope        text        NOT NULL,
    -- Resource types delivered (the part of the event type before the dot).
    resources         text[]      NOT NULL DEFAULT ARRAY['issue', 'comment', 'relation', 'attachment', 'reaction',
                                  'project', 'project_update', 'milestone', 'document', 'cycle']::text[],
    enabled           boolean     NOT NULL DEFAULT true,
    -- The result of the last real or test delivery. A fixed word, never a reply body.
    last_ok_at        timestamptz,
    last_status       integer,
    last_error        text,
    updated_by        uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT outbound_webhooks_org_id_key UNIQUE (org_id, id),
    -- No cascade: a team that has webhooks is 409 team_in_use (T38 #10).
    CONSTRAINT outbound_webhooks_team_fk FOREIGN KEY (org_id, team_id) REFERENCES teams (org_id, id),
    CONSTRAINT outbound_webhooks_name_check CHECK (char_length(name) BETWEEN 1 AND 40),
    CONSTRAINT outbound_webhooks_host_check CHECK (char_length(host) BETWEEN 1 AND 255),
    CONSTRAINT outbound_webhooks_url_blob_check CHECK (octet_length(url_enc) BETWEEN 29 AND 2048),
    CONSTRAINT outbound_webhooks_secret_blob_check CHECK (octet_length(secret_enc) BETWEEN 29 AND 512),
    CONSTRAINT outbound_webhooks_prev_check CHECK ((secret_prev_enc IS NULL) = (secret_prev_until IS NULL)),
    CONSTRAINT outbound_webhooks_prev_blob_check CHECK (secret_prev_enc IS NULL OR octet_length(secret_prev_enc) BETWEEN 29 AND 512),
    CONSTRAINT outbound_webhooks_resources_check CHECK (resources <@ ARRAY['issue', 'comment', 'relation', 'attachment',
        'reaction', 'project', 'project_update', 'milestone', 'document', 'cycle']::text[]),
    CONSTRAINT outbound_webhooks_error_check CHECK (last_error IS NULL OR last_error IN (
        'chat_rejected', 'chat_gone', 'chat_rate_limited', 'chat_unavailable',
        'chat_unreachable', 'chat_blocked', 'chat_redirect', 'chat_unreadable'))
);
CREATE UNIQUE INDEX outbound_webhooks_name_idx ON outbound_webhooks (org_id, lower(name));
CREATE INDEX outbound_webhooks_team_idx ON outbound_webhooks (org_id, team_id);

-- One row per delivery per webhook: the outbox and the log.
CREATE TABLE outbound_webhook_deliveries (
    id              uuid        NOT NULL PRIMARY KEY DEFAULT uuidv7(),
    org_id          uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    webhook_id      uuid        NOT NULL,
    event_seq       bigint      NOT NULL,
    event_type      text        NOT NULL,
    state           text        NOT NULL DEFAULT 'pending',
    skip_reason     text,
    attempts        integer     NOT NULL DEFAULT 0,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_status     integer,
    last_error      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    sent_at         timestamptz,
    CONSTRAINT outbound_webhook_deliveries_event_key UNIQUE (webhook_id, event_seq),
    CONSTRAINT outbound_webhook_deliveries_webhook_fk FOREIGN KEY (org_id, webhook_id)
        REFERENCES outbound_webhooks (org_id, id) ON DELETE CASCADE,
    CONSTRAINT outbound_webhook_deliveries_state_check CHECK (state IN ('pending', 'sending', 'sent', 'skipped', 'dead')),
    CONSTRAINT outbound_webhook_deliveries_type_check CHECK (char_length(event_type) BETWEEN 1 AND 64),
    CONSTRAINT outbound_webhook_deliveries_skip_check CHECK (skip_reason IS NULL OR skip_reason IN (
        'disabled', 'not_selected', 'unreadable', 'rate_cap', 'expired', 'gone')),
    CONSTRAINT outbound_webhook_deliveries_error_check CHECK (last_error IS NULL OR last_error IN (
        'chat_rejected', 'chat_gone', 'chat_rate_limited', 'chat_unavailable',
        'chat_unreachable', 'chat_blocked', 'chat_redirect', 'chat_unreadable')),
    CONSTRAINT outbound_webhook_deliveries_sent_check CHECK (state <> 'sent' OR sent_at IS NOT NULL)
);
CREATE INDEX outbound_webhook_deliveries_due_idx ON outbound_webhook_deliveries (next_attempt_at) WHERE state = 'pending';
CREATE INDEX outbound_webhook_deliveries_sent_idx ON outbound_webhook_deliveries (webhook_id, sent_at) WHERE state = 'sent';
CREATE INDEX outbound_webhook_deliveries_log_idx ON outbound_webhook_deliveries (webhook_id, created_at DESC, id DESC);
CREATE INDEX outbound_webhook_deliveries_created_idx ON outbound_webhook_deliveries (created_at);

-- Where the dispatcher stopped in each org's change feed. Its own cursor, so a
-- slow or broken webhook never holds back notifications (and the other way round).
CREATE TABLE webhook_cursors (
    org_id     uuid        NOT NULL PRIMARY KEY REFERENCES orgs (id) ON DELETE CASCADE,
    last_seq   bigint      NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
