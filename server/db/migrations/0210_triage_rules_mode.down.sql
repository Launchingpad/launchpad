-- LAUN-390: reverses 0210. A team set to 'all' goes back to first-match
-- (the old schema has no place for the mode).
ALTER TABLE teams
    DROP CONSTRAINT teams_triage_rules_mode_check,
    DROP COLUMN triage_rules_mode;
