-- LAUN-256: reverses 0184. The down deletes what the old schema cannot hold:
-- the "team" timeline rows (the old CHECK refuses the kind) and the aliases
-- (the table is dropped with its data). Issues stay in the team they are in;
-- their old identifiers stop resolving. The CHECK loses only 'team', so a kind
-- another migration added stays.
DELETE FROM issue_activity WHERE kind = 'team';

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check';
    IF def IS NULL OR position(', ''team''::text' IN def) = 0 THEN
        RAISE EXCEPTION 'issue_activity_kind_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
    EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check '
         || replace(def, ', ''team''::text', '');
END $$;

DROP TRIGGER issues_alias_free ON issues;
DROP FUNCTION issues_check_alias_free();
DROP TABLE issue_aliases;
