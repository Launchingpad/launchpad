-- 0211_digest_snoozed_default_zone: LAUN-402 (docs/internal/decisions-T129-step-3.md).
-- 1. notification_emails.skip_reason gets 'snoozed': a digest never mails a row
--    the person snoozed in the inbox (T86). The list is the live one of 0185
--    plus the new word, so every earlier reason stays ('read' included).
-- 2. A digest or a quiet window no longer needs a stored zone on
--    notification_user_settings: with no stored zone the sender reads the
--    person's own time zone preference (user_preferences.time_zone, T115). The
--    API still refuses the save when neither names an IANA zone.

ALTER TABLE notification_emails DROP CONSTRAINT notification_emails_skip_reason_check;
ALTER TABLE notification_emails ADD CONSTRAINT notification_emails_skip_reason_check CHECK (skip_reason IN (
    'no_mail', 'no_address', 'unproven', 'no_base_url', 'rate_cap', 'expired', 'disabled', 'access_removed', 'read', 'snoozed'));

ALTER TABLE notification_user_settings DROP CONSTRAINT notification_user_settings_zone_needed_check;
