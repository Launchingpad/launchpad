-- LAUN-314 (docs/internal/decisions-T118-triage-suggestions.md): rule-based
-- suggestions for an issue (similar issues as duplicate hints, labels, an
-- assignee). The suggestions are computed on read from the issues the caller
-- can see; nothing is stored for them. Only the member's decision is stored.
--
-- One row is one member's decision on one hint of one issue. kind is the hint
-- (duplicate: value_id is an issue; label: a label; assignee: a user). It is a
-- per-member private row (decisions-T118 #9): a dismissal hides the hint for
-- that member only. The FKs are composite (org_id, x_id), so a row cannot point
-- at another org's issue or member; value_id has no FK because its target
-- differs by kind, and a value that is gone simply never matches a hint.
CREATE TABLE triage_suggestion_decisions (
    org_id     uuid        NOT NULL,
    issue_id   uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    kind       text        NOT NULL,
    value_id   uuid        NOT NULL,
    decision   text        NOT NULL,
    decided_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (issue_id, user_id, kind, value_id),
    CONSTRAINT triage_suggestion_decisions_kind_check CHECK (kind IN ('duplicate', 'label', 'assignee')),
    CONSTRAINT triage_suggestion_decisions_decision_check CHECK (decision IN ('accepted', 'dismissed')),
    CONSTRAINT triage_suggestion_decisions_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE,
    CONSTRAINT triage_suggestion_decisions_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);

CREATE INDEX triage_suggestion_decisions_member_idx ON triage_suggestion_decisions (org_id, user_id);

-- Serves the duplicate hint: a title is matched with an OR of its lexemes
-- (to_tsvector('english', title) @@ query), so the scan stays small.
CREATE INDEX issues_title_fts_idx ON issues USING gin (to_tsvector('english', title));
