-- 0191_project_follows: LAUN-277 (docs/internal/decisions-T73-project-follow.md).
-- A member follows a project: a private per-user row with four choices. The
-- consumer makes a project_follow notification from the change feed. The row
-- is private to its owner: no event. It goes with the member (cascade) and with
-- the project (cascade).

CREATE TABLE project_follows (
    org_id              uuid        NOT NULL,
    user_id             uuid        NOT NULL,
    project_id          uuid        NOT NULL,
    new_issues          boolean     NOT NULL DEFAULT true,
    closed_issues       boolean     NOT NULL DEFAULT true,
    description_changes boolean     NOT NULL DEFAULT false,
    updates             boolean     NOT NULL DEFAULT true,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id, project_id),
    CONSTRAINT project_follows_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT project_follows_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE
);
-- Serves the consumer (the followers of one project) and the cascade scan.
CREATE INDEX project_follows_project_idx ON project_follows (org_id, project_id);

-- CHECK lists. Develop already carries 'project_follow' (and 'reminder',
-- 'change_request') in notifications_kind_check, notifications_kind_target and
-- notifications_one_target (migration 0177), so those three are NOT touched
-- here. This migration changes two lists that lack the kind:
--   * notification_settings_event_check gets 'project_follow' (written from the
--     LIVE constraint, only when the word is missing, so every kind another
--     migration added stays; 'change_request' is neither added nor removed);
--   * notification_emails_one_target allows an email row that names both an
--     issue and a project (a project_follow issue event), so it needs >= 1.

ALTER TABLE notification_emails
    DROP CONSTRAINT notification_emails_one_target,
    ADD CONSTRAINT notification_emails_one_target CHECK (num_nonnulls(issue_id, project_id) >= 1);

DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notification_settings'::regclass AND conname = 'notification_settings_event_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'notification_settings CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''project_follow''' IN def) = 0 THEN
        ALTER TABLE notification_settings DROP CONSTRAINT notification_settings_event_check;
        EXECUTE 'ALTER TABLE notification_settings ADD CONSTRAINT notification_settings_event_check '
             || regexp_replace(def, '::text\]\)', '::text, ''project_follow''::text])');
    END IF;
END $$;
