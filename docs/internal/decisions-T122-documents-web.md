# T122 decisions (LAUN-381): the documents screen in the web app

The API and the MCP tools had documents (T3, T100). The web had no page for
them. This change adds the screen. It changes no server code, no OpenAPI file
and no migration: the list already filters by `project`, `team`, `issue` and
`cycle` (T100 #6), and every document carries its four parent ids. It stacks on
the LAUN-302 branch (T100), whose parents it shows. Number 0122 was reserved for
a migration; none is needed.

## Pages

1. **Org list.** `/:org/documents`, with a sidebar link under Projects. It lists
   every document the caller sees (`GET /documents` with no parent), newest
   update first, with a title search (`query`), Load more and a badge that says
   where it hangs (Workspace, Project, Team, Issue, Cycle). The badge names the
   kind only: a name would need one more read per row.
2. **Per-parent lists.** One component, `DocumentList`, with one parent each:
   - a project: a Documents tab on the project page (`?tab=documents`; a
     proper tablist, arrow keys move between the two tabs, Issues stays the
     default and keeps its filters in the address);
   - a team: `/:org/team/:team/documents`, a Documents link under the team in
     the sidebar;
   - a cycle: `/:org/team/:team/cycle/:number/documents`, a Documents link in
     the cycle header (the cycle page is one scroll area with the issue browser,
     so a section there would not fit);
   - an issue: a Documents section on the issue page, above the activity.
3. **Document page.** `/:org/documents/:document` (id or slug): title, parent
   (a link for a project or a team; "An issue" or "A cycle" as text, because the
   page has the id only), who and when, the markdown (the shared sanitising
   `Markdown`), and comments. Edit changes the title and the content; Save
   sends the `version` it read (compare-and-swap). A `409 version_conflict`
   keeps the draft on screen, locks Save and offers "Discard my edit and show
   the latest". No silent overwrite and no merge.
4. **Create.** A dialog (title, optional markdown) attached to the parent of the
   list it opens from; the org list makes an org-level document. It sends an
   `Idempotency-Key` per draft (a retry of the same draft reuses it) and opens
   the new document. Moving a document between parents is not in the UI.
5. **Comments.** List (oldest first) and add, with an idempotency key. Edit,
   delete, replies and reactions on a document comment are not built: the issue
   comment component is tied to issue identifiers, and the reaction routes name
   issues, comments and project updates (T48). A follow-up if wanted.

## Rules kept

6. **Team access (T20).** The web adds no check of its own. A hidden document is
   `404` and the page says "Document not found" (the same words as a missing
   one). A team page for a hidden team says "Team not found". The caches are
   under `['org', o, 'documents', ...]`, which is in the `MIXED` set of
   `events.ts`: when the caller loses a team the lists and details are emptied
   and refetched, so no hidden row stays on screen.
7. **Live refresh.** `document.created` and `document.updated` refresh the
   document queries; a comment event refreshes the document comments; an issue
   or project delete refreshes them too (a cascade and a detach, T100 #2, T26).
8. **Themes and a11y.** The new CSS uses the existing tokens only (`--text`,
   `--muted`, `--border`, `--accent`, `--mono`): no new colour, so the three
   themes and `themeContrast.test.ts` stay as they are. Every control is a real
   button or link with a name; errors use `role="alert"`; the dialog is the
   shared `Dialog` (focus trap, Escape).

## Review round

11. **The edit holds its version.** Edit opens with the version it read. A newer
    one that arrives mid-edit shows a notice, but Save still sends the old
    version, so the server answers `409` and nothing is overwritten by accident.
12. **"Save over the latest".** After a `409` the person may overwrite on
    purpose: the button resends the draft with the latest version read. "Discard
    my edit and show the latest" stays. Recommended option: explicit, never silent.
13. **Search is debounced** (250 ms after the last key) so each key is not a request.
14. **Tabs.** On the project page a tab switch unmounts the issue browser: its
    scroll position and open menus are lost; filters and sort survive (the
    remembered view and the address). Home and End select the first and last tab.
15. **Quiet error on the issue page.** A failed documents read there is one
    plain line with Try again, not `role="alert"`, so the page keeps one alert.
16. **Team and cycle deletes** need no document refresh: the server refuses them
    while a document hangs on the team or cycle (T100 #2); only an issue or
    project delete changes documents, and `events.ts` handles both.

## Not done

9. **Version history (LAUN-303, !349)** is not mounted. Its branch is not
   stacked on this base (it needs migration 0118 and the revision routes), so
   its `DocumentHistoryDialog` would call routes that do not exist here. After
   !349 lands: mount the dialog from the document page header. Note that the
   branch also adds `web/src/features/documents/` (`documents.module.css`);
   this change uses `documentsPage.module.css` to avoid a file clash.
10. **Initiatives** (T100 #4) and the rich editor (LAUN-290) stay follow-ups.
