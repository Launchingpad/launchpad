-- LAUN-314: reverses 0156. Every recorded suggestion decision is lost; the
-- suggestions themselves are computed, so nothing else changes.
DROP INDEX issues_title_fts_idx;
DROP TABLE triage_suggestion_decisions;
