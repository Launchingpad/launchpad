-- LAUN-291: reverses 0138. The indexes hold derived data only.
DROP INDEX IF EXISTS comments_search_idx;
DROP INDEX IF EXISTS documents_search_idx;
DROP INDEX IF EXISTS projects_search_idx;
DROP INDEX IF EXISTS issues_search_idx;
