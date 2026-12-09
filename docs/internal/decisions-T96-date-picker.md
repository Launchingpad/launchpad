# Decisions T96: date picker and first day of the week (LAUN-353)

Ticket LAUN-353, a follow-up to LAUN-297 (decisions-T65 #9, which said a custom picker "would read
`firstDayOfWeek` from `useMyPrefs`"). Web only: the preference exists on the server, there is no migration, no
route and no OpenAPI change. Every point is a judgment call unless it cites another record.

1. **A small in-repo component, no dependency.** `ui/DatePicker.tsx` (`DateField`, `DateGrid`) and
   `lib/dates.ts` (the date maths). The browser's own `<input type="date">` takes its first day from the browser
   and a page cannot set it, so it is replaced everywhere it was used: the issue due date (create dialog, More
   panel), the project start and target date pills, the milestone target dates of the project dialog, and the two
   cycle dates of "Change dates". The project update schedule has weekday lists, not date fields (T65 #9); it
   already follows the first day.
2. **The value does not change.** A field still holds a `YYYY-MM-DD` string or the empty string, so no server
   or payload change. `DateField` is a text field (`inputMode="numeric"`, placeholder `YYYY-MM-DD`) plus a calendar
   button, so typing a date still works. `onChange` fires only with a real day (`2026-02-30` is refused) or with
   `''`; half-typed text stays in the field with `aria-invalid`, and leaving the field puts the last good value
   back, so a form never submits a value that the field does not show.
3. **Where the calendar opens.** Inline, under the field, by default (the project date pill and the More panel
   are already floating panels, and a panel inside a panel would close its parent on an outside click). With
   `popover` it is a `Floating` panel (the milestone rows and the cycle dialog, which are not in a panel).
   ArrowDown in the text field opens it; the button is the second stop of the Tab order; Escape closes only the
   calendar and puts focus back on the button.
4. **Keyboard and screen reader.** The grid is `role="grid"` with a month title (`aria-live`), column headers
   with full weekday names, and day cells as `role="gridcell"` buttons named "Thursday, 19 November 2026" with
   `aria-selected` and `aria-current="date"`. One cell is in the tab order (roving). Arrows move a day or a week,
   Home and End the start and end of the week, PageUp and PageDown a month, Shift plus these a year, Enter or
   Space picks. A move to a shorter month clamps (31 Jan plus a month is 28 or 29 Feb). A "Today" button and
   Previous and Next month buttons are there for the pointer. A day before `min` is `aria-disabled` and cannot be
   picked; typing still can (the server checks the order, as before).
5. **Names and format.** Month and weekday names come from `Intl.DateTimeFormat` (locale `en-GB`, the locale
   the app already uses for days, `formatDay`). LAUN-297 did not add a date format preference, so the text format
   is the ISO form only; the pills keep `formatDay`. A format preference is a follow-up.
6. **Colours.** Only existing tokens (`--accent-solid`, `--on-accent`, `--surface-hover`, `--border-strong`,
   `--muted`, `--text`), the global `:focus-visible` ring (`--focus`). No colour is added, so every theme variant
   and `themeContrast.test.ts` are unchanged.
7. **Date maths is on plain days.** Every step runs on UTC midnight (`lib/dates.ts`), so a daylight-saving change
   in the browser zone cannot skip or repeat a day. The only clock read is `localToday()` (the browser's local
   day); tests pass a fixed `today`.
8. **The personal first day and the team cycle start day.** They are different things and stay separate. The
   picker and any calendar grid follow the PERSON's first day (`firstDayOfWeek`): it is how this person reads a
   week. A cycle keeps the TEAM's start day (T27, `cycleStartWeekday` and the job): its dates are data that the
   team shares, and a personal setting must never change them or the chain of cycles. When a grid shows cycles,
   the cycle's own first and last day are marked on the grid, whatever column they fall in; the grid never
   re-aligns a cycle to the person's week. There is no cycle calendar or overview grid in the app yet, so only the
   picker is built here; marking cycle days on a grid is a follow-up (the "Change dates" dialog is the one place a
   picker shows a cycle's dates, and it shows plain days). When a cycle band or grid lands, it follows this point.
   (The LAUN-301 timeline snaps to Monday today; that is a fixed layout choice, not the person's first day. The
   band that shows cycles must take its columns from the person's first day and mark the team's cycle days.)
9. **Stacked on LAUN-297.** The preference (`useMyPrefs`, `weekdayOrder`) lives in the LAUN-297 branch, which
   was not on `develop` when this was built. This branch is based on it, so the merge request must wait for
   LAUN-297 to merge, then rebase.
10. **Tests of the tab order changed.** The due date field is no longer a segmented native control, so in the
    create dialog's More panel Tab goes input, calendar button, Estimate; and Shift+Tab out of the due field
    closes the panel like any other text field of a panel.

11. **Year range.** The picker moves only between 1900-01-01 and 2100-12-31 (`MIN_DAY`, `MAX_DAY`): every step
    (`addDays`, `addMonths`, week starts) clamps there, so the grid never builds a year before 1 or after 9999.
    `parseDay` is wider (years 1 to 9999), so a stored or typed day outside the picker range stays valid and is
    sent as typed; the calendar opens on the nearest end. `monthGrid` and the labels are tolerant of a day outside
    1..9999 (the plain text, never a throw). Days that may have five digit years are compared as numbers.
12. **Lenient typing.** The text field also reads `YYYYMMDD`, `YYYY/M/D`, `YYYY.M.D` and `YYYY-M-D`
    (`parseTypedDay`, typed text only; a stored value goes through `parseDay`). `YYYY-MM-DD` and the eight digit
    form commit while typing; the others commit on blur or Enter and the text becomes `YYYY-MM-DD`, so it does not
    jump while it is typed. An impossible day is refused as before. The field uses `inputMode="text"`: the
    numeric keypad of iOS and Android has no hyphen key.
13. **Escape and outside press.** Escape with focus in the text field closes only the calendar (the dialog under
    it stays). An outside press closes the inline calendar, as `Floating` does for a panel.
14. **Date inputs on other open branches** (not changed here, follow-up when they merge): LAUN-321 (audit log
    from and to, `type="date"`), LAUN-293 and LAUN-296 (`datetime-local`, which has a time as well and needs its own
    design).
15. **Tests.** The wiring is tested in the project dialog (pills: target `min` against start, Clear; milestone rows:
    typed and picked dates, Enter adds a row, Escape), the cycle dates dialog (a locked first day, a picked last day)
    and the create dialog. The DST test sets `TZ=America/New_York` at run time and first checks that the zone is in
    force (a 23 hour day); where the runtime ignores that, it asserts nothing rather than pass for the wrong reason.
