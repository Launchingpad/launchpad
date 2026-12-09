# Decisions T115: emoticons, compact density, time format, time zone (LAUN-354)

Ticket LAUN-354 is the follow-up of LAUN-297 (T65). It adds to the rows and files of T65: migration 0203 (it was 0117
while the branch was written; renumbered when develop moved on). The ticket lists four items; three are built, one is
split out. The date format is NOT a setting of this record: develop's `dateFormat` (migration 0160, LAUN-376,
decisions-T128.md: `iso` default, `dmy`, `mdy`) is the only date format. This record had its own `date_format`
column with an `auto` value; it was dropped, and the web time code reads T128's value (#10, #12). Same
rules as T65 #1: one typed column per setting on the `user_preferences` row, a NOT NULL default that is today's
behaviour, a CHECK, own row only, no event, agents `403`, `PUT` partial. Every point is a judgment call unless it
cites another record.

## Emoticons to emoji (migration 0203, `convertEmoticons`, default off)

1. **A fixed table, whole words only** (`web/src/lib/emoticons.ts`): `:)` `:-)` `(:` `:(` `:-(` `:'(` `:D` `:-D`
   `;)` `;-)` `:P` `:-P` `:p` `:O` `:o` `:*` `:|`. The word must stand alone between spaces or line ends.
   So `http://x:)`, `a:)`, `10:30` and `foo(:` never change. `:/` is not in the table: it is the end of every
   link scheme and of many sentences. `B)` and `<3` are not in the table either: they appear in plain prose
   ("option B) ", "x <3 y"), and a wrong change costs more than a missed one.
2. **It runs only when the person types a space or a line break after the emoticon**: the input event must be
   `insertText` with the data `" "`, or `insertLineBreak` or `insertParagraph`. Backspace, Delete, cut, undo, redo,
   paste and drop never convert, and nothing converts while an input method is composing (`isComposing` or
   `insertCompositionText`). It does not run on the last character, so
   `:D` is not turned into `:` plus something half typed, and `:-)` is read whole.
3. **Code is never changed.** A fenced block (``` or ~~~, open at the cursor) and an inline code span (odd number
   of backticks before the word on its line) are skipped. The check is plain text, like the rest of the editors:
   they are `<textarea>` elements (markdown source), not a rich editor. LAUN-290 (the rich editor) will need the
   same rule on its own model; the table and `convertEmoticon` are pure and can move.
4. **Undo is Backspace right after the conversion**, which puts the typed emoticon back. The browser's own undo
   cannot do it, because React sets the value: a conversion (and a Backspace undo of it) clears the textarea's native
   undo stack, so Cmd or Ctrl plus Z after it may not step back through earlier typing. The caret is put back with
   `flushSync` and `setSelectionRange` right after the render, so it stays where the person typed. Any other key, or a move of the cursor, ends the chance.
5. **Where:** the new comment box, the edit-comment box, the issue description editor and the description of the
   create dialog. Not titles, not the project dialog, not search fields.

## Compact density (`density`: `default` or `compact`)

6. **Only the height changes.** `data-density="compact"` on `<html>` (set from `public/theme-init.js` before first
   paint, mirrored in localStorage `launchpad-density`, applied by `ThemeSync` like T65 #8) sets the one variable
   `--row-min` (28px). The issue list row reads `min-height: var(--row-min, 36px)`, so with the default nothing
   sets it and the Linear look stays pixel-identical. The row height is the same variable in all three themes (no
   theme overrides `.row` height), so no per-theme design is needed.
7. **No colour token is touched**, so `themeContrast.test.ts` and `focusCss.test.ts` stay unchanged and green; a
   test asserts the compact block holds no colour, background, border or outline. The prefs.css test (every
   selector starts with a gating attribute) now skips `@media` lines and accepts `data-density`.
8. **A touch screen keeps 36px.** `@media (pointer: coarse)` puts `--row-min` back to 36px: a finger needs the
   target (the old comment on the row says so).
9. **Not done: other lists.** Board cards, the projects list, the inbox and sub-issue rows keep their size. Only
   the issue list row (the one place with a fixed row height token) is compact. A later record may add them.

## Time format, time zone (`timeFormat`, `timeZone`; the date format is T128's `dateFormat`)

10. **Values.** `timeFormat`: `auto`, `12h`, `24h`. `timeZone`: `auto` (the browser's zone) or an IANA name. Both
    default to `auto`, which is byte for byte the old output. The date part of a time follows T128's `dateFormat`:
    `iso` (the default) keeps the browser's own date text, `dmy` and `mdy` give 20/11/2026 and 11/20/2026. There is no
    `auto` date value and no second date column.
11. **The server checks the zone name** against the zone database (`time.LoadLocation`, data embedded as in
    LAUN-56), and accepts only `auto`, `UTC` or an `Area/City` name; the CHECK in the database only bounds the
    shape (`^[A-Za-z][A-Za-z0-9_+/-]{0,63}$`). A bad name is `400 validation_failed`.
12. **Applies in the web app only.** `lib/time.ts` (`fullDate`, `shortDate`, and new `mediumDate` for the settings
    tables) reads the three values (`dateFormat` from T128, `timeFormat`, `timeZone`). The relative times ("5m") are zone-free and unchanged. Calendar days of cycles,
    projects and due dates stay UTC dates (they are dates, not instants). The browser's own `<input type="date">`
    keeps the browser's format (see T65 #9).
13. **No flash and no remount.** The values are mirrored in localStorage (`launchpad-date-formats`, each field
    checked when read) and read when `lib/time.ts` loads, so the first paint already uses them; `ThemeSync` sets them
    when the server answers and every mounted date redraws (see Notes).
14. **Unknown zone in the browser:** falls back to the browser's zone and never throws (a zone the server knows
    but an old browser does not).

## Notes

- **Terminal and compact density:** Terminal already has 28px-high list rows, so compact density changes nothing in
  Terminal. Linear and Paper change from 36px to 28px.
- **Sign-out:** no preference mirror in localStorage (look, font size, underline, pointer, and now density and the date and
  time formats) is cleared on sign-out; there is no cleanup path for any of them. They hold only a display choice, never a
  secret, and the server answer replaces them at the next sign-in. A shared browser can show the previous person's
  display choices until then. Not changed here; one cleanup for all the mirrors would be a separate ticket.
- **Date views draw again:** `lib/time.ts` is a small store (`useDisplayFormats`, `useSyncExternalStore`). Each
  component that shows a date calls the hook, so a mounted view redraws when the preferences arrive after sign-in or
  change. A new component that shows a date through `fullDate`, `shortDate` or `mediumDate` must call it too. The
  date and the time are joined with a space, not a comma, because not every locale uses one.

## Not built, and why

15. **Time zone for server-side sending** (digests, quiet hours, the T13 notification rules): LAUN-295 (MR !328)
    is not merged, so there is no digest or quiet hour to use it. The value is stored and returned now; the
    notify code must read `timeZone` when LAUN-295 lands. Follow-up, to do with LAUN-295. The OpenAPI text says
    so. Mail and push text have no dates today, so nothing else changed.
16. **Home view as a saved view (`view:ID`):** waits for LAUN-253 (Views); not touched here. Follow-up.
17. **Compact density for lists other than the issue list** (#9). Follow-up if wanted.
