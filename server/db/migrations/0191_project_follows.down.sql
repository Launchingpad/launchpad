-- The down removes only what the up added. The settings rows of the
-- project_follow event go first, then the settings CHECK loses only
-- 'project_follow' (a kind another migration added stays). The notification
-- rows of that kind stay valid: notifications_kind_check, _kind_target and
-- _one_target were not touched by the up (0177 already carries the kind). An
-- email row that names both an issue and a project cannot exist under the old
-- "exactly one" CHECK, so those rows are deleted; the table goes last.
DELETE FROM notification_settings WHERE event = 'project_follow';

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notification_settings'::regclass AND conname = 'notification_settings_event_check';
    IF def IS NULL OR position(', ''project_follow''::text' IN def) = 0 THEN
        RAISE EXCEPTION 'notification_settings_event_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_check;
    EXECUTE 'ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_check '
         || replace(def, ', ''project_follow''::text', '');
END $$;

DELETE FROM notification_emails WHERE num_nonnulls(issue_id, project_id) <> 1;
ALTER TABLE notification_emails
    DROP CONSTRAINT notification_emails_one_target,
    ADD CONSTRAINT notification_emails_one_target CHECK (num_nonnulls(issue_id, project_id) = 1);

DROP TABLE project_follows;
