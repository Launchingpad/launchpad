-- LAUN-321 (docs/internal/decisions-T89-audit-log.md): the audit log. The
-- number was kept free for this change (0054 to 0075 belong to open merge
-- requests; this change merges after them).
--
-- audit_log holds only actions that emit no change-feed event (sessions,
-- tokens, agents, invites, sign-ups, member removal, install level). The read
-- UNIONs it with an allowlist of events (decisions-T89 #4).
--
-- A row holds ids and fixed words: the CHECKs below refuse free text, so no
-- code path can store a name, an address, a secret or a count. There is no IP
-- and no User-Agent column. org_id NULL is an install-level row. actor_id has
-- no foreign key on purpose: the row outlives the user.
--
-- Append-only: a trigger refuses UPDATE and TRUNCATE, and DELETE unless the
-- transaction set launchpad.audit_prune = on (the retention job only) or the
-- delete is the cascade of an org delete (trigger depth above 1: the cascade
-- runs inside the foreign key's own trigger). No route deletes an org; the
-- cascade keeps a manual DELETE FROM orgs (the deploy smoke cleanup) working.
CREATE TABLE audit_log (
    id           uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id       uuid        REFERENCES orgs (id) ON DELETE CASCADE,
    action       text        NOT NULL,
    actor_id     uuid,
    via          text        NOT NULL,
    subject_type text,
    subject_id   uuid,
    detail       text,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT audit_log_action_check CHECK (action ~ '^[a-z][a-z0-9_.]{0,47}$'),
    CONSTRAINT audit_log_via_check CHECK (via ~ '^[a-z][a-z0-9_.]{0,47}$'),
    CONSTRAINT audit_log_subject_type_check CHECK (subject_type IS NULL OR subject_type ~ '^[a-z][a-z0-9_.]{0,47}$'),
    CONSTRAINT audit_log_detail_check CHECK (detail IS NULL OR detail ~ '^[a-z][a-z0-9_.]{0,47}$')
);

CREATE INDEX audit_log_org_time_idx ON audit_log (org_id, created_at DESC, id DESC);

CREATE FUNCTION audit_log_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' AND (current_setting('launchpad.audit_prune', true) = 'on' OR pg_trigger_depth() > 1) THEN
        RETURN OLD;
    END IF;
    RAISE EXCEPTION 'audit_log is append-only' USING ERRCODE = 'insufficient_privilege';
END;
$$;

CREATE TRIGGER audit_log_no_change BEFORE UPDATE OR DELETE ON audit_log
    FOR EACH ROW EXECUTE FUNCTION audit_log_guard();
CREATE TRIGGER audit_log_no_truncate BEFORE TRUNCATE ON audit_log
    FOR EACH STATEMENT EXECUTE FUNCTION audit_log_guard();

-- The retention of an org's audit log. No row: the default of 365 days. A
-- LOWER value waits 7 days (pending_days, pending_effective_at): the read and
-- the prune keep the old value until then (decisions-T89 #15). A higher value
-- applies at once.
CREATE TABLE audit_settings (
    org_id              uuid        PRIMARY KEY REFERENCES orgs (id) ON DELETE CASCADE,
    retention_days      integer     NOT NULL CHECK (retention_days BETWEEN 30 AND 3650),
    pending_days        integer     CHECK (pending_days BETWEEN 30 AND 3650),
    pending_effective_at timestamptz,
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT audit_settings_pending_pair CHECK ((pending_days IS NULL) = (pending_effective_at IS NULL))
);

-- The audit read takes these feed types from events (decisions-T89 #4). The
-- partial index serves it; the list is the same as in db/queries/audit.sql.
CREATE INDEX events_audit_idx ON events (org_id, created_at DESC, seq DESC)
    WHERE type IN ('org.updated', 'team.created', 'team.updated', 'team.deleted',
                   'member.access_changed', 'chat_service.updated', 'push.updated',
                   'agent_guidance.updated', 'git_identity.removed');
