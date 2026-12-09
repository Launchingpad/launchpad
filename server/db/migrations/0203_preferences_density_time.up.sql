-- 0203_preferences_density_time: LAUN-354 (docs/internal/decisions-T115-preferences-density-time.md).
-- More own preferences on the row of 0044, 0104 and 0160: one typed column per setting, a default that is today's
-- behaviour, a CHECK. Same rules: own row only, no org_id, no event, agents have no row.
-- The date format is NOT here: it is date_format of 0160 (LAUN-376, decisions-T128.md).
-- time_zone is 'auto' (the browser's zone) or an IANA name; the API checks the name against the zone database,
-- the CHECK only bounds its shape.
ALTER TABLE user_preferences
    ADD COLUMN convert_emoticons boolean NOT NULL DEFAULT false,
    ADD COLUMN density           text    NOT NULL DEFAULT 'default',
    ADD COLUMN time_format       text    NOT NULL DEFAULT 'auto',
    ADD COLUMN time_zone         text    NOT NULL DEFAULT 'auto',
    ADD CONSTRAINT user_preferences_density_check CHECK (density IN ('default', 'compact')),
    ADD CONSTRAINT user_preferences_time_format_check CHECK (time_format IN ('auto', '12h', '24h')),
    ADD CONSTRAINT user_preferences_time_zone_check
        CHECK (time_zone = 'auto' OR time_zone ~ '^[A-Za-z][A-Za-z0-9_+/-]{0,63}$');
