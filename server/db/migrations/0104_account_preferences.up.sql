-- 0104_account_preferences: LAUN-297 (docs/internal/decisions-T65-account-preferences.md).
-- More own preferences on the row of 0044: one typed column per setting, each with
-- a default that is today's behaviour and a CHECK. Same rules as the theme: own
-- row only, no org_id, no event, agents have no row.
ALTER TABLE user_preferences
    ADD COLUMN home_view          text     NOT NULL DEFAULT 'issues',
    ADD COLUMN first_day_of_week  smallint NOT NULL DEFAULT 0,
    ADD COLUMN name_display       text     NOT NULL DEFAULT 'full',
    ADD COLUMN submit_key         text     NOT NULL DEFAULT 'mod-enter',
    ADD COLUMN auto_assign_new    boolean  NOT NULL DEFAULT false,
    ADD COLUMN auto_assign_start  boolean  NOT NULL DEFAULT false,
    ADD COLUMN font_size          text     NOT NULL DEFAULT 'default',
    ADD COLUMN underline_links    boolean  NOT NULL DEFAULT false,
    ADD COLUMN pointer_cursor     boolean  NOT NULL DEFAULT false,
    ADD CONSTRAINT user_preferences_home_view_check
        CHECK (home_view IN ('issues', 'my-issues', 'inbox', 'projects') OR home_view ~ '^team:[A-Z][A-Z0-9]{0,9}$'),
    ADD CONSTRAINT user_preferences_first_day_check CHECK (first_day_of_week IN (0, 1, 6)),
    ADD CONSTRAINT user_preferences_name_display_check CHECK (name_display IN ('full', 'username')),
    ADD CONSTRAINT user_preferences_submit_key_check CHECK (submit_key IN ('enter', 'mod-enter')),
    ADD CONSTRAINT user_preferences_font_size_check CHECK (font_size IN ('small', 'default', 'large'));
