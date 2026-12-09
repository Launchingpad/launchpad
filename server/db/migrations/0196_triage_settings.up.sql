-- LAUN-283 (docs/internal/decisions-T106-triage-settings.md): per-team Triage
-- settings. NUMBERING: this file is 0196 (develop ended at 0195); if another
-- change takes 0196 first, renumber to the next free number before it merges.
--
--   triage_enabled          the team uses Triage. Default true, so every
--                           existing team keeps today's behaviour (T19 #1).
--   triage_require_priority an issue may not leave Triage with priority 0.
--   triage_mode             what a new Triage issue does for the people on
--                           duty: 'none', 'notify' (they get a new_issue
--                           notification) or 'assign' (the on-duty person
--                           becomes the assignee).
--   triage_rotation         'none' (the list is in order, all on duty for
--                           notify, the first for assign), 'day' or 'week'
--                           (one person at a time, by UTC day or ISO week).
ALTER TABLE teams
    ADD COLUMN triage_enabled boolean NOT NULL DEFAULT true,
    ADD COLUMN triage_require_priority boolean NOT NULL DEFAULT false,
    ADD COLUMN triage_mode text NOT NULL DEFAULT 'none'
        CONSTRAINT teams_triage_mode_check CHECK (triage_mode IN ('none', 'notify', 'assign')),
    ADD COLUMN triage_rotation text NOT NULL DEFAULT 'none'
        CONSTRAINT teams_triage_rotation_check CHECK (triage_rotation IN ('none', 'day', 'week'));

-- The people on duty, in rotation order (position 0, 1, 2 ...). A member row
-- is the key, so a removed member leaves the list (ON DELETE CASCADE).
CREATE TABLE team_triage_duty (
    org_id     uuid        NOT NULL,
    team_id    uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    position   integer     NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT team_triage_duty_pkey PRIMARY KEY (team_id, user_id),
    CONSTRAINT team_triage_duty_position_check CHECK (position >= 0),
    CONSTRAINT team_triage_duty_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT team_triage_duty_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);

CREATE INDEX team_triage_duty_org_team_idx ON team_triage_duty (org_id, team_id, position);
