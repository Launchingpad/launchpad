-- LAUN-354: reverses 0203. Every person's choices of these settings are lost. date_format (0160) stays.
ALTER TABLE user_preferences
    DROP CONSTRAINT user_preferences_density_check,
    DROP CONSTRAINT user_preferences_time_format_check,
    DROP CONSTRAINT user_preferences_time_zone_check,
    DROP COLUMN convert_emoticons,
    DROP COLUMN density,
    DROP COLUMN time_format,
    DROP COLUMN time_zone;
