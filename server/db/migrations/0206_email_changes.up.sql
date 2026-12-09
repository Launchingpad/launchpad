-- LAUN-298 (docs/internal/decisions-T88-profile-email-leave.md): a pending
-- change of a person's login email. Renumbered from 0075 to 0206 on the
-- develop merge (0205 was the head).
--
-- One row per request. The change needs BOTH the code sent to the new address
-- (code_salt, code_hash: HMAC-SHA256(AUTH_OTP_PEPPER, salt || code), the login
-- code design) AND the approval from the link sent to the old address
-- (old_token_hash: sha256 of 256 random bits, the invite design). Neither the
-- code nor the token is stored in clear. A partial unique index allows ONE open
-- row per user. The row goes with the user.
CREATE TABLE email_changes (
    id                   uuid        PRIMARY KEY DEFAULT uuidv7(),
    user_id              uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    new_email            text,
    code_salt            bytea       NOT NULL,
    code_hash            bytea       NOT NULL,
    old_token_hash       bytea       NOT NULL,
    attempts             integer     NOT NULL DEFAULT 0,
    created_at           timestamptz NOT NULL DEFAULT now(),
    expires_at           timestamptz NOT NULL,
    new_confirmed_at     timestamptz,
    confirmed_session_id uuid,
    old_approved_at      timestamptz,
    closed_at            timestamptz,
    outcome              text,
    -- The typed address is kept only while the change is open: closing a row clears
    -- it, and rows older than a day are deleted (emailchange.Service.Purge).
    CONSTRAINT email_changes_email_form CHECK (new_email IS NULL
        OR (new_email = lower(new_email) AND octet_length(new_email) BETWEEN 3 AND 254)),
    CONSTRAINT email_changes_open_has_email CHECK (closed_at IS NOT NULL OR new_email IS NOT NULL),
    CONSTRAINT email_changes_salt_len CHECK (octet_length(code_salt) = 16),
    CONSTRAINT email_changes_hash_len CHECK (octet_length(code_hash) = 32),
    CONSTRAINT email_changes_token_len CHECK (octet_length(old_token_hash) = 32),
    CONSTRAINT email_changes_attempts_check CHECK (attempts >= 0),
    CONSTRAINT email_changes_expiry_check CHECK (expires_at > created_at),
    CONSTRAINT email_changes_outcome_check CHECK (
        (closed_at IS NULL AND outcome IS NULL)
        OR (closed_at IS NOT NULL AND outcome IN ('applied', 'cancelled', 'replaced', 'conflict'))
    )
);

CREATE UNIQUE INDEX email_changes_one_open_uq ON email_changes (user_id) WHERE closed_at IS NULL;
CREATE UNIQUE INDEX email_changes_old_token_uq ON email_changes (old_token_hash);
CREATE INDEX email_changes_user_created_idx ON email_changes (user_id, created_at DESC);
