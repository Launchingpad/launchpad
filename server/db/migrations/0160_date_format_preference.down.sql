-- LAUN-376: reverses 0160. Every person's date format choice is lost.
ALTER TABLE user_preferences
    DROP CONSTRAINT user_preferences_date_format_check,
    DROP COLUMN date_format;
