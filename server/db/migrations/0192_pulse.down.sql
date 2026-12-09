-- 0192_pulse down: removes the Pulse data and takes out ONLY what the up added:
-- 'pulse_summary' from the two kind lists (written from the LIVE constraints, so
-- 'reminder', 'project_follow' and 'change_request' stay), the pulse_summary
-- branch of notifications_one_target and the dropped notification_emails check.
-- The pulse_summary rows are deleted (they cannot be kept: the lists no longer
-- allow the kind); every other kind survives.
DELETE FROM notification_emails ne USING notifications n
    WHERE n.org_id = ne.org_id AND n.id = ne.notification_id AND n.kind = 'pulse_summary';
DELETE FROM notifications WHERE kind = 'pulse_summary';
DELETE FROM notification_settings WHERE event = 'pulse_summary';

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notification_settings'::regclass AND conname = 'notification_settings_event_check';
    IF def IS NOT NULL AND position('''pulse_summary''' IN def) > 0 THEN
        ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_check;
        EXECUTE 'ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_check '
             || replace(def, ', ''pulse_summary''::text', '');
    END IF;
END $$;

-- 0191's check returns. Every row without a target was a pulse_summary mail row, deleted above;
-- the next line makes sure of it.
DELETE FROM notification_emails WHERE num_nonnulls(issue_id, project_id) = 0;
ALTER TABLE notification_emails
    ADD CONSTRAINT notification_emails_one_target CHECK (num_nonnulls(issue_id, project_id) >= 1);

ALTER TABLE notifications
    DROP CONSTRAINT notifications_one_target,
    ADD CONSTRAINT notifications_one_target CHECK (
        (kind = 'reminder' AND num_nonnulls(issue_id, project_id, document_id) = 1)
        OR (kind <> 'reminder' AND document_id IS NULL
            AND (num_nonnulls(issue_id, project_id) = 1
                 OR (kind = 'project_follow' AND issue_id IS NOT NULL AND project_id IS NOT NULL))));

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notifications'::regclass AND conname = 'notifications_kind_check';
    IF def IS NOT NULL AND position('''pulse_summary''' IN def) > 0 THEN
        ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
        EXECUTE 'ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check '
             || replace(def, ', ''pulse_summary''::text', '');
    END IF;
END $$;

DROP TABLE pulse_preferences;

ALTER TABLE orgs
    DROP CONSTRAINT orgs_pulse_default_cadence_check,
    DROP COLUMN pulse_last_due_at,
    DROP COLUMN pulse_default_cadence;
