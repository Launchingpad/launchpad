-- LAUN-311 (decisions-T68): a new notification kind, change_request. Only the
-- CHECK lists of notifications and notification_settings change; chat
-- services and their outbox keep their own lists.
-- The new list is built from the LIVE constraint, not a fixed list, so a kind
-- another migration added stays. Migration 0177 (LAUN-293) already wrote
-- 'change_request' into the notifications list as a forward reference, so
-- that CHECK is left alone when the word is there; the settings list never
-- had it and gets it here.
DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notifications'::regclass AND conname = 'notifications_kind_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'notifications CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''change_request''' IN def) = 0 THEN
        ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
        EXECUTE 'ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check '
             || regexp_replace(def, '::text\]\)', '::text, ''change_request''::text])');
    END IF;
END $$;

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notification_settings'::regclass AND conname = 'notification_settings_event_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'notification_settings CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''change_request''' IN def) = 0 THEN
        ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_check;
        EXECUTE 'ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_check '
             || regexp_replace(def, '::text\]\)', '::text, ''change_request''::text])');
    END IF;
END $$;
