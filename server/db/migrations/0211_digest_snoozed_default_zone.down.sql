-- Reverses 0211. A skipped row with reason 'snoozed' becomes 'read' (the nearest
-- old reason). A schedule that has a digest or a quiet window and no stored zone
-- gets the zone of the person's preference, or UTC when that is 'auto' or absent,
-- so the old CHECK holds again.
UPDATE notification_emails SET skip_reason = 'read' WHERE skip_reason = 'snoozed';
ALTER TABLE notification_emails DROP CONSTRAINT notification_emails_skip_reason_check;
ALTER TABLE notification_emails ADD CONSTRAINT notification_emails_skip_reason_check CHECK (skip_reason IN (
    'no_mail', 'no_address', 'unproven', 'no_base_url', 'rate_cap', 'expired', 'disabled', 'access_removed', 'read'));

UPDATE notification_user_settings s
SET time_zone = COALESCE((SELECT NULLIF(p.time_zone, 'auto') FROM user_preferences p WHERE p.user_id = s.user_id), 'UTC')
WHERE s.time_zone IS NULL AND (s.delivery <> 'immediate' OR s.quiet_start IS NOT NULL);
ALTER TABLE notification_user_settings ADD CONSTRAINT notification_user_settings_zone_needed_check CHECK (
    time_zone IS NOT NULL OR (delivery = 'immediate' AND quiet_start IS NULL));
