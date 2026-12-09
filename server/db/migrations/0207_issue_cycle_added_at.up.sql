-- LAUN-361 (docs/internal/decisions-T131-filter-followups.md): record when an
-- issue joined its cycle, for the "added to cycle" filter.
--
-- cycle_added_at is NULL when the issue has no cycle, and for an issue that
-- joined its cycle before this migration (the time is unknown; it is not
-- guessed). A trigger keeps it, so every write path that sets cycle_id (the
-- create, the update, the rollover, the importer) is covered with no change.
ALTER TABLE issues ADD COLUMN cycle_added_at timestamptz;

CREATE FUNCTION issues_cycle_added_at() RETURNS trigger
    LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.cycle_id IS NULL THEN
        NEW.cycle_added_at := NULL;
    ELSIF TG_OP = 'INSERT' THEN
        -- An explicit value survives (a move import or a restore carries it).
        NEW.cycle_added_at := COALESCE(NEW.cycle_added_at, now());
    ELSIF NEW.cycle_id IS DISTINCT FROM OLD.cycle_id THEN
        NEW.cycle_added_at := now();
    ELSE
        NEW.cycle_added_at := OLD.cycle_added_at;
    END IF;
    RETURN NEW;
END
$$;

CREATE TRIGGER issues_cycle_added_at_trg
    BEFORE INSERT OR UPDATE ON issues
    FOR EACH ROW EXECUTE FUNCTION issues_cycle_added_at();
