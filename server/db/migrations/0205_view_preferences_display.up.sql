-- LAUN-365 (docs/internal/decisions-T130.md): the display options of an issue page (order, grouping, show or
-- hide, row and card properties; LAUN-289) follow the person to another device. One jsonb object per remembered
-- place. NULL means "never synced": no device has written display options for the place (every row from before
-- this migration). '{}' is a real write of the defaults. The web needs the difference: a null must not wipe a
-- non-default choice that only this device holds. The server checks the keys and values (internal/viewdisplay,
-- at most 4 KiB); the CHECK is the backstop and is looser on purpose: an object, at most 8 KiB.
ALTER TABLE user_view_preferences
    ADD COLUMN display jsonb,
    ADD CONSTRAINT user_view_preferences_display_check
        CHECK (display IS NULL OR (jsonb_typeof(display) = 'object' AND octet_length(display::text) <= 8192));
