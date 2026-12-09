-- LAUN-283: reverses 0196. The down drops the team settings and the duty list
-- with their data (the old schema has no place for them). Issues stay as they
-- are; an issue in a Triage state keeps its state.
DROP TABLE team_triage_duty;
ALTER TABLE teams
    DROP COLUMN triage_rotation,
    DROP COLUMN triage_mode,
    DROP COLUMN triage_require_priority,
    DROP COLUMN triage_enabled;
