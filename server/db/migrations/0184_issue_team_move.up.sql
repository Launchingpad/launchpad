-- LAUN-256 (docs/internal/decisions-T93-move-issue-team.md): move an issue to
-- another team. (Written as 0080 and renumbered to 0184 when develop's head
-- reached 0183.)
--
-- issue_aliases: the identifier an issue had in a team it left. A move writes a
-- row for the OLD team and number; the identifier lookup reads it when no live
-- issue has that key and number. The row holds a team id, not a key text, so a
-- team key rename keeps working and a new team with a deleted team's key meets
-- no alias. (team_id, number) is held by an issue row OR an alias, never both:
-- issue_counters only grows, and a number is reused only by the issue that
-- held it (a move back deletes that alias).
-- Deleting the old team (allowed once it has no issues) or the issue deletes
-- its aliases.
CREATE TABLE issue_aliases (
    org_id     uuid        NOT NULL,
    team_id    uuid        NOT NULL,
    number     integer     NOT NULL,
    issue_id   uuid        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, number),
    CONSTRAINT issue_aliases_number_check CHECK (number >= 1),
    CONSTRAINT issue_aliases_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT issue_aliases_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE
);

CREATE INDEX issue_aliases_issue_idx ON issue_aliases (org_id, issue_id);

-- The invariant "an alias and a live issue never share (team, number)" (decisions-T93
-- #39). An issue that moves out leaves its old number as an alias; a live issue
-- can take a number only after the alias is gone (a move back deletes it first).
-- Every path that writes (team_id, number) is guarded here, the importer and the
-- explicit-number paths included.
CREATE FUNCTION issues_check_alias_free() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM issue_aliases a
                WHERE a.team_id = NEW.team_id AND a.number = NEW.number AND a.issue_id <> NEW.id) THEN
        RAISE EXCEPTION 'issue number % of this team is held by the old identifier of a moved issue', NEW.number
            USING ERRCODE = 'unique_violation';
    END IF;
    RETURN NEW;
END $$;

CREATE TRIGGER issues_alias_free BEFORE INSERT OR UPDATE OF team_id, number ON issues
    FOR EACH ROW EXECUTE FUNCTION issues_check_alias_free();

-- One more timeline kind: an issue moved to another team. The CHECK is rebuilt
-- from its own definition with the kind added, not from a fixed list, so every
-- kind another migration added stays whichever order they merge in.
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
         || regexp_replace(def, '::text\]\)', '::text, ''team''::text])');
END $$;
