# T82 decisions (LAUN-294): inbox UI, priority tab, grouping, search, keys

Web only. No server change, no migration, no route, no event. The rules of
the inbox itself (rows, archive, read, no comment text, agents get no inbox)
stay in `decisions-T13-notifications.md`; every notification route still
answers `403` for an agent (`refuseAgents`), and this change adds none.

## Where the settings live

1. **Device storage, not the server.** The display options are kept in
   `localStorage` under `launchpad.inbox.v1:<org>:<user>`, like the My issues
   tab (T61). The ticket says "remembered view / preferences". The view
   preference table (LAUN-171) has a fixed shape (layout, sort, board
   columns) and `/me/preferences` holds theme and what's-new only. A server
   store would need a migration (0072, merging after 0054 to 0071), so it is
   left for a follow-up. Result: nothing is sent, so there is no event and no
   agent route. A bad or missing value falls back to the defaults. The
   settings do not follow the person to another device.
2. **Values are validated on read.** An unknown kind, group or badge mode is
   dropped. No notification text is ever stored.

## What is built

3. **Scope tabs: Priority and All activity.** A second tab group next to the
   Unread / All / Archived filter (so the word "All" is not used twice). The
   scope is applied in the browser to the loaded rows. The remembered scope is
   the last one used. Default: All activity.
4. **The Priority rule is a set of kinds.** Default: `assigned` and `mention`.
   The person can tick any of the six kinds in Display options. "Review
   requests" from the ticket is NOT built: the inbox has no such kind (the
   consumer does not create one). Add the kind there first.
5. **Display options.** One "Display" button opens a panel of native controls:
   Show unread first (stable: unread rows before read ones, newest first in
   each part), Group by (None, Issue, Type, Day), Badge (Count, Dot, Off) and
   the Priority kinds. Default: unread first off, no grouping, Count.
6. **Grouping.** Groups are headings (`h2`, inside a `li` with
   `role="presentation"`, so the list keeps only rows as items). Order: Issue
   by newest row; Type in a fixed order; Day newest first, by the local date.
   A project reminder groups under its project name. J and K walk the rows in
   shown order, across groups.
7. **Badge mode.** Count is the digits (as before). Dot is a small mark with
   the same screen-reader words. Off hides the badge. The count is still the
   server's unread count (`/notifications/unread-count`), never a count of
   the loaded rows.
8. **Quick search.** A search box on the page filters the loaded rows by
   title, identifier, type (the kind words), team key, state name and the
   actor name. `/` focuses it; `Esc` in the box clears it, then leaves it.
   Assignee, project and priority are NOT searchable: the inbox row does not
   carry them (`InboxIssue` has title, identifier, team key, state name). It
   needs an API change first.
9. **Keys** (page and popover list): `J` / `K` move, `Enter` opens, `E`
   archives, `U` toggles read, new: `R` marks all read (the same call as the
   button), `Shift+S` unsubscribes from the issue of the focused row (the
   `useBulkSubscription` rule of T61: remove the stored row, or mute when an
   implicit reason holds), `/` search. `G` then `I` (within one second) opens
   the inbox from anywhere in the app (the shell). Keys never fire while a
   field has focus or a dialog is open (`useHotkeys`). The help dialog lists
   them.
10. **Not built.** "Show snoozed" (no snooze feature yet). "Delete read"
    (there is no delete route for a notification; a delete would be new data
    loss, so it needs its own decision). Review request kind (see 4).
    Server-side storage of the settings (see 1).

## Limits

11. **Client-side filters see loaded rows only.** Scope and search work on the
    pages loaded so far (30 per page). "Load more" stays visible. When a
    filter hides every loaded row and more pages exist, the empty text says
    so and Load more is shown.

## Review round

12. **Mark all read follows the shown rows.** With no scope and no search it is
    one `read-all` call up to the newest loaded row (as before). With the
    Priority scope or a search it reads the SHOWN unread rows one by one (the
    button says "Mark shown as read"), so a hidden row is never cleared. It is
    off in Archived.
13. **Keys and panel.** `r` and `R` (Shift+R) both mark read; the help and the
    page hint say Shift+R. G then I works in any case; any key between G and I
    disarms it (a capture listener keeps the last two keys). Shift+S shows a
    Resubscribe action in the toast and, on a row with no issue, says so. A
    storage that refuses the write keeps the choice in memory for the page.
    The Display panel closes on Esc (focus on the button or inside) and on an
    outside press. A line "Searching loaded notifications" shows while the
    scope or a search is on and more pages exist; Priority with no kinds says
    "No kinds selected".
