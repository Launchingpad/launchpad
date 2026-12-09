-- LAUN-235: a person's own display preferences (docs/internal/decisions-T42-themes.md).
-- user_preferences has no org_id (install-wide, per user), so these name no tenant table.

-- name: GetUserPreferences :one
-- scope: none
SELECT theme, whats_new_seen, home_view, first_day_of_week, name_display, submit_key,
       auto_assign_new, auto_assign_start, font_size, underline_links, pointer_cursor, date_format,
       convert_emoticons, density, time_format, time_zone, inbox_prefs
FROM user_preferences WHERE user_id = $1;

-- A partial write (decisions-T52 #4, decisions-T65): a NULL argument leaves the column alone.
-- name: PatchUserPreferences :one
-- scope: none
INSERT INTO user_preferences AS p (user_id, theme, whats_new_seen, home_view, first_day_of_week, name_display,
                                   submit_key, auto_assign_new, auto_assign_start, font_size, underline_links, pointer_cursor, date_format,
                                   convert_emoticons, density, time_format, time_zone, inbox_prefs)
VALUES (@user_id, COALESCE(sqlc.narg('theme')::text, 'linear'), sqlc.narg('whats_new_seen')::text,
        COALESCE(sqlc.narg('home_view')::text, 'issues'), COALESCE(sqlc.narg('first_day_of_week')::smallint, 0),
        COALESCE(sqlc.narg('name_display')::text, 'full'), COALESCE(sqlc.narg('submit_key')::text, 'mod-enter'),
        COALESCE(sqlc.narg('auto_assign_new')::boolean, false), COALESCE(sqlc.narg('auto_assign_start')::boolean, false),
        COALESCE(sqlc.narg('font_size')::text, 'default'), COALESCE(sqlc.narg('underline_links')::boolean, false),
        COALESCE(sqlc.narg('pointer_cursor')::boolean, false), COALESCE(sqlc.narg('date_format')::text, 'iso'),
        COALESCE(sqlc.narg('convert_emoticons')::boolean, false), COALESCE(sqlc.narg('density')::text, 'default'),
        COALESCE(sqlc.narg('time_format')::text, 'auto'), COALESCE(sqlc.narg('time_zone')::text, 'auto'), sqlc.narg('inbox_prefs')::jsonb)
ON CONFLICT (user_id) DO UPDATE SET
    theme = COALESCE(sqlc.narg('theme')::text, p.theme),
    whats_new_seen = COALESCE(sqlc.narg('whats_new_seen')::text, p.whats_new_seen),
    home_view = COALESCE(sqlc.narg('home_view')::text, p.home_view),
    first_day_of_week = COALESCE(sqlc.narg('first_day_of_week')::smallint, p.first_day_of_week),
    name_display = COALESCE(sqlc.narg('name_display')::text, p.name_display),
    submit_key = COALESCE(sqlc.narg('submit_key')::text, p.submit_key),
    auto_assign_new = COALESCE(sqlc.narg('auto_assign_new')::boolean, p.auto_assign_new),
    auto_assign_start = COALESCE(sqlc.narg('auto_assign_start')::boolean, p.auto_assign_start),
    font_size = COALESCE(sqlc.narg('font_size')::text, p.font_size),
    underline_links = COALESCE(sqlc.narg('underline_links')::boolean, p.underline_links),
    pointer_cursor = COALESCE(sqlc.narg('pointer_cursor')::boolean, p.pointer_cursor),
    date_format = COALESCE(sqlc.narg('date_format')::text, p.date_format),
    convert_emoticons = COALESCE(sqlc.narg('convert_emoticons')::boolean, p.convert_emoticons),
    density = COALESCE(sqlc.narg('density')::text, p.density),
    time_format = COALESCE(sqlc.narg('time_format')::text, p.time_format),
    time_zone = COALESCE(sqlc.narg('time_zone')::text, p.time_zone),
    inbox_prefs = COALESCE(sqlc.narg('inbox_prefs')::jsonb, p.inbox_prefs),
    updated_at = now()
RETURNING theme, whats_new_seen, home_view, first_day_of_week, name_display, submit_key,
          auto_assign_new, auto_assign_start, font_size, underline_links, pointer_cursor, date_format,
          convert_emoticons, density, time_format, time_zone, inbox_prefs;
