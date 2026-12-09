-- LAUN-265: reverses 0194. The down deletes what the old schema cannot hold:
-- the 'delegate' timeline rows (the old CHECK refuses them) and the delegate
-- column with its data. Only the 'delegate' kind leaves the CHECK; kinds that
-- other migrations added stay.
DELETE FROM issue_activity WHERE kind = 'delegate';

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check';
    IF def IS NULL OR position(', ''delegate''::text' IN def) = 0 THEN
        RAISE EXCEPTION 'issue_activity_kind_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
    EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check '
         || replace(def, ', ''delegate''::text', '');
END $$;

DROP INDEX issues_delegate_idx;
ALTER TABLE issues DROP COLUMN delegate_id;
