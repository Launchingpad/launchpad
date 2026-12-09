-- Reverses 0209: the document_update rows go (they cannot exist without the
-- kind), then the two CHECKs return to their 0208 text and the table drops.
DELETE FROM notifications WHERE kind = 'document_update';

ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check CHECK ((kind = ANY (ARRAY['assigned'::text, 'state_change'::text, 'comment'::text, 'mention'::text, 'new_issue'::text, 'project_update_due'::text, 'change_request'::text, 'project_follow'::text, 'reminder'::text, 'pulse_summary'::text])));

ALTER TABLE notifications DROP CONSTRAINT notifications_one_target;
ALTER TABLE notifications ADD CONSTRAINT notifications_one_target CHECK ((((kind = 'reminder'::text) AND (num_nonnulls(issue_id, project_id, document_id) = 1)) OR ((kind = 'pulse_summary'::text) AND (issue_id IS NULL) AND (project_id IS NULL) AND (document_id IS NULL)) OR ((kind <> ALL (ARRAY['reminder'::text, 'pulse_summary'::text])) AND (document_id IS NULL) AND ((num_nonnulls(issue_id, project_id) = 1) OR ((kind = 'project_follow'::text) AND (issue_id IS NOT NULL) AND (project_id IS NOT NULL))))));

DROP TABLE document_subscriptions;
