# Decisions T123: search in the web app (LAUN-371)

Request: the Cmd+K palette on `GET /search`, recent searches and recent issues (private, agents 403,
no event), and an in-view Cmd+F quick filter. The API is `decisions-T91-search.md` (LAUN-291, open
MR !321: this change is stacked on its branch). Every choice below is the recommended option.

## Palette

1. **Issues and projects, no documents.** The palette asks `GET /search?type=issue,project&limit=10`.
   The web app has no page for a document yet, so a document hit would be a dead row. When a
   documents page exists, add `document` to `type` and a route. The API and the MCP tool still search documents.
2. **Snippets are text nodes.** Each segment is a `<span>`, a matched run is `<mark>`. No
   `dangerouslySetInnerHTML`; markup in stored text shows as text (a test checks it). `<mark>` uses
   `--selected` and `--text`, so it holds in all three themes (no new colour token).
3. **Team scope stays (LAUN-114).** On a team page the palette sends `team=KEY`; the "All teams" button
   and the ticket-number rule are unchanged. A hidden team is not offered (the team list is already scoped).
4. **Debounce 180 ms, `retry: false`.** A failed or slow (`503`) search shows "Search failed. Try again."
   The result list of an older text is not shown under a newer one.
5. **Actions still filter locally.** The commands (Create issue, Go to, themes) keep their substring
   filter and sit below the results.
6. **A11y.** The combobox, listbox and `aria-activedescendant` are as before. A `role=status` region
   (visually hidden) says "N results" after each search. Highlight is bold plus a tint, not colour alone.

## Recents (private rows)

7. **Server side, one table, migration 0139.** `search_recents` (org, user, `kind` query or issue, the
   text or the issue id, `used_at`). It follows the person across devices, like the remembered views
   (T23). Composite foreign keys to `org_members` and `issues` with `ON DELETE CASCADE`, so removing
   a member or an issue removes the row. The `move` registry copies it (`ModeCopy`).
8. **Routes.** `GET`, `POST`, `DELETE /orgs/{org}/me/search-recents`. Every route is `refuseAgents`
   (`403 forbidden`). No event, no `Idempotency-Key` (the POST is an upsert: a repeat moves the row to
   the top; the DELETE is a no-op when empty). Another member's rows are never readable: every query
   has `org_id AND user_id`.
9. **Cap and order.** 10 rows per kind, person and org; the oldest are trimmed in the same transaction
   under an advisory lock. The list is newest first; the palette shows 5 of each.
10. **When a row is written.** Choosing a search result stores the typed text (2 or more characters) and,
    for an issue, the issue. Opening a recent issue moves it to the top. Typing alone stores nothing.
    A recent search fills the box again (it does not run anything).
11. **Team access (T20).** The recent-issue list joins the issue and passes `teamScope`: an issue whose
    team the person lost shows nothing (no placeholder). The POST of an issue the caller cannot see, an
    unknown id or another org's id is the same `400 validation_failed` ("unknown issue"); nothing is
    stored (T20 #10 for a body reference). A recent search text is the person's own text, so it is
    returned as stored.
12. **Query text is never logged.** The handlers log nothing about it (a test greps the log). This is
    the one exception to T91 #18 ("nothing is stored"): the person's own text, in a private table.
13. **Clear.** The palette offers "Clear recent searches and issues" (`DELETE`, whole org).
    No per-row delete in this change.

## Cmd+F on a list

14. **Focus, not a second filter.** On an issue list (All issues, My issues, a team, a product, a
    cycle, a project) Ctrl/Cmd+F focuses and selects the list's own search box (the `query` filter,
    server side, in the URL). The box is a quick filter already; a second one would only confuse. The
    list's `query` stays a substring match (T91 #10). A second press while the box has focus, a press
    with a dialog open (the palette included) or with no list on the page is left to the browser's find.
15. **No new shortcut text to learn.** The box has the title "Filter this list (Ctrl or Cmd+F)" and
    `aria-keyshortcuts`.

## Not built

16. Documents in the palette (needs a page), `@user` and state shortcuts (LAUN-288), a per-row delete
    of a recent, MCP tools for recents (agents get no recents).

## Review round

17. **Cmd+F key.** On a Mac only Cmd+F counts (Ctrl+F is cursor-forward in a text field); elsewhere only
    Ctrl+F. A text field (a filter popover input, an inline edit, the box itself) keeps its key, so the
    second press reaches the browser's find.
18. **No flicker.** The palette keeps the previous hits while the next text is fetched and shows
    "Searching…" in the empty row while the text has not settled.
19. **State icon.** `GET /search` gives no state colour, so every search hit draws its state icon in
    `currentColor` (neutral); recent issues carry the colour from their own list. No API change.
20. **Clear row** has its own header, "Clear recents".
21. **Text rules.** A recent search is unique per person ignoring case (the newest spelling is kept); a
    text with a control character (newline, tab, ESC) or only blanks is `400`. The migration CHECK
    rejects blank text too. Migration 0139 was edited in place: it has not shipped.
22. **`DELETE /me/search-recents` stays `noneRule`.** The `ownRule` Test B sample expects a 200 body;
    the DELETE answers 204 and holds no team row, so the none rule is the honest one.
