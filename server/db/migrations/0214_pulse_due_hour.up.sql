-- 0214_pulse_due_hour: LAUN-367 (docs/internal/decisions-T139-pulse-follow-ups.md).
-- The hour of the Pulse summary, per org (was fixed at 08:00). Wall clock in the
-- org time zone; the days stay Monday to Friday.
ALTER TABLE orgs
    ADD COLUMN pulse_due_hour smallint NOT NULL DEFAULT 8,
    ADD CONSTRAINT orgs_pulse_due_hour_check CHECK (pulse_due_hour BETWEEN 0 AND 23);
