-- LAUN-392: reverses 0198. The label sets, run times, weekday sets, the wait
-- option and the last-issue links are dropped with their data; the schedules
-- go back to 00:01 on the weekday of their start date. They keep their stored
-- next_run_at, so after a rollback a schedule may fire once at a time that is
-- not 00:01 (its old run time), and then follows the 00:01 rule.
DROP TABLE recurring_issue_labels;
ALTER TABLE recurring_issues
    DROP CONSTRAINT recurring_issues_last_issue_fk,
    DROP COLUMN last_issue_id,
    DROP COLUMN wait_for_done,
    DROP COLUMN weekdays,
    DROP COLUMN run_minute;
