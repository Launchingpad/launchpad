-- LAUN-282 (docs/internal/decisions-T105-triage-rules.md): per-team ordered
-- triage rules. Renumbered from 0088 to 0195 to follow develop's 0194.
--
-- A rule matches an issue that enters a triage state (all set conditions must
-- hold) and sets an assignee, a project, a priority and adds labels. The first
-- matching rule in position order wins. The rule never changes state or team,
-- so it cannot start itself again.
--
-- A condition that names a project is a hard reference: if the project is
-- deleted the rule goes with it (a rule whose condition vanished must never
-- widen to "match everything"). An action that names a project or a user is
-- set to NULL when the target goes away; the rule then does less.
CREATE TABLE triage_rules (
    id                uuid        NOT NULL DEFAULT uuidv7(),
    org_id            uuid        NOT NULL,
    team_id           uuid        NOT NULL,
    position          integer     NOT NULL,
    name              text        NOT NULL,
    enabled           boolean     NOT NULL DEFAULT true,
    match_priorities  smallint[]  NOT NULL DEFAULT '{}',
    match_unassigned  boolean     NOT NULL DEFAULT false,
    match_project_id  uuid,
    set_assignee_id   uuid,
    set_project_id    uuid,
    set_priority      smallint,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT triage_rules_pkey PRIMARY KEY (id),
    CONSTRAINT triage_rules_position_key UNIQUE (team_id, position),
    CONSTRAINT triage_rules_org_id_id_key UNIQUE (org_id, id),
    CONSTRAINT triage_rules_name_len CHECK (char_length(name) BETWEEN 1 AND 80),
    CONSTRAINT triage_rules_position_check CHECK (position >= 0),
    CONSTRAINT triage_rules_priorities_check CHECK (match_priorities <@ ARRAY[0, 1, 2, 3, 4]::smallint[]),
    CONSTRAINT triage_rules_set_priority_check CHECK (set_priority IS NULL OR set_priority BETWEEN 0 AND 4),
    CONSTRAINT triage_rules_team_fk FOREIGN KEY (org_id, team_id)
        REFERENCES teams (org_id, id) ON DELETE CASCADE,
    CONSTRAINT triage_rules_match_project_fk FOREIGN KEY (org_id, match_project_id)
        REFERENCES projects (org_id, id) ON DELETE CASCADE,
    CONSTRAINT triage_rules_set_project_fk FOREIGN KEY (org_id, set_project_id)
        REFERENCES projects (org_id, id) ON DELETE SET NULL (set_project_id),
    CONSTRAINT triage_rules_set_assignee_fk FOREIGN KEY (set_assignee_id)
        REFERENCES users (id) ON DELETE SET NULL
);

CREATE INDEX triage_rules_org_team_idx ON triage_rules (org_id, team_id, position);
CREATE INDEX triage_rules_match_project_idx ON triage_rules (org_id, match_project_id) WHERE match_project_id IS NOT NULL;
CREATE INDEX triage_rules_set_project_idx ON triage_rules (org_id, set_project_id) WHERE set_project_id IS NOT NULL;
CREATE INDEX triage_rules_set_assignee_idx ON triage_rules (set_assignee_id) WHERE set_assignee_id IS NOT NULL;

-- The labels of a rule. kind 'match': the issue must carry at least one of the
-- match labels (when the rule has any). kind 'add': labels the rule adds.
CREATE TABLE triage_rule_labels (
    org_id   uuid NOT NULL,
    rule_id  uuid NOT NULL,
    label_id uuid NOT NULL,
    kind     text NOT NULL,
    CONSTRAINT triage_rule_labels_pkey PRIMARY KEY (rule_id, label_id, kind),
    CONSTRAINT triage_rule_labels_kind_check CHECK (kind IN ('match', 'add')),
    CONSTRAINT triage_rule_labels_rule_fk FOREIGN KEY (org_id, rule_id)
        REFERENCES triage_rules (org_id, id) ON DELETE CASCADE,
    CONSTRAINT triage_rule_labels_label_fk FOREIGN KEY (org_id, label_id)
        REFERENCES labels (org_id, id) ON DELETE CASCADE
);

CREATE INDEX triage_rule_labels_label_idx ON triage_rule_labels (org_id, label_id);

-- The timeline: a change a rule made has source 'triage_rule', no actor and
-- the rule's name (a snapshot: the rule may be renamed or deleted later).
ALTER TABLE issue_activity ADD COLUMN rule_name text;
ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_rule_name_len CHECK (rule_name IS NULL OR char_length(rule_name) <= 80);
-- The source CHECK is rebuilt from its own live definition with 'triage_rule'
-- appended, not from a fixed list, so a source another migration adds stays.
DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'issue_activity'::regclass AND conname = 'issue_activity_source_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'issue_activity_source_check has an unexpected shape: %', def;
    END IF;
    IF position('''triage_rule''::text' IN def) = 0 THEN
        ALTER TABLE issue_activity DROP CONSTRAINT issue_activity_source_check;
        EXECUTE 'ALTER TABLE issue_activity ADD CONSTRAINT issue_activity_source_check '
             || regexp_replace(def, '::text\]\)', '::text, ''triage_rule''::text])');
    END IF;
END $$;
