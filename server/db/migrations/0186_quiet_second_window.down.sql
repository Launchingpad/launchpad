-- Reverses 0186. The second window is dropped with its columns: the old schema
-- has room for one window only (the first one stays).
ALTER TABLE notification_user_settings
    DROP CONSTRAINT notification_user_settings_quiet2_needs_first_check,
    DROP CONSTRAINT notification_user_settings_quiet2_days_check,
    DROP CONSTRAINT notification_user_settings_quiet2_check,
    DROP COLUMN quiet2_days,
    DROP COLUMN quiet2_end,
    DROP COLUMN quiet2_start;
