ALTER TABLE orgs
    DROP CONSTRAINT orgs_pulse_due_hour_check,
    DROP COLUMN pulse_due_hour;
