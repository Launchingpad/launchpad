-- 0160_date_format_preference: LAUN-376 (docs/internal/decisions-T128.md).
-- One more own preference on the row of 0044 and 0104: how dates read in fields and labels.
-- The default `iso` is today's behaviour. Same rules as the other columns: own row only, no org_id, no event.
ALTER TABLE user_preferences
    ADD COLUMN date_format text NOT NULL DEFAULT 'iso',
    ADD CONSTRAINT user_preferences_date_format_check CHECK (date_format IN ('iso', 'dmy', 'mdy'));
