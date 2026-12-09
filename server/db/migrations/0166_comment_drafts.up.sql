-- 0166_comment_drafts: LAUN-351 (docs/internal/decisions-T113-comment-drafts.md,
-- extends decisions-T62-issue-drafts.md). A person's own unsent top-level comment
-- on an issue, saved on the server so it follows the person to another device.
-- One draft per person and issue. Private rows of one member of one org: only the
-- owner reads them, no event names them, agents have no access. Text only: no
-- secret, no file.
CREATE TABLE comment_drafts (
    id         uuid        NOT NULL PRIMARY KEY,
    org_id     uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    issue_id   uuid        NOT NULL,
    body       text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT comment_drafts_org_id_key UNIQUE (org_id, id),
    CONSTRAINT comment_drafts_one_per_issue UNIQUE (org_id, user_id, issue_id),
    -- A member who leaves the org takes the drafts along.
    CONSTRAINT comment_drafts_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    -- A deleted issue takes the drafts along.
    CONSTRAINT comment_drafts_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE,
    CONSTRAINT comment_drafts_body_check CHECK (btrim(body) <> '' AND char_length(body) <= 100000)
);
CREATE INDEX comment_drafts_owner_idx ON comment_drafts (org_id, user_id, updated_at DESC);
