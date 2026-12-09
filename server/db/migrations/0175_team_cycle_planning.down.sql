-- LAUN-363: reverses 0175. The three columns are dropped with their data (the
-- choices are lost; the defaults return).
ALTER TABLE teams
    DROP COLUMN cycle_weekend_days,
    DROP COLUMN cycle_late_hours,
    DROP COLUMN default_estimate;
