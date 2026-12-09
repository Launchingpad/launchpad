# Decisions T65: account preferences (LAUN-297)

Ticket LAUN-297 (Linear alignment, "Account preferences"). It lists eight kinds of setting and says "each small;
ship together or one by one". The builder chose a set that is useful and has no privacy or security cost. Every
point below is a judgment call unless it cites another record. Change any of them with a new record.

## The data

1. **One typed column per setting, on the row of T42** (migration 0104 on `user_preferences`), not a JSON blob.
   Each column has a NOT NULL default that is today's behaviour and a CHECK, so the database refuses a bad value
   even if a handler forgets to. Same rules as the theme: no `org_id`, own row only, no event, agents `403`
   (T42 #1 to #5).
2. **The settings.** `homeView` (`issues` default, `my-issues`, `inbox`, `projects`, or `team:KEY`),
   `firstDayOfWeek` (0 Sunday default, 1 Monday, 6 Saturday), `nameDisplay` (`full` default, `username`),
   `submitKey` (`mod-enter` default, `enter`), `autoAssignNew` and `autoAssignStart` (booleans, false),
   `fontSize` (`small`, `default`, `large`), `underlineLinks` and `pointerCursor` (booleans, false).
   `GET /me/preferences` always returns all of them (defaults when no row). `PUT` stays partial (T52 #4): any
   subset, at least one, a field left out or null is not changed, a bad value is `400 validation_failed`, a value of
   the wrong JSON type is the decoder's `400 bad_request`. One upsert query (`PatchUserPreferences`, `-- scope:
   none`) with `COALESCE` per column replaces the two older upserts, so a write of one field never changes
   another. The route, its `noneRule` team rule and its OpenAPI path are the existing ones (extended, not new).
3. **`team:KEY` is a team KEY, not a team id.** The preference is install-wide (T42 #1) and teams belong to an
   org. A key the opened org does not have falls back to `issues`; the Preferences page keeps such a value as an
   extra "not in this organisation" choice so the select stays controlled. The column CHECK allows the team-key
   pattern (`[A-Z][A-Z0-9]{0,9}`, as `teams_key_format`). "A saved view" is not offered: the saved views of LAUN-253
   are not merged yet; a later record may add `view:ID`.
4. **First day of the week defaults to Sunday**, not Monday, because Sunday-first is the order the app already
   has (the project update schedule and the backup schedule list the weekdays); so a person who changes nothing
   sees no change.

## The web app

5. **Names or usernames** is applied in the issue surfaces and the project pages: issue detail (assignee,
   pickers), comments, activity, quick pickers, the filter bar, the create dialog, project lead and project
   updates, the user line in the sidebar, the list row (title and screen reader text), the avatar initials of rows, cards, sub-issues and
   the inbox, the inbox summary line, the board columns grouped by assignee, and the reply button texts
   (`PersonName`, `PersonAvatar`, `personName`). Places not listed still show full names; see "Not done". Pickers show the chosen form as the
   label and the other as the hint, so both stay searchable. Admin pages (members, agents, tokens, team access,
   connected accounts) keep full names, so an admin always sees who a row is, and the Linear import mapper keeps
   its own names. Avatars still use the full name (the initials).
6. **Submit key.** `mod-enter` (default) is the old behaviour. `enter`: Enter sends and Shift plus Enter is a
   new line, in the comment and reply box, the issue description editor and the description of the create dialog
   (its title already sent on Enter). Cmd or Ctrl plus Enter sends in both modes, so a habit does not lose text. An
   input method that is composing never sends. The project dialog is not changed (its fields are short and its
   Cmd plus Enter stays).
7. **Auto-assign is a web app behaviour, not an API rule.** `autoAssignNew` presets the assignee of the create
   dialog to the person unless the link or the board column already chose one (the person can clear it).
   `autoAssignStart` adds `assignee: me` to a state change of ONE issue (the picker, a keyboard change, a board drop of one
   card) when the issue has no assignee and the target state type is `started`. The API, the MCP tools and the git
   workflow never do it, so a script or an agent acts exactly as it asks. A change of several selected issues (the
   quick picker on a selection) and a group drop (`placeMany`) never auto-assign: the person did not pick one issue.
8. **Display switches** go on `<html>` like the look of T42 #6: `data-font-size` (`small`, `large`; none for
   default), `data-underline-links`, `data-pointer`. The CSS is `styles/prefs.css`, after the themes; every rule
   starts with one of these attributes, so with the defaults the cascade is the old one (a test checks it) and the
   Linear look stays pixel-identical. Font size changes the body text size (`--body-size` of the theme, 14px for
   Linear, minus 1 for small, plus 2 for large); text with its own pixel size does not scale (a judgment call:
   no page zoom, it breaks drag maths). Underline applies to inline prose links only (the rule of LAUN-60: a row,
   card or nav link never underlines). Pointer cursor adds the hand to buttons, tabs, options, menu items,
   labelled controls and focusable rows. `public/theme-init.js` reads the mirrors in localStorage
   (`launchpad-font-size`, `launchpad-underline-links`, `launchpad-pointer-cursor`) before first paint, and
   `ThemeSync` writes them once the server has answered, as for the look. Every theme variant keeps its colours
   (no colour token is touched), so `themeContrast.test.ts` is unchanged.
9. **First day of the week** orders the weekday lists of the project update schedule and the backup schedule.
   The date fields are the browser's own `<input type="date">`, whose first day follows the browser and cannot be
   set from a page; there is no custom date picker or cycle calendar yet. A custom picker would read
   `firstDayOfWeek` from `useMyPrefs`.
10. **Pages.** A new Settings > Preferences page (Account group, every member) holds the home view, first day,
    names, submit key and the two switches. Settings > Appearance gets a Display section (font size, underline,
    pointer). A choice shows at once (optimistic cache write in `useSetMyPrefs`); a failed save puts back only the
    field it changed and a toast says so. `useMyPrefs()` returns every field with its default when the GET is
    pending or refused (an agent token), so nothing changes then.
11. **The home view** acts on the org index (`/:org`) only, and the bare `/` now goes there. A spinner shows while
    the preference loads; a refused read (agent) or an unknown team is the old `issues`. Following a link to a
    page never redirects. No in-app link points at the bare `/:org` (the logo and navigation use `/:org/issues` and
    the like), so the redirect cannot re-run by surprise; only the bare address and the sign-in redirect reach it.
    The spinner is kept (not the default list) so a person with another home never sees a flash of the wrong page;
    the cost is one preference read on a cold load, which the shell needs anyway.
12. **LAUN-242.** `adoptOtherTabTheme` now spreads the cached value (T52 #12), so the other tab's theme does not
    drop the new fields; all cache writes go through `withPrefs(old, patch)`.

## Not done (follow-up tickets are filed by the project owner)

13. **Names everywhere else.** Mentions in markdown text, the Linear import mapper, the activity text that other
    people wrote, notification mail, search results and many smaller labels still show full names.
14. **First day of the week is only partly met.** It orders two weekday lists. A custom date picker and a cycle
    calendar that honour it do not exist, and the native date field cannot be set from a page. Not marked as met.
15. **Home view as a saved view** is not offered (needs LAUN-253 views). Not marked as met.
16. **Convert emoticons to emoji**: needs an editor rule (which strings, undo, code spans).
17. **Compact density**: needs a row-height design for every theme.
18. **Date and time format, time zone**: needs LAUN-295 (digests, quiet hours) and a notification rule (T13).

## Merge order

19. Migration 0104 (renumbered from 0057 on the develop merge; open MRs hold 0071 to 0103). Earlier plan: it merges after 0056: favourites 0051, views 0052, project priority 0053, comment threads 0054,
    drafts 0055, Teams chat kind 0056. Renumber to the next free number if the order changes.
