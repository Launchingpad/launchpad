-- LAUN-392 (docs/internal/decisions-T125-recurring-options.md): options of a
-- recurring issue: labels, a run time, weekday sets, "wait until done" and a
-- link to the last issue made.
--
-- ORDER: this follows 0197_recurring_issues (LAUN-263). Renumbered from 0124
-- to 0198 when develop reached 0196.
ALTER TABLE recurring_issues
    -- Minutes after local midnight in the team's time zone. 1 is 00:01, the
    -- time every schedule ran at before this migration.
    ADD COLUMN run_minute smallint NOT NULL DEFAULT 1
        CONSTRAINT recurring_issues_run_minute_check CHECK (run_minute BETWEEN 0 AND 1439),
    -- Weekly only: a set of weekdays as a bit mask (Monday 1, Tuesday 2, ...
    -- Sunday 64). 0: the weekday of start_date.
    ADD COLUMN weekdays smallint NOT NULL DEFAULT 0
        CONSTRAINT recurring_issues_weekdays_check CHECK (weekdays BETWEEN 0 AND 127),
    -- true: no new issue while the last one made is neither completed nor
    -- canceled; the due time is skipped.
    ADD COLUMN wait_for_done boolean NOT NULL DEFAULT false,
    -- The last issue this schedule made. SET NULL when that issue is deleted.
    ADD COLUMN last_issue_id uuid,
    ADD CONSTRAINT recurring_issues_last_issue_fk FOREIGN KEY (org_id, last_issue_id)
        REFERENCES issues (org_id, id) ON DELETE SET NULL (last_issue_id);

-- The labels each new issue gets. A deleted label drops out by cascade.
CREATE TABLE recurring_issue_labels (
    org_id       uuid        NOT NULL,
    recurring_id uuid        NOT NULL,
    label_id     uuid        NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (recurring_id, label_id),
    CONSTRAINT recurring_issue_labels_recurring_fk FOREIGN KEY (org_id, recurring_id) REFERENCES recurring_issues (org_id, id) ON DELETE CASCADE,
    CONSTRAINT recurring_issue_labels_label_fk FOREIGN KEY (org_id, label_id) REFERENCES labels (org_id, id) ON DELETE CASCADE
);
CREATE INDEX recurring_issue_labels_label_idx ON recurring_issue_labels (org_id, label_id);
