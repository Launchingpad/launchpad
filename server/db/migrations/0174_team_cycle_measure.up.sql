-- LAUN-307 (docs/internal/decisions-T83-cycle-graph.md): the unit of the cycle
-- graph and success score, per team. `issues` is the behaviour before this.
ALTER TABLE teams
    ADD COLUMN cycle_measure text NOT NULL DEFAULT 'issues'
        CONSTRAINT teams_cycle_measure_check CHECK (cycle_measure IN ('issues', 'points'));
