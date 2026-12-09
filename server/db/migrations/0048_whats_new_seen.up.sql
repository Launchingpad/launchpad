-- 0048_whats_new_seen: LAUN-213 (docs/internal/decisions-T52-whats-new.md). The
-- id of the newest "What's new" entry a person has seen, so the dot on the
-- button stays clear on every device. NULL means none seen. Same row, same
-- rules as the theme (0044): own row only, no org_id, no event.
ALTER TABLE user_preferences
    ADD COLUMN whats_new_seen text,
    ADD CONSTRAINT user_preferences_whats_new_seen_check
        CHECK (whats_new_seen IS NULL OR whats_new_seen ~ '^[a-z0-9][a-z0-9._-]{0,63}$');
