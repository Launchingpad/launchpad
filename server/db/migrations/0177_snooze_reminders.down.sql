-- 0177 down. The reminders table and every 'reminder' notification row are
-- deleted (they cannot exist without the new kind and columns); snoozed rows
-- lose their snooze (the column goes). The CHECK lists return to the state
-- after 0063 (the lists that were in force before this migration).
DROP TABLE reminders;
DELETE FROM notifications WHERE kind = 'reminder';
ALTER TABLE notifications
    DROP CONSTRAINT notifications_kind_check,
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN
        ('assigned', 'state_change', 'comment', 'mention', 'new_issue', 'project_update_due', 'change_request', 'project_follow')),
    DROP CONSTRAINT notifications_kind_target,
    ADD CONSTRAINT notifications_kind_target CHECK ((kind IN ('project_update_due', 'project_follow')) = (project_id IS NOT NULL)),
    DROP CONSTRAINT notifications_one_target,
    ADD CONSTRAINT notifications_one_target CHECK (
        num_nonnulls(issue_id, project_id) = 1 OR (kind = 'project_follow' AND issue_id IS NOT NULL AND project_id IS NOT NULL));
DROP INDEX notifications_document_idx;
DROP INDEX notifications_snoozed_idx;
ALTER TABLE notifications
    DROP CONSTRAINT notifications_document_fk,
    DROP COLUMN document_id,
    DROP COLUMN snoozed_until;
