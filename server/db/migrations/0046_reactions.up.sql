-- LAUN-260 (docs/internal/decisions-T48-reactions.md): emoji reactions on an
-- issue, a comment or a project update. One row is one member's one emoji on
-- one target.
--
-- Exactly one target column is set (CHECK). Each target has its own partial
-- unique index, so a member has one reaction per (target, emoji) and a repeat
-- is a no-op. Every FK is composite (org_id, x_id): a reaction cannot point at
-- another org's row. The target's delete cascades its reactions (a comment
-- delete, an issue delete, a project delete through its updates); a member who
-- leaves the org (or an agent that is deleted) takes their reactions with them.
--
-- The emoji is checked on the server (tracker.normalizeProjectEmoji, the T41
-- rule). The CHECK here is the backstop: not empty, at most 32 bytes.
CREATE TABLE reactions (
    id                uuid        PRIMARY KEY DEFAULT uuidv7(),
    org_id            uuid        NOT NULL REFERENCES orgs (id) ON DELETE CASCADE,
    user_id           uuid        NOT NULL,
    emoji             text        NOT NULL,
    issue_id          uuid,
    comment_id        uuid,
    project_update_id uuid,
    created_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT reactions_one_target CHECK (num_nonnulls(issue_id, comment_id, project_update_id) = 1),
    CONSTRAINT reactions_emoji_len CHECK (octet_length(emoji) BETWEEN 1 AND 32),
    CONSTRAINT reactions_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT reactions_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE,
    CONSTRAINT reactions_comment_fk FOREIGN KEY (org_id, comment_id)
        REFERENCES comments (org_id, id) ON DELETE CASCADE,
    CONSTRAINT reactions_project_update_fk FOREIGN KEY (org_id, project_update_id)
        REFERENCES project_updates (org_id, id) ON DELETE CASCADE
);

CREATE UNIQUE INDEX reactions_issue_uq ON reactions (issue_id, user_id, emoji) WHERE issue_id IS NOT NULL;
CREATE UNIQUE INDEX reactions_comment_uq ON reactions (comment_id, user_id, emoji) WHERE comment_id IS NOT NULL;
CREATE UNIQUE INDEX reactions_project_update_uq ON reactions (project_update_id, user_id, emoji) WHERE project_update_id IS NOT NULL;
-- A member who leaves the org removes their rows through the member FK.
CREATE INDEX reactions_member_idx ON reactions (org_id, user_id);
