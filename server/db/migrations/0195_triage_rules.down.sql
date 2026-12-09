-- LAUN-282: reverses 0195. The down deletes what the old schema cannot hold:
-- the timeline rows a rule wrote (the old source CHECK refuses them; only 'triage_rule' leaves the CHECK) and the
-- rules themselves (the tables are dropped). Issue field values stay.
DELETE FROM issue_activity WHERE source = 'triage_rule';
DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_source_check';
    IF def IS NULL OR position(', ''triage_rule''::text' IN def) = 0 THEN
        RAISE EXCEPTION 'issue_activity_source_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_source_check;
    EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_source_check '
         || replace(def, ', ''triage_rule''::text', '');
END $$;
ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_rule_name_len;
ALTER TABLE issue_activity DROP COLUMN rule_name;
DROP TABLE triage_rule_labels;
DROP TABLE triage_rules;
