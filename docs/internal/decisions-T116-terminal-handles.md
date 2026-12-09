# T116: Terminal flourishes, round two (LAUN-356)

Builds on `decisions-T42-themes.md` #25 to #27 (LAUN-238). Web only, no migration, no API change.

1. **Chosen: `@handle` for the assignee in issue rows and board cards.** The Terminal theme draws `@username` in place
   of the initials. `Avatar` gets an opt-in `handle` prop (class `handle`, attribute `data-handle`); only the issue row
   and the board card set it, because other places (menus, pickers, comments) have no room.
2. **The DOM keeps the initials; the mark is generated.** The initials get `font-size: 0`, and `::after` draws
   `'@' attr(data-handle)` with empty alternative text. The avatar stays `aria-hidden`. In an issue row the person's name
   is already read (the `sr-only` span and the `title`) and is unchanged. A board card never had an assignee name
   (the avatar was `aria-hidden` there too), so that is no regression. The generated `@handle` text cannot be
   selected or copied, and the zero-size initials cannot be selected with the mouse; they stay in the DOM for select-all
   and for assistive tools. The handle is the
   username the API sends; the visible text and the data attribute are the same string.
3. **Layout.** The row grid gets a third theme variable, `--row-who` (default `28px`, Terminal `96px`), like
   `--row-state` and `--row-date` (T42 #19). The default is unchanged, so Linear and Paper stay pixel-identical. A long
   handle is cut with an ellipsis at 12ch (the cap is on the `::after`, not on the font-size 0 box, where `ch` would be
   0px) so it cannot push the identifier or the copy menu in a board card. In the phone row the assignee cell is clipped
   at 8ch (a hard clip, no ellipsis) so the title is not squeezed. `overflow.layout.test.ts` pins the new template.
4. **Without a username** (or without `handle`) nothing matches and the initials stay.
5. **Not built, still deferred** (each needs its own change; none is a small CSS rule): the column header row (one grid
   shared with the drag handle and the LAUN-233 custom columns; it needs a header element in the list and a header
   per custom column); `[online]` (no status source in the web app); `> ` inside text fields (a wrapper per input, a
   caret and autofill test); the `~/acme/launchpad/issues` path (the org and page name must be in the DOM text);
   lower case for headings and sidebar links (user content). The ticket stays open for these.
6. **Checks.** `themeFlourish.test.ts` covers the new rules (gate, alt-text twin); `themeContrast.test.ts` is
   unchanged (no colour token changed; the handle uses `--muted` on `--bg`, an existing pair).
