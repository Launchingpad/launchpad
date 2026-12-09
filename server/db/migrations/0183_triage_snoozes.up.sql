-- LAUN-281 (docs/internal/decisions-T94-triage-inbox.md): a person's private
-- "hide this Triage issue for now". One row per (member, issue). Not the
-- notification snooze of the notification inbox: a different thing.
--
-- It is active until `until` (when set) or until someone else acts on the
-- issue (when until_activity); the list reads the clock, no job runs. Both
-- foreign keys are composite (org_id, x_id): a row cannot point at another
-- org's member or issue. An issue delete, or a member who leaves the org
-- (or an agent that is deleted), takes the rows with it.
--
-- Numbered 0183: it was written as 0081 and renumbered after 0182 shipped.
CREATE TABLE triage_snoozes (
    org_id         uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    user_id        uuid        NOT NULL,
    issue_id       uuid        NOT NULL,
    snoozed_at     timestamptz NOT NULL DEFAULT now(),
    until          timestamptz,
    until_activity boolean     NOT NULL DEFAULT false,
    PRIMARY KEY (org_id, user_id, issue_id),
    CONSTRAINT triage_snoozes_has_end CHECK (until IS NOT NULL OR until_activity),
    CONSTRAINT triage_snoozes_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT triage_snoozes_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE
);

-- An issue's rows (the cascade, and the cleanup when the issue leaves Triage).
CREATE INDEX triage_snoozes_issue_idx ON triage_snoozes (org_id, issue_id);

-- The timeline gets one new kind, "triage" (a Triage decision). The CHECK is
-- rebuilt from its own definition with the kind added, not from a fixed list:
-- an earlier migration may have added a kind (0070 did), and a later merge may add one
-- too. A fixed list here would drop theirs.
DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'issue_activity_kind_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
    EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check '
         || regexp_replace(def, '::text\]\)', '::text, ''triage''::text])');
END $$;
