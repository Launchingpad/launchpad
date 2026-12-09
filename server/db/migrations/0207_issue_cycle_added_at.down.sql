DROP TRIGGER issues_cycle_added_at_trg ON issues;
DROP FUNCTION issues_cycle_added_at();
ALTER TABLE issues DROP COLUMN cycle_added_at;
