-- LAUN-259 (decisions-T74-subissue-automation.md): two per-team switches, off
-- by default. auto_close_parent: when every sub-issue is done, the parent
-- moves to a completed state. auto_close_children: when the parent is done
-- or canceled, its open sub-issues move to a completed or canceled state.
ALTER TABLE teams
    ADD COLUMN auto_close_parent   boolean NOT NULL DEFAULT false,
    ADD COLUMN auto_close_children boolean NOT NULL DEFAULT false;
