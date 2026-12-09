-- LAUN-262 (docs/internal/decisions-T75-description-history.md): earlier
-- versions of an issue description.
--
-- One row is the description text as an edit left it, with who made the edit
-- and when. The newest row equals the live description. The service writes a
-- row inside the issue create and update transaction, folds edits by the same
-- author within 3 minutes into one row, and prunes to 50 rows and 2 MiB per
-- issue (never the newest row). The text is never in an event or a log.
--
-- Every FK is composite (org_id, issue_id): a row cannot point at another
-- org's issue. An issue delete (T32, hard) cascades its versions. A deleted
-- user keeps the row with a NULL author (as issue_activity does).
CREATE TABLE issue_description_versions (
    id          uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id      uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    issue_id    uuid        NOT NULL,
    author_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    description text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT issue_description_versions_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT issue_description_versions_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE
);

CREATE INDEX issue_description_versions_issue_idx
    ON issue_description_versions (org_id, issue_id, created_at DESC, id DESC);

-- Backfill: the live description of every issue that has one is its first
-- version, so the first later edit does not lose it. The author of that text
-- is not known (NULL); the time is the issue's last write.
INSERT INTO issue_description_versions (org_id, issue_id, author_id, description, created_at)
SELECT org_id, id, NULL, description, updated_at
FROM issues
WHERE description <> '';
