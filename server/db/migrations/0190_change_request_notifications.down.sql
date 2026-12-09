-- The settings CHECK loses only 'change_request' (a kind another migration
-- added stays), and the settings rows of that event go first. The
-- notifications CHECK is NOT touched: 0177 (the state before this migration)
-- already lists 'change_request' there, so the down must leave it, and the
-- notification rows of that kind stay valid.
DELETE FROM notification_settings WHERE event = 'change_request';

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notification_settings'::regclass AND conname = 'notification_settings_event_check';
    IF def IS NULL OR position(', ''change_request''::text' IN def) = 0 THEN
        RAISE EXCEPTION 'notification_settings_event_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_check;
    EXECUTE 'ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_check '
         || replace(def, ', ''change_request''::text', '');
END $$;
