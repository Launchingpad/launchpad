-- LAUN-268 (decisions-T70): three more cycle schedule options per team.
-- cycle_cooldown_days: whole days between the end of a cycle and the start of the next one.
-- cycle_upcoming_count: how many cycles that start after now the job keeps made.
-- cycle_auto_add: an issue that enters a started or completed state with no cycle joins the current cycle.
-- The defaults keep today's behaviour: no cooldown, one upcoming cycle, no auto-add.
ALTER TABLE teams
    ADD COLUMN cycle_cooldown_days integer NOT NULL DEFAULT 0,
    ADD COLUMN cycle_upcoming_count integer NOT NULL DEFAULT 1,
    ADD COLUMN cycle_auto_add boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT teams_cycle_cooldown_check CHECK (cycle_cooldown_days BETWEEN 0 AND 28),
    ADD CONSTRAINT teams_cycle_upcoming_check CHECK (cycle_upcoming_count BETWEEN 1 AND 6);
