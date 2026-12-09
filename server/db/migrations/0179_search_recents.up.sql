-- 0122_search_recents: LAUN-371 (docs/internal/decisions-T123-search-ui.md). A
-- person's own recent searches and recently opened issues for the Cmd+K
-- palette, per org, so they follow the person across devices. Private rows:
-- only the owner reads or writes them, no event names them, agents have none.
-- `kind` 'query' holds the text of a search (1 to 200 characters, like
-- GET /search); `kind` 'issue' holds an issue id. The rows are capped per kind
-- by the application (10); a search text is unique per person ignoring case; the CHECKs are the backstop for the shape.
CREATE TABLE search_recents (
    id       uuid        NOT NULL PRIMARY KEY DEFAULT uuidv7(),
    org_id   uuid        NOT NULL,
    user_id  uuid        NOT NULL,
    kind     text        NOT NULL,
    query    text,
    issue_id uuid,
    used_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT search_recents_shape_check CHECK (
        (kind = 'query' AND query IS NOT NULL AND issue_id IS NULL AND char_length(query) BETWEEN 1 AND 200 AND btrim(query) <> '')
        OR (kind = 'issue' AND issue_id IS NOT NULL AND query IS NULL)),
    CONSTRAINT search_recents_member_fk FOREIGN KEY (org_id, user_id)
        REFERENCES org_members (org_id, user_id) ON DELETE CASCADE,
    CONSTRAINT search_recents_issue_fk FOREIGN KEY (org_id, issue_id)
        REFERENCES issues (org_id, id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX search_recents_query_key ON search_recents (org_id, user_id, lower(query)) WHERE kind = 'query';
CREATE UNIQUE INDEX search_recents_issue_key ON search_recents (org_id, user_id, issue_id) WHERE kind = 'issue';
CREATE INDEX search_recents_used_idx ON search_recents (org_id, user_id, kind, used_at DESC);
