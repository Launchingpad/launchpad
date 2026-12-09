-- LAUN-390 (decisions-T105 #33): the team's triage rule mode. 'first' (the
-- default, the old behaviour) runs the first matching rule; 'all' runs every
-- matching rule in order, and the first rule to set a field keeps it.
ALTER TABLE teams
    ADD COLUMN triage_rules_mode text NOT NULL DEFAULT 'first',
    ADD CONSTRAINT teams_triage_rules_mode_check CHECK (triage_rules_mode IN ('first', 'all'));
