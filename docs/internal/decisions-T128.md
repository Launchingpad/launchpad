# Decisions T128: date picker follow-ups (LAUN-376)

Ticket LAUN-376, a follow-up of LAUN-353 (decisions-T96). Migration `0160_date_format_preference`. Every point is a
judgment call unless it cites another record.

1. **A date format preference, three values.** `user_preferences.date_format` is `iso` (default), `dmy` or `mdy`
   (`PUT /me/preferences`, `dateFormat`, the `DateFormat` schema). It follows the rules of decisions-T65: own row,
   no `org_id`, no event, agents `403`, a partial write leaves other columns alone. The default `iso` is today's
   behaviour: a date field shows `YYYY-MM-DD` and a day label shows `3 Nov 2026` (`formatDay`). With `dmy` or `mdy`
   the date fields and the day labels both use the numeric form (`03/11/2026`, `11/03/2026`): one choice, one
   rule. The value that the web sends and stores stays `YYYY-MM-DD` in every format (T96 #2); the format is display
   and typing only. Month names in the calendar title stay English (`en-GB`, T96 #5).
2. **Placeholder and text.** The date field shows the day in the person's format and its placeholder names the
   format (`DD/MM/YYYY`).
3. **Typing.** `YYYY-MM-DD`, `YYYY/M/D`, `YYYY.M.D` and `YYYY-M-D` are read in every format (a four digit year
   first is not ambiguous). `dmy` and `mdy` also read the person's own order with `/`, `-` or `.`, a one digit
   day or month, and eight digits (`DDMMYYYY`, `MMDDYYYY`). `iso` reads `YYYYMMDD` as before, and nothing else. The
   field commits while typing only the exact form (the formatted day, or ISO); the loose forms commit on blur or
   Enter and the text then shows the person's format (T96 #12).
4. **Date-time variant (`DateTimeField`).** The picker's `DateField` plus a native `type="time"` field. The value is
   `YYYY-MM-DDTHH:mm`, the string a `datetime-local` input held, so a caller that makes an instant from it does not
   change. A new day gets `defaultTime` (09:00) when no time is set; the time field is disabled until a day is set;
   clearing the day gives `''`. The native time input keeps the phone's or browser's 12 or 24 hour habit and its
   own touch picker. The date part follows the date format and the first day of the week.
5. **Cycle marks.** `DateGrid` and `DateField` take `marks` (day to a label). A marked day has a bar under the day
   (token `--accent-solid`, no new colour) and its accessible name gets the label (`Sunday, 15 November 2026, Cycle 4
   ends`), so the mark is not colour alone. The "Change dates" dialog of a cycle marks the first and last day of every
   cycle of the team (`cycleMarks`), whatever column they fall in; the grid never re-aligns a cycle to the person's
   week (T96 #8). Several marks on one day join with `; `.
6. **What waits for other branches.** On the base of this work (LAUN-353, stacked on LAUN-297) the code for these
   does not exist, so they are NOT changed here and each needs a small follow-up when its branch merges:
   the LAUN-301 timeline (snap to the person's first day, cycle marks: use `startOfWeek(day, firstDayOfWeek)`
   and `cycleMarks`); the LAUN-321 audit log from and to filters (swap `type="date"` for `DateField`); the LAUN-293
   snooze and LAUN-296 Pulse (`datetime-local` to `DateTimeField`, same `YYYY-MM-DDTHH:mm` value).
7. **Theme and touch check.** No colour is added, so the three themes and `themeContrast.test.ts` are unchanged.
   The marked-day bar and the time field use existing tokens only. The visual check in a browser on a phone was
   not done by the builder (no device); the popover placement is the existing `Floating` (clamped to the viewport,
   T96 #3).
8. **Migration number.** `0160` is the next free number above every number in use on develop and on the open branches
   (it was `0126` while the branch was written; renumbered on the merge of develop).
9. **Review fixes.** A marked day that is also selected draws its bar in `--on-accent`. The loose `dmy` and `mdy`
   forms need a year of 1000 or more, so compact ISO (`20121105`) is never read as a day-first date. A cleared time
   input keeps the last time and sends nothing.

## LAUN-403 (step 3, web only)

10. **Built.** The project timeline snaps its range and week ticks to the person's `firstDayOfWeek` (`rangeOf` and
    `ticksOf` take `firstDay`, default Monday); the audit log (org and platform) From and To filters use `DateField`
    (value still `YYYY-MM-DD`); the snooze and reminder time box (`TimeMenu`, LAUN-293) uses `DateTimeField` with a
    popover calendar (value still `YYYY-MM-DDTHH:mm`, past days still refused by `fromLocalInput`; accessible names
    `Date and time` for the date text field and `Reminder time` for the time field). The call sites pass `ui.input`.
    **The timeline default changes from Monday to Sunday** for a person who never set the preference (the default
    `firstDayOfWeek` is 0): the axis follows the preference, as intended. The timeline body is drawn only after the
    preference has loaded (`useMyPreferences` is no longer pending; a failed read counts as loaded), so the axis does not
    shift once when it arrives.
11. **Not built.** The Pulse date-time (LAUN-296): no date-time input exists on develop. Cycle marks on the timeline:
    the timeline already draws cycle bands, which show each cycle's first and last day, so no `cycleMarks` are added.
    Other native `type="date"` inputs (Insights, Dashboards, Initiatives, Team recurring) are out of scope. The visual
    check in the three themes and on touch was not done (no browser).
