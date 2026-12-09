-- LAUN-213: reverses 0048. Every person's "seen" mark is lost; the dot shows
-- again for the entries of the next release that has the column.
ALTER TABLE user_preferences
    DROP CONSTRAINT user_preferences_whats_new_seen_check,
    DROP COLUMN whats_new_seen;
