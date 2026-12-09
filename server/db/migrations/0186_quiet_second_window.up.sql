-- 0186_quiet_second_window: LAUN-379 (docs/internal/decisions-T129.md).
-- A second quiet window per person and org, with its own weekdays, on the row
-- 0185 made (T97 #4). Same shape as the first: both times set or both NULL,
-- never equal. A second window needs the first (the first stays the one the
-- older clients know); a window needs the zone, as 0185 says.
ALTER TABLE notification_user_settings
    ADD COLUMN quiet2_start smallint,
    ADD COLUMN quiet2_end   smallint,
    ADD COLUMN quiet2_days  smallint NOT NULL DEFAULT 127,
    ADD CONSTRAINT notification_user_settings_quiet2_check CHECK (
        (quiet2_start IS NULL AND quiet2_end IS NULL)
        OR (quiet2_start BETWEEN 0 AND 1439 AND quiet2_end BETWEEN 0 AND 1439 AND quiet2_start <> quiet2_end)),
    ADD CONSTRAINT notification_user_settings_quiet2_days_check CHECK (quiet2_days BETWEEN 1 AND 127),
    ADD CONSTRAINT notification_user_settings_quiet2_needs_first_check CHECK (quiet2_start IS NULL OR quiet_start IS NOT NULL);
