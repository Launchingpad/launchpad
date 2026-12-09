-- LAUN-291 (decisions-T91): full-text search. Four GIN indexes on
-- tsvector EXPRESSIONS: derived data, no new column, so nothing for the move
-- bundle registry. The expression text must equal the one in
-- internal/tracker/search.go (searchIssueVec and the others); a test checks it.
-- A plain CREATE INDEX (CONCURRENTLY cannot run in a migration transaction)
-- takes a SHARE lock: writes wait for the build, which runs before the server
-- accepts requests. IF NOT EXISTS lets an operator pre-build them CONCURRENTLY.
CREATE INDEX IF NOT EXISTS issues_search_idx ON issues USING gin ((
    setweight(to_tsvector('english'::regconfig, left(title, 200000)), 'A') ||
    setweight(to_tsvector('english'::regconfig, left(coalesce(description, ''), 200000)), 'B')));

CREATE INDEX IF NOT EXISTS projects_search_idx ON projects USING gin ((
    setweight(to_tsvector('english'::regconfig, left(name, 200000)), 'A') ||
    setweight(to_tsvector('english'::regconfig, left(coalesce(description, '') || ' ' || coalesce(content, ''), 200000)), 'B')));

CREATE INDEX IF NOT EXISTS documents_search_idx ON documents USING gin ((
    setweight(to_tsvector('english'::regconfig, left(title, 200000)), 'A') ||
    setweight(to_tsvector('english'::regconfig, left(coalesce(content, ''), 200000)), 'B')));

CREATE INDEX IF NOT EXISTS comments_search_idx ON comments USING gin (
    to_tsvector('english'::regconfig, left(body, 200000)));
