-- Reverses 0185. Data that the old schema cannot hold is mapped, not lost
-- silently: a skipped row with reason 'read' becomes 'disabled' (the nearest
-- old reason), and a digest or quiet setting is dropped with its columns
-- (the delivery goes back to 'immediate').
UPDATE notification_emails SET skip_reason = 'disabled' WHERE skip_reason = 'read';
ALTER TABLE notification_emails DROP CONSTRAINT notification_emails_skip_reason_check;
ALTER TABLE notification_emails ADD CONSTRAINT notification_emails_skip_reason_check CHECK (skip_reason IN (
    'no_mail', 'no_address', 'unproven', 'no_base_url', 'rate_cap', 'expired', 'disabled', 'access_removed'));
ALTER TABLE notification_emails DROP COLUMN hold_until;

UPDATE notification_user_settings SET delivery = 'immediate' WHERE delivery <> 'immediate';
ALTER TABLE notification_user_settings
    DROP CONSTRAINT notification_user_settings_zone_needed_check,
    DROP CONSTRAINT notification_user_settings_quiet_days_check,
    DROP CONSTRAINT notification_user_settings_quiet_check,
    DROP CONSTRAINT notification_user_settings_time_zone_check,
    DROP CONSTRAINT notification_user_settings_daily_hour_check,
    DROP CONSTRAINT notification_user_settings_digest_hour_check,
    DROP CONSTRAINT notification_user_settings_delivery_check,
    DROP COLUMN quiet_days,
    DROP COLUMN quiet_end,
    DROP COLUMN quiet_start,
    DROP COLUMN time_zone,
    DROP COLUMN digest_hour,
    ADD CONSTRAINT notification_user_settings_delivery_check CHECK (delivery = 'immediate');
