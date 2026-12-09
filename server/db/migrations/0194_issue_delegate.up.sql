-- LAUN-265 (docs/internal/decisions-T104-issue-delegate.md): an issue can name
-- a delegate, an agent user that works on it while the assignee stays a person.
--
-- NUMBERING: this is 0194 (renumbered from 0087 after develop reached 0193).
--
-- delegate_id is a plain users(id) foreign key, as assignee_id is. That the
-- user is an agent, a member of the org and sees the issue's team is the
-- application's rule (checked on every write). A deleted agent clears it.
ALTER TABLE issues
    ADD COLUMN delegate_id uuid REFERENCES users(id) ON DELETE SET NULL;

CREATE INDEX issues_delegate_idx ON issues (delegate_id) WHERE delegate_id IS NOT NULL;

-- One more timeline kind: the delegate of an issue changed. The CHECK is rebuilt
-- from its own live definition with the kind appended, not from a fixed list:
-- other migrations add kinds too ('team', 'triage'), and a
-- fixed list here would drop theirs, whatever order the migrations merge in.
DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_kind_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' OR position('''delegate''::text' IN def) > 0 THEN
        RAISE EXCEPTION 'issue_activity_kind_check has an unexpected shape: %', def;
    END IF;
    ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_kind_check;
    EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_kind_check '
         || regexp_replace(def, '::text\]\)', '::text, ''delegate''::text])');
END $$;
