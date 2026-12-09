-- 0177_snooze_reminders: LAUN-293 (docs/internal/decisions-T86-snooze-reminders.md).
-- Inbox snooze, per-user reminders on issues, projects and documents.
-- A private per-user table: no change-feed event. It goes with the member,
-- the item and the org (cascade).
--
-- This migration merges AFTER 0054 to 0070 (open merge requests). The CHECK
-- lists below are the FULL lists as they stand after every lower-numbered
-- migration: 0029 (project_update_due), 0059 (change_request, LAUN-311) and
-- 0063 (project_follow, LAUN-277). Any later migration that rewrites them
-- MUST keep 'reminder'.

ALTER TABLE notifications
    ADD COLUMN snoozed_until timestamptz,
    ADD COLUMN document_id   uuid,
    ADD CONSTRAINT notifications_document_fk FOREIGN KEY (org_id, document_id)
        REFERENCES documents (org_id, id) ON DELETE CASCADE;
-- The snooze job reads only snoozed rows; the document index serves the cascade.
CREATE INDEX notifications_snoozed_idx ON notifications (snoozed_until) WHERE snoozed_until IS NOT NULL;
CREATE INDEX notifications_document_idx ON notifications (org_id, document_id) WHERE document_id IS NOT NULL;

ALTER TABLE notifications
    DROP CONSTRAINT notifications_kind_check,
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN
        ('assigned', 'state_change', 'comment', 'mention', 'new_issue', 'project_update_due', 'change_request', 'project_follow', 'reminder')),
    DROP CONSTRAINT notifications_kind_target,
    ADD CONSTRAINT notifications_kind_target CHECK (kind = 'reminder' OR (kind IN ('project_update_due', 'project_follow')) = (project_id IS NOT NULL)),
    DROP CONSTRAINT notifications_one_target,
    ADD CONSTRAINT notifications_one_target CHECK (
        (kind = 'reminder' AND num_nonnulls(issue_id, project_id, document_id) = 1)
        OR (kind <> 'reminder' AND document_id IS NULL
            AND (num_nonnulls(issue_id, project_id) = 1
                 OR (kind = 'project_follow' AND issue_id IS NOT NULL AND project_id IS NOT NULL))));

CREATE TABLE reminders (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL,
    user_id     uuid        NOT NULL,
    issue_id    uuid,
    project_id  uuid,
    document_id uuid,
    remind_at   timestamptz NOT NULL,
    -- Failed delivery attempts (T86 #11): the job parks a reminder after 5.
    attempts    smallint    NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT reminders_one_target CHECK (num_nonnulls(issue_id, project_id, document_id) = 1),
    CONSTRAINT reminders_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT reminders_member_fk   FOREIGN KEY (org_id, user_id)     REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT reminders_issue_fk    FOREIGN KEY (org_id, issue_id)    REFERENCES issues (org_id, id)    ON DELETE CASCADE,
    CONSTRAINT reminders_project_fk  FOREIGN KEY (org_id, project_id)  REFERENCES projects (org_id, id)  ON DELETE CASCADE,
    CONSTRAINT reminders_document_fk FOREIGN KEY (org_id, document_id) REFERENCES documents (org_id, id) ON DELETE CASCADE
);
-- One reminder per member and item.
CREATE UNIQUE INDEX reminders_issue_key    ON reminders (org_id, user_id, issue_id)    WHERE issue_id IS NOT NULL;
CREATE UNIQUE INDEX reminders_project_key  ON reminders (org_id, user_id, project_id)  WHERE project_id IS NOT NULL;
CREATE UNIQUE INDEX reminders_document_key ON reminders (org_id, user_id, document_id) WHERE document_id IS NOT NULL;
-- The job reads the due rows; the cascades scan by item.
CREATE INDEX reminders_due_idx ON reminders (remind_at);
CREATE INDEX reminders_issue_idx ON reminders (org_id, issue_id) WHERE issue_id IS NOT NULL;
CREATE INDEX reminders_project_idx ON reminders (org_id, project_id) WHERE project_id IS NOT NULL;
CREATE INDEX reminders_document_idx ON reminders (org_id, document_id) WHERE document_id IS NOT NULL;
