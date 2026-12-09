-- 0185_email_digest_quiet_hours: LAUN-295 (docs/internal/decisions-T97-email-digest-quiet-hours.md).
-- Email digest (hourly, daily at an hour) and quiet hours, per person and org,
-- on the row T13 #2 reserved. It rewrites the skip_reason CHECK of notification_emails
-- (last written by 0039): a later migration that rewrites it MUST keep 'read'.

ALTER TABLE notification_user_settings
    DROP CONSTRAINT notification_user_settings_delivery_check,
    ADD COLUMN digest_hour  smallint,
    ADD COLUMN time_zone    text,
    ADD COLUMN quiet_start  smallint,
    ADD COLUMN quiet_end    smallint,
    ADD COLUMN quiet_days   smallint NOT NULL DEFAULT 127,
    ADD CONSTRAINT notification_user_settings_delivery_check CHECK (delivery IN ('immediate', 'hourly', 'daily')),
    ADD CONSTRAINT notification_user_settings_digest_hour_check CHECK (digest_hour IS NULL OR digest_hour BETWEEN 0 AND 23),
    ADD CONSTRAINT notification_user_settings_daily_hour_check CHECK (delivery <> 'daily' OR digest_hour IS NOT NULL),
    ADD CONSTRAINT notification_user_settings_time_zone_check CHECK (time_zone IS NULL OR (length(time_zone) BETWEEN 1 AND 64)),
    ADD CONSTRAINT notification_user_settings_quiet_check CHECK (
        (quiet_start IS NULL AND quiet_end IS NULL)
        OR (quiet_start BETWEEN 0 AND 1439 AND quiet_end BETWEEN 0 AND 1439 AND quiet_start <> quiet_end)),
    ADD CONSTRAINT notification_user_settings_quiet_days_check CHECK (quiet_days BETWEEN 1 AND 127),
    -- A digest or a quiet window needs the zone it is read in.
    ADD CONSTRAINT notification_user_settings_zone_needed_check CHECK (
        time_zone IS NOT NULL OR (delivery = 'immediate' AND quiet_start IS NULL));

-- hold_until: the end of the hold of a row (a digest slot or a quiet window).
-- next_attempt_at carries the same time, so a held row is not read until then;
-- hold_until only lets the 24 hour expiry count from the later of creation and hold.
ALTER TABLE notification_emails ADD COLUMN hold_until timestamptz;

ALTER TABLE notification_emails DROP CONSTRAINT notification_emails_skip_reason_check;
ALTER TABLE notification_emails ADD CONSTRAINT notification_emails_skip_reason_check CHECK (skip_reason IN (
    'no_mail', 'no_address', 'unproven', 'no_base_url', 'rate_cap', 'expired', 'disabled', 'access_removed', 'read'));
