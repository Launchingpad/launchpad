-- LAUN-297: reverses 0104. Every person's choices of these settings are lost.
ALTER TABLE user_preferences
    DROP CONSTRAINT user_preferences_home_view_check,
    DROP CONSTRAINT user_preferences_first_day_check,
    DROP CONSTRAINT user_preferences_name_display_check,
    DROP CONSTRAINT user_preferences_submit_key_check,
    DROP CONSTRAINT user_preferences_font_size_check,
    DROP COLUMN home_view,
    DROP COLUMN first_day_of_week,
    DROP COLUMN name_display,
    DROP COLUMN submit_key,
    DROP COLUMN auto_assign_new,
    DROP COLUMN auto_assign_start,
    DROP COLUMN font_size,
    DROP COLUMN underline_links,
    DROP COLUMN pointer_cursor;
