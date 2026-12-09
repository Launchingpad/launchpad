-- LAUN-360 (docs/internal/decisions-T112-sub-issue-templates.md): sub-issue templates.
--
-- A template lists other templates, in order. A create that asks for them makes
-- one sub-issue per listed template under the new issue. A link names two
-- templates of one org (composite FKs); the service keeps the rules the schema
-- cannot: same team or org scope, one level, at most 10, a title on each sub.
CREATE TABLE issue_template_subs (
    org_id           uuid     NOT NULL,
    template_id      uuid     NOT NULL,
    sub_template_id  uuid     NOT NULL,
    position         smallint NOT NULL,
    PRIMARY KEY (template_id, sub_template_id),
    CONSTRAINT issue_template_subs_not_self_chk CHECK (template_id <> sub_template_id),
    CONSTRAINT issue_template_subs_template_fk FOREIGN KEY (org_id, template_id)
        REFERENCES issue_templates (org_id, id) ON DELETE CASCADE,
    CONSTRAINT issue_template_subs_sub_fk FOREIGN KEY (org_id, sub_template_id)
        REFERENCES issue_templates (org_id, id) ON DELETE CASCADE
);

CREATE INDEX issue_template_subs_sub_idx ON issue_template_subs (org_id, sub_template_id);
