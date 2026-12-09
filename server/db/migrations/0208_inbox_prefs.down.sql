-- LAUN-362: reverses 0208. Every person's stored inbox display options are
-- lost; the web falls back to its defaults (and the copy on the device).
ALTER TABLE user_preferences
    DROP CONSTRAINT user_preferences_inbox_prefs_check,
    DROP COLUMN inbox_prefs;
