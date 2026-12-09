-- 0208_inbox_prefs: LAUN-362 (docs/internal/decisions-T133-inbox-follow-ups.md).
-- The inbox display options (scope, priority kinds, unread first, grouping,
-- badge) so they follow a person across devices. One small JSON object in the
-- same row as the theme (0044): own row only, install-wide, no org_id, no
-- event. NULL means none stored: the web uses its defaults. The server checks
-- every field on write; the CHECK only keeps the shape and the size sane.
ALTER TABLE user_preferences
    ADD COLUMN inbox_prefs jsonb,
    ADD CONSTRAINT user_preferences_inbox_prefs_check
        CHECK (inbox_prefs IS NULL OR (jsonb_typeof(inbox_prefs) = 'object' AND pg_column_size(inbox_prefs) <= 1024));
