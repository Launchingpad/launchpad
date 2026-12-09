-- LAUN-263 (docs/internal/decisions-T103-recurring-issues.md): recurring issues.
-- A schedule owns a copy of the fields of the issues it makes (title,
-- description, priority, estimate, assignee); a later edit changes only the
-- issues made after it. The job creates one issue per due time.
--
-- ORDER: renumbered from 0086 when develop reached 0196; it follows 0196.
CREATE TABLE recurring_issues (
    id             uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id         uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    team_id        uuid        NOT NULL,
    -- The member whose name the new issues carry. SET NULL when the user is
    -- deleted; the job then pauses the schedule (nobody to create as).
    creator_id     uuid        REFERENCES users (id) ON DELETE SET NULL,
    title          text        NOT NULL CONSTRAINT recurring_issues_title_len CHECK (char_length(title) BETWEEN 1 AND 500),
    description    text        NOT NULL DEFAULT '',
    priority       smallint    NOT NULL DEFAULT 0 CONSTRAINT recurring_issues_priority_check CHECK (priority BETWEEN 0 AND 4),
    estimate       integer     CONSTRAINT recurring_issues_estimate_check CHECK (estimate IS NULL OR estimate >= 0),
    assignee_id    uuid        REFERENCES users (id) ON DELETE SET NULL,
    -- Days after creation for the new issue's due date; NULL: none.
    due_in_days    integer     CONSTRAINT recurring_issues_due_in_days_check CHECK (due_in_days IS NULL OR due_in_days BETWEEN 0 AND 365),
    frequency      text        NOT NULL CONSTRAINT recurring_issues_frequency_check CHECK (frequency IN ('daily', 'weekly', 'monthly')),
    -- Every N days, weeks or months (the application bounds N per frequency).
    interval_count integer     NOT NULL DEFAULT 1 CONSTRAINT recurring_issues_interval_check CHECK (interval_count BETWEEN 1 AND 365),
    -- The first occurrence, a calendar date in the team's time zone; every
    -- later occurrence is counted from it (Jan 31 monthly gives Feb 28, Mar 31).
    start_date     date        NOT NULL,
    paused         boolean     NOT NULL DEFAULT false,
    -- Why it is paused (fixed words, no content): manual (a person), creator
    -- (the creator is gone or no longer a human member), access (the creator
    -- lost the team), errors (too many failed runs). NULL when not paused.
    paused_reason  text        CONSTRAINT recurring_issues_paused_reason_check CHECK (paused_reason IN ('manual', 'creator', 'access', 'errors')),
    -- Failed runs in a row, and the fixed word of the last one. The job backs
    -- off on next_run_at after a failure and pauses at 5 (decisions-T103 #18).
    fail_count     smallint    NOT NULL DEFAULT 0 CONSTRAINT recurring_issues_fail_count_check CHECK (fail_count >= 0),
    last_error     text        CONSTRAINT recurring_issues_last_error_check CHECK (last_error IN ('failed')),
    -- The next due instant (00:01 in the team's time zone). The job reads it.
    next_run_at    timestamptz NOT NULL,
    last_run_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT recurring_issues_paused_consistent CHECK (paused = (paused_reason IS NOT NULL)),
    CONSTRAINT recurring_issues_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT recurring_issues_team_fk FOREIGN KEY (org_id, team_id) REFERENCES teams (org_id, id) ON DELETE CASCADE
);

CREATE INDEX recurring_issues_team_idx ON recurring_issues (org_id, team_id, created_at, id);
CREATE INDEX recurring_issues_due_idx ON recurring_issues (next_run_at) WHERE NOT paused;
