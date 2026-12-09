-- 0165_issue_drafts: LAUN-266 (docs/internal/decisions-T62-issue-drafts.md). A
-- person's own unsent new issues, saved on the server so a draft follows the
-- person to another device. Private rows of one member of one org: only the
-- owner reads them, no event names them, agents have no access. A draft holds
-- text and simple properties only (names, a team id): no secret, no file.
CREATE TABLE issue_drafts (
    id          uuid        NOT NULL PRIMARY KEY,
    org_id      uuid        NOT NULL,
    user_id     uuid        NOT NULL,
    -- NULL when the person had picked no team, or the team was deleted.
    team_id     uuid,
    title       text        NOT NULL DEFAULT '',
    description text        NOT NULL DEFAULT '',
    -- A workflow state name of the team, a username, label names: the same
    -- values the create dialog sends. Checked when the issue is created.
    state       text,
    priority    integer     NOT NULL DEFAULT 0,
    assignee    text,
    labels      text[]      NOT NULL DEFAULT '{}',
    due_date    date,
    estimate    integer,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT issue_drafts_org_id_key UNIQUE (org_id, id),
    -- A member who leaves the org takes the drafts along.
    CONSTRAINT issue_drafts_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    -- A deleted team leaves the draft without a team (only team_id is nulled).
    CONSTRAINT issue_drafts_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE SET NULL (team_id),
    CONSTRAINT issue_drafts_title_check CHECK (char_length(title) <= 500),
    CONSTRAINT issue_drafts_description_check CHECK (octet_length(description) <= 65536),
    CONSTRAINT issue_drafts_text_check CHECK (title <> '' OR description <> ''),
    CONSTRAINT issue_drafts_priority_check CHECK (priority BETWEEN 0 AND 4),
    CONSTRAINT issue_drafts_state_check CHECK (state IS NULL OR char_length(state) BETWEEN 1 AND 100),
    CONSTRAINT issue_drafts_assignee_check CHECK (assignee IS NULL OR char_length(assignee) BETWEEN 1 AND 100),
    CONSTRAINT issue_drafts_labels_check CHECK (cardinality(labels) <= 20),
    CONSTRAINT issue_drafts_estimate_check CHECK (estimate IS NULL OR estimate BETWEEN 0 AND 1000)
);
CREATE INDEX issue_drafts_owner_idx ON issue_drafts (org_id, user_id, updated_at DESC);
