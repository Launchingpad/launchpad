-- LAUN-257: reverses 0070. The down deletes what the old schema cannot hold:
-- the two timeline kinds (the old CHECK refuses them) and the team settings
-- (the columns are dropped with their data). Issues stay archived.
DELETE FROM issue_activity WHERE kind IN ('archived', 'unarchived');

ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check CHECK (kind IN (
    'title', 'description', 'assignee', 'priority', 'estimate', 'dueDate',
    'parent', 'project', 'milestone', 'cycle',
    'labelAdded', 'labelRemoved', 'relationRemoved',
    'mrLinked', 'mrMerged', 'mrClosed'));

DROP INDEX issues_archived_idx;
DROP INDEX teams_automation_idx;
ALTER TABLE teams
    DROP COLUMN auto_close_days,
    DROP COLUMN auto_archive_months;
