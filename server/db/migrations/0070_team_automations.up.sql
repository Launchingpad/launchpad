-- LAUN-257 (docs/internal/decisions-T80-team-automations.md): two per-team
-- automations, both off by default (NULL).
--   auto_close_days     close backlog / unstarted issues with no activity for
--                       this many days (30, 60, 90 or 180; checked on the server).
--   auto_archive_months archive completed / canceled issues this many months
--                       after they closed (1, 3, 6 or 12; checked on the server).
-- The CHECKs bound the value; the fixed sets are the application's rule.
ALTER TABLE teams
    ADD COLUMN auto_close_days integer
        CONSTRAINT teams_auto_close_days_check CHECK (auto_close_days IS NULL OR auto_close_days BETWEEN 1 AND 3650),
    ADD COLUMN auto_archive_months integer
        CONSTRAINT teams_auto_archive_months_check CHECK (auto_archive_months IS NULL OR auto_archive_months BETWEEN 1 AND 120);

-- The job reads the teams that have a setting on.
CREATE INDEX teams_automation_idx ON teams (org_id, id) WHERE auto_close_days IS NOT NULL OR auto_archive_months IS NOT NULL;

-- The archive view lists a team's archived issues, newest archive first.
CREATE INDEX issues_archived_idx ON issues (org_id, team_id, archived_at DESC, id) WHERE archived_at IS NOT NULL;

-- Two timeline kinds: an issue archived and an issue restored.
ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check CHECK (kind IN (
    'title', 'description', 'assignee', 'priority', 'estimate', 'dueDate',
    'parent', 'project', 'milestone', 'cycle',
    'labelAdded', 'labelRemoved', 'relationRemoved',
    'mrLinked', 'mrMerged', 'mrClosed',
    'archived', 'unarchived'));
