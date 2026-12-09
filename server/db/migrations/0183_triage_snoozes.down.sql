-- LAUN-281: reverses 0183. Every triage snooze is lost, and so is every
-- "triage" timeline row (the old CHECK refuses the kind).
DROP TABLE triage_snoozes;

DELETE FROM issue_activity WHERE kind = 'triage';

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check';
    IF def IS NULL OR position(', ''triage''::text' IN def) = 0 THEN
        RAISE EXCEPTION 'issue_activity_kind_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
    EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check '
         || replace(def, ', ''triage''::text', '');
END $$;
