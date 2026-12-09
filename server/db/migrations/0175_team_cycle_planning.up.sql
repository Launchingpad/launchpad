-- LAUN-363 (docs/internal/decisions-T132-cycle-graph-follow-ups.md): three
-- per-team cycle settings. All three default to the behaviour before.
--   default_estimate   points an unestimated issue counts in the cycle
--                      snapshots; NULL is off (an unestimated issue is 0).
--   cycle_late_hours   hours after a cycle closes in which a rolled-over
--                      issue that completes counts in the old cycle; 0 is off.
--   cycle_weekend_days weekday numbers (0 Sunday .. 6 Saturday) the cycle
--                      graph target line treats as flat days.
ALTER TABLE teams
    ADD COLUMN default_estimate integer
        CONSTRAINT teams_default_estimate_check CHECK (default_estimate IS NULL OR default_estimate BETWEEN 1 AND 1000),
    ADD COLUMN cycle_late_hours integer NOT NULL DEFAULT 0
        CONSTRAINT teams_cycle_late_hours_check CHECK (cycle_late_hours BETWEEN 0 AND 168),
    ADD COLUMN cycle_weekend_days smallint[] NOT NULL DEFAULT '{0,6}'
        CONSTRAINT teams_cycle_weekend_days_check CHECK (
            cycle_weekend_days <@ ARRAY[0, 1, 2, 3, 4, 5, 6]::smallint[] AND cardinality(cycle_weekend_days) <= 6);
