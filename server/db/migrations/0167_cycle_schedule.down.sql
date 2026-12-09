ALTER TABLE teams
    DROP CONSTRAINT teams_cycle_cooldown_check,
    DROP CONSTRAINT teams_cycle_upcoming_check,
    DROP COLUMN cycle_cooldown_days,
    DROP COLUMN cycle_upcoming_count,
    DROP COLUMN cycle_auto_add;
