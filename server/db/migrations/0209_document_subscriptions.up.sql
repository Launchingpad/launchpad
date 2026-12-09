-- LAUN-395 (decisions-T134): a subscribe bell on a document. A member's own
-- row says "tell me when this document is edited or gets a comment". The
-- table is per member and private (no event, agents never write it). It dies
-- with the document or with the membership (composite foreign keys).
CREATE TABLE document_subscriptions (
    org_id      uuid        NOT NULL,
    document_id uuid        NOT NULL,
    user_id     uuid        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, document_id, user_id),
    CONSTRAINT document_subscriptions_document_fk FOREIGN KEY (org_id, document_id)
        REFERENCES documents (org_id, id) ON DELETE CASCADE,
    CONSTRAINT document_subscriptions_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);
CREATE INDEX document_subscriptions_user_idx ON document_subscriptions (org_id, user_id);

-- A new notification kind, document_update. Both CHECK lists are rebuilt from
-- the LIVE constraints (a kind another migration added stays): the kind list
-- gets the word, and the one-target rule gets a branch for a document row
-- (document_id set, no issue, no project).
DO $$
DECLARE
    def text;
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notifications'::regclass AND conname = 'notifications_kind_check';
    IF def IS NULL OR def NOT LIKE '%::text])%' THEN
        RAISE EXCEPTION 'notifications kind CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''document_update''' IN def) = 0 THEN
        ALTER TABLE notifications DROP CONSTRAINT notifications_kind_check;
        EXECUTE 'ALTER TABLE notifications ADD CONSTRAINT notifications_kind_check '
             || regexp_replace(def, '::text\]\)', '::text, ''document_update''::text])');
    END IF;
END $$;

DO $$
DECLARE
    def text;
    old_arr constant text := 'ARRAY[''reminder''::text, ''pulse_summary''::text]';
BEGIN
    SELECT pg_get_constraintdef(oid) INTO def FROM pg_constraint
     WHERE conrelid = 'notifications'::regclass AND conname = 'notifications_one_target';
    IF def IS NULL OR position(old_arr IN def) = 0 THEN
        RAISE EXCEPTION 'notifications one_target CHECK has an unexpected shape: %', def;
    END IF;
    IF position('''document_update''' IN def) = 0 THEN
        ALTER TABLE notifications DROP CONSTRAINT notifications_one_target;
        EXECUTE 'ALTER TABLE notifications ADD CONSTRAINT notifications_one_target CHECK ('
             || '((kind = ''document_update''::text) AND (document_id IS NOT NULL) AND (issue_id IS NULL) AND (project_id IS NULL)) OR '
             || substr(replace(def, old_arr, 'ARRAY[''reminder''::text, ''pulse_summary''::text, ''document_update''::text]'), length('CHECK ') + 1)
             || ')';
    END IF;
END $$;
