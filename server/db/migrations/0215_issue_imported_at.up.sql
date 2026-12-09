-- 0215_issue_imported_at: LAUN-424 (docs/internal/decisions-T102-file-import.md #53).
-- The time a file import made the issue, set only when the import also wrote
-- the file's created/updated times. The team automations (T80) count it as
-- last activity, so an imported issue with an old `updated` date is not
-- auto-closed at once. NULL for every other issue. Never shown, never in an
-- event; no default and no backfill (older imports stay as they were).
ALTER TABLE issues ADD COLUMN imported_at timestamptz;
