# T117 decisions (LAUN-303): document history and resolvable comment threads

A document keeps earlier versions of its title and content. A reader who can
see the document can list them and read one; a writer can restore one. A
comment on a document can quote a passage, and its thread can be resolved and
reopened. This note lists the judgment calls. The wire shapes are in
`server/api/openapi.yaml`.

This follows the storage rules of the issue description history (LAUN-262,
`decisions-T75-description-history.md`, open MR !306) but it does NOT depend on
that code: the document table, queries and service are written on their own.
A shared helper (one fold and prune routine for both) can follow once both are
merged. Until then the two copies must keep the same numbers (#4, #5).

## Model

1. **One history table.** Migration 0161 adds `document_versions` (`id`,
   `org_id`, `document_id`, `author_id`, `title`, `content`, `created_at`). The
   reference to the document is the composite `(org_id, document_id)` foreign
   key with `ON DELETE CASCADE`. `author_id` references `users` with
   `ON DELETE SET NULL`. Documents get `parent` links in LAUN-302 (migration
   0100, open MR !330); that change adds columns and a table next to
   `documents` and does not touch this table. Every new reference here is the
   composite `(org_id, x_id)` form, so a row cannot point at another org.
2. **A row is the title and content an edit left.** The newest row equals the
   live document, except after a direct writer (the importer). That is repaired
   at the next edit: when the newest row differs from the text being replaced,
   that text is stored first (author unknown). A create writes the first row. An
   update that changes the title or the content writes a row inside the update
   transaction, before the event (`events.Emit` stays last). A change of
   `projectId` alone writes none. The title is stored with the content so a
   restore brings both back.
3. **Backfill.** The migration copies every document into one row with a NULL
   author and the document's `updated_at` (the author of that text is not
   known). The web shows "Earlier version". The migration reads every document
   once; the down drops the table. The backfill DOUBLES the stored text once:
   every document exists in `documents` and in its first version row, and the
   2 MiB cap (#5) is not applied to that first row (it is applied at the next
   write). The down drops the table.
4. **The 3 minute rule.** An edit by the SAME author, when the newest row is
   under 3 minutes old, replaces that row instead of adding one (the window is
   anchored at the row's first edit). A different or NULL author always adds a
   row. A restore never folds. Same numbers as T75 #4.
5. **Caps.** At most 50 rows and 2 MiB (title plus content, in bytes) per
   document (`maxDocumentVersions`, `maxDocumentVersionBytes`). After each write
   one query deletes from the OLDEST end until both hold; the newest row is
   never deleted. Pruning touches only this table.

## Access

6. **Routes** (`teamrules.go`, each query tagged `-- scope: resolved`; the
   service resolves the document with the caller's access first):
   `GET /documents/{document}/versions` (newest first, NO text, no pagination),
   `GET .../versions/{version}` (with the text), `POST .../versions/{version}/restore`,
   `DELETE .../versions`. A hidden or other-org document, a version of another
   document and a malformed version id are `404`.
7. **View and compare.** Compare is done by the client: it reads two versions
   (or one version and the live document) and diffs the text. The server has no
   compare route. The web diff is a line diff (`web/src/lib/lineDiff.ts`).
8. **Restore is a normal update.** Write scope, `Idempotency-Key` after the
   scope check, no body. It calls `UpdateDocument` with the version's title and
   content, so the document `version` moves, one `document.updated` event
   (`changes` names `title` and/or `content`) is written and a NEW history row
   is added. Restoring what the document already has changes nothing. It is last
   write wins (no `version` check); the overwritten text is saved as a version
   first. A restore adds its own row, but a LATER edit by the same author within
   3 minutes folds into that row and overwrites it (#4 applies to every row).
9. **No text in events or logs.** Events carry ids, `changes` and `version`
   only. The history RETAINS text that was removed from the document and any
   reader of the document (agents too) can read it. The only purge is #11.
10. **No new event type, no notification, no MCP tool.** A version is derived
    from an update that already has its event.
11. **Clear history.** `DELETE .../versions`, admin scope (`adminRule`), 204, no
    `Idempotency-Key` (a repeat is a no-op). Deletes every version except the
    newest (re-synced to the live text if stale). The document does not change,
    so no event. It deletes data the ticket did not describe, so it is org-admin
    only, API only (no web button yet).
12. **Move bundle and backups.** Both new tables are `ModeCopy` in
    `internal/move/registry.go`; the backups copy them with the database.

## Comment threads

13. **Side table.** `document_comment_threads` (`org_id`, `comment_id`, `quote`,
    `resolved_at`, `resolved_by`) has a composite foreign key to `comments`
    with `ON DELETE CASCADE`. A row exists for a root comment that has a quote
    or has been resolved. This keeps the `comments` table and its queries (which
    LAUN-302 also changes) untouched.
14. **Quote.** `POST /documents/{document}/comments` takes an optional `quote`
    (1 to 2000 characters), only on a root comment (a reply with a quote is
    `400`) and only on a document (an issue comment with a quote is `400`;
    `PATCH /comments/{id}` with a quote is `400`). The server stores the quote
    as sent and never checks it against the document. When the text changes the
    comment keeps the quote it was made on: the quote is a copy, not a position.
    A position (offsets) is not stored; the editor (LAUN-290) can search the quote
    in the live text to highlight it and shows it beside the thread when the
    text is gone.
15. **Resolve.** `POST /comments/{comment}/resolve` and `.../unresolve`, write
    scope, no body, scoped by the same comment rule as `PATCH /comments/{id}`
    (a hidden comment is `404`). Only the first comment of a thread on a document:
    a reply or an issue comment is `400`. Any writer who sees the document may
    resolve or reopen (not only the author). This includes an agent token with
    write scope: that is intended, an agent can close a thread it answered; the comment shows `resolvedAt` and
    `resolvedBy`. Setting the state a thread already has is a no-op.
16. **Event.** A change emits `comment.updated` with `id`, `issueId`,
    `documentId` and `resolved` (a boolean), as the LAST statement of the
    transaction. The quote and the body are never in an event.
17. **List.** `GET /documents/{document}/comments` adds `quote`, `resolvedAt`
    and `resolvedBy` to each comment that has them. Replies are shown with their
    root; resolving hides nothing on the server (the web decides how to fold).

## Not in this change

- **Subscribe (bell)** for document edits and comments. It needs the T13
  consumer, a table of subscriptions per document and settings, and is a
  separate, larger change. Tracked in LAUN-395.
- **The web page.** No document page exists yet; the document page and the
  history button are in LAUN-395, and the selection UI comes with the editor
  (LAUN-290). This change ships the typed
  client (`web/src/api/documentVersions.ts`) and `DocumentHistoryDialog`,
  tested on their own.
- **A shared fold and prune helper** with LAUN-262.

## Choices the ticket left open

- A side table for thread state instead of columns on `comments`.
- Store the quote, not offsets.
- Any writer, an agent with write scope too, can resolve.
- Title and content are one version.
- 50 rows and 2 MiB, 3 minute fold by author; restore needs write scope.

## Input checks

- A NUL byte (U+0000) in a quote, a comment body, a document title or a
  document content is `400 validation_failed` (Postgres text cannot hold it).
  A quote that is only whitespace is `400` too.
