-- 0201_project_members: LAUN-357 (docs/internal/decisions-T114-project-members.md).
-- Optional project members: a named set of people on a project, beside the lead.
-- Membership grants NO access (T20): the team access rules decide what a person
-- sees. Adding a member follows the project with the default choices (LAUN-277);
-- project_follows.from_membership remembers that the follow came from the
-- membership, so removing the member removes only such a follow.

CREATE TABLE project_members (
    org_id     uuid        NOT NULL,
    project_id uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, project_id, user_id),
    CONSTRAINT project_members_project_fk FOREIGN KEY (org_id, project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT project_members_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);
-- Serves the "my projects" filter (one person's projects).
CREATE INDEX project_members_user_idx ON project_members (org_id, user_id);

ALTER TABLE project_follows ADD COLUMN from_membership boolean NOT NULL DEFAULT false;
