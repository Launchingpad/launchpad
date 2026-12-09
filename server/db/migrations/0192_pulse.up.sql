-- 0192_pulse: LAUN-296 (docs/internal/decisions-T87-pulse.md).
-- The org default cadence of the Pulse summary and its job mark; a private
-- per-user row of Pulse settings; a new notification kind, pulse_summary, that
-- has no issue and no project.
--
-- CHECK lists. Develop already carries 'reminder', 'project_follow' and
-- 'change_request' in notifications_kind_check (0177) and 'change_request' and
-- 'project_follow' in notification_settings_event_check (0190, 0191). This
-- migration adds ONLY 'pulse_summary', to the two kind lists, by rewriting the
-- LIVE constraint (only when the word is missing), so every kind another
-- migration added stays. A LATER migration that rewrites these constraints
-- MUST keep 'reminder' and 'pulse_summary'.

ALTER TABLE orgs
    ADD COLUMN pulse_default_cadence text NOT NULL DEFAULT 'never',
    ADD COLUMN pulse_last_due_at     timestamptz,
    ADD CONSTRAINT orgs_pulse_default_cadence_check CHECK (pulse_default_cadence IN ('never', 'weekdays', 'mondays'));

CREATE TABLE pulse_preferences (
    org_id     uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    cadence    text,
    sidebar    text        NOT NULL DEFAULT 'always',
    seen_at    timestamptz,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id),
    CONSTRAINT pulse_preferences_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT pulse_preferences_cadence_check CHECK (cadence IS NULL OR cadence IN ('never', 'weekdays', 'mondays')),
    CONSTRAINT pulse_preferences_sidebar_check CHECK (sidebar IN ('always', 'badge', 'never'))
);

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notifications'::regclass AND conname = 'notifications_kind_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'notifications CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''pulse_summary''' IN def) = 0 THEN
        ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
        EXECUTE 'ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check '
             || regexp_replace(def, '::text\]\)', '::text, ''pulse_summary''::text])');
    END IF;
END $$;

-- notifications_kind_target (0177) is kept: pulse_summary has no project_id and
-- is not in the project kinds, so (false) = (false).
ALTER TABLE notifications
    DROP CONSTRAINT notifications_one_target,
    ADD CONSTRAINT notifications_one_target CHECK (
        (kind = 'reminder' AND num_nonnulls(issue_id, project_id, document_id) = 1)
        OR (kind = 'pulse_summary' AND issue_id IS NULL AND project_id IS NULL AND document_id IS NULL)
        OR (kind NOT IN ('reminder', 'pulse_summary') AND document_id IS NULL
            AND (num_nonnulls(issue_id, project_id) = 1
                 OR (kind = 'project_follow' AND issue_id IS NOT NULL AND project_id IS NOT NULL))));

-- A pulse_summary mail row has no target. notification_emails has no kind
-- column, so no CHECK can say "a target unless pulse_summary": the check is
-- DROPPED. The integrity is weaker (a mail row with no target is allowed); the
-- row is made only by the consumer, from a notifications row whose own CHECK
-- (above) still decides the targets, and notification_id is a foreign key.
ALTER TABLE notification_emails DROP CONSTRAINT notification_emails_one_target;

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notification_settings'::regclass AND conname = 'notification_settings_event_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'notification_settings CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''pulse_summary''' IN def) = 0 THEN
        ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_check;
        EXECUTE 'ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_check '
             || regexp_replace(def, '::text\]\)', '::text, ''pulse_summary''::text])');
    END IF;
END $$;
