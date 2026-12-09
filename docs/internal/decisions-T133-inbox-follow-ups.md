# T133 decisions (LAUN-362): inbox follow-ups

Follow-up to `decisions-T82-inbox-ui.md` (LAUN-294). Items 1, 2 and 6 of the
ticket are built. Items 3, 4 and 5 are NOT built; the reasons are in the last
section. The rules of the inbox itself stay in `decisions-T13-notifications.md`.

## Server-side display settings (item 1)

1. **One JSON object in `user_preferences`.** Migration `0208`:
   `inbox_prefs jsonb` (NULL: none stored), with a CHECK that it is an object
   of at most 1024 bytes. Same row as the theme (T42): install-wide, own row,
   no `org_id`, no event. `GET /me/preferences` returns it as `inboxPrefs`
   (absent when none); `PUT` takes `inboxPrefs` and a body with only that field
   is valid. Agents stay `403` (`refuseAgentsPrefs`).
2. **Install-wide, not per org.** The device copy of T82 is per org and person.
   The server copy is one per person, the same in every org: the options are
   about how a person reads, not about an org. Recommended option taken.
3. **The whole object is replaced; every field is required and checked.**
   `scope` (all, priority), `priorityKinds` (known kinds, no repeats, may be
   empty), `unreadFirst` (boolean), `groupBy` (none, issue, type, day), `badge`
   (count, dot, off). An unknown field, a missing field or a bad value is
   `400`. A stored value that no longer validates reads as "none stored", so a
   later release that removes a kind cannot break the page.
4. **The device copy stays.** It shows at once (no flash of defaults) and is
   what a person with no server copy has. The server copy wins when it exists.
   When the server has none and the device has one, the web sends it once per
   page load, so the other devices get it. A failed save shows a toast and the
   device copy still applies. The write runs in the same serial queue as the
   theme and the What's new mark (`scope: my-preferences`).

## Search by assignee and priority, and server-side filtering (items 2, 6)

5. **`InboxIssue` gains `priority` (0 none to 4 low) and `assignee`** (the
   `InboxActor` shape, or null). Both are read with the issue, as now; no new
   access rule (the row is already filtered by team access).
6. **`GET /notifications` takes `kinds` and `q`.** `kinds` is a comma list of
   all ten notification kinds (an unknown or empty item is `400`). `q` is at most 200 bytes
   and 8 words, valid text with no control character (else `400`); every word must be found, case-insensitive, in the issue
   title, identifier, team key, state name, priority word (urgent, high,
   medium, low; no word for "no priority"), assignee name or username, project name, the
   kind (also with spaces for `_`), the actor name or username. The `%`, `_`
   and `\` of a word are plain characters (escaped, `ESCAPE '\'`). The filters
   apply before the page cut, so the cursor and "Load more" stay inside the
   filter and every page is covered. The unread count and the stream are not
   filtered (the badge is the whole unread count, T82 #7).
7. **Priority means the kinds of the Priority tab, not the issue priority.**
   The ticket's "Priority and search cover unloaded pages" is about the tab, so
   the tab's kinds go to the server as `kinds`. An issue priority is searched as
   a word (item 2), not as a tab.
8. **The page still narrows the loaded rows at once**, with the same words,
   and sends the search a quarter of a second after the last key. The last rows
   stay on screen while the next answer comes. A narrowed list lives under the
   key of its filter plus `find`, so the stream, a refresh and an access change
   reach it by prefix, and an optimistic read or archive change reaches it too.
   The line "Searching loaded notifications" is gone; an empty narrowed list says
   "Nothing matches".
9. **No index.** The search is a scan of the caller's own rows in one org (the
   `(org, recipient)` filter comes first). A trigram index is not worth its
   write cost at inbox sizes. Revisit if a person has hundreds of thousands of
   rows.

## Not built

10. **Review-request kind (item 3).** A new kind needs a new event for a change
    request that asks a reviewer, a map from the reviewer handle to a person,
    a CHECK rewrite on `notifications.kind`, and a place in the settings, mail,
    push and chat lists. The only link from a handle to a person is a connected
    account, and `decisions-T34-connected-accounts.md` says that link is a claim
    for display, never a permission. Telling a person that a claimed handle was
    asked to review would use the claim for delivery. That is a design decision
    for its own ticket, not a follow-up: it is left out. T82 #4 still holds.
11. **Delete read notifications (item 4).** It is new data loss. The ticket says
    it needs a data-loss decision, and the standing rule says to stop and ask
    before deleting data. No route is added. The read rows can still be archived.
    Retention (`retention.go`) already removes old rows.
12. **Show snoozed (item 5).** It waits for LAUN-293 (snooze), which does not
    exist yet.
