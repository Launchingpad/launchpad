# T75 decisions (LAUN-262): issue description history

An issue keeps earlier versions of its description. A reader who can see the
issue can list them, read one and compare it with the live text; a writer can
restore one. This note lists the judgment calls. The wire shapes are in
`server/api/openapi.yaml`.

## Model

1. **One table.** Migration 0170 adds `issue_description_versions` (`id`,
   `org_id`, `issue_id`, `author_id`, `description`, `created_at`). The
   reference to the issue is the composite `(org_id, issue_id)` foreign key with
   `ON DELETE CASCADE`: a hard issue delete (T32) takes its versions with it.
   `author_id` references `users` with `ON DELETE SET NULL` (as `issue_activity`
   does), so a deleted user does not delete history. The down drops the table
   (every stored version is lost; the live descriptions stay).
2. **A row is the text an edit left.** The newest row equals the live
   description, except after a direct writer (something that changes
   `issues.description` without a version, such as the Linear importer's upsert).
   That is repaired at the next edit: when the newest row differs from the text
   being replaced, that text is stored first (author unknown), so the history
   shows B, C, D after an edit to B, a direct write of C and an edit to D. A new issue with a description writes its first row. An update
   whose description changes writes a row inside the update transaction, before
   the event (`events.Emit` stays the last statement). The hook is one call in
   `UpdateIssue` and one in `CreateIssue` (`recordDescriptionVersion`).
3. **Backfill.** The migration copies each non-empty live description into one
   row with a NULL author and the issue's `updated_at`: the author of that text
   is not known. The API shows `author: null`; the web shows "Earlier version".
   An issue with no row yet (an import, which writes issues with raw SQL) gets
   the text that is being replaced stored first, the same way, at its first edit.
4. **The 3 minute rule.** An edit by the SAME author, when the newest row is
   under 3 minutes old, replaces the text of that row instead of adding one (the
   window is anchored at the row's first edit, so it never grows). A different
   author, or a NULL author, always adds a row. The prune runs after a fold too
   (a fold can swap a small row for a 200,000 character one). This is Linear's rule and bounds
   the storage. The first edit of an issue by its creator within 3 minutes of
   creating it therefore replaces the created text.
5. **Caps and the prune rule.** At most 50 rows and 2 MiB of text per issue
   (`maxDescriptionVersions`, `maxDescriptionVersionBytes`). After each insert,
   one query deletes rows from the OLDEST end until both hold. The newest row (the
   live description) is never deleted, even when it alone is larger than 2 MiB (a
   description is at most 200,000 characters). Pruning only touches this table:
   it never touches `issues.description`.
6. **Empty text.** Clearing a description writes an empty version, so a restore
   can bring the text back. A new issue with an empty description writes no row.

## Access

7. **Routes.** `GET /issues/{issue}/description-versions` (list, newest first,
   NO text), `GET .../{version}` (one, with the text) and `POST
   .../{version}/restore`. Reads need read scope and sight of the issue (agents
   too: they can read the issue). Rules are in `internal/api/teamrules.go`; each
   query carries `-- scope: resolved` (the service resolves the issue with the
   caller's access first). A hidden or other-org issue is `404`; a version of
   another issue is `404`; a malformed version id is `404`.
8. **No pagination.** The list is at most 50 small rows.
9. **Restore is a normal update.** Write scope, `Idempotency-Key` after the scope
   check, no body. It calls `UpdateIssue` with the version's text, so the issue
   version moves, one `issue.updated` event (`changes: ["description"]`) and one
   activity row (kind `description`, no text) are written, and a NEW version is
   added: a restore never folds into the newest row and never rewrites an old
   one. Restoring the text the issue already has changes nothing. A restore
   reads the version, then updates in a second transaction: a version pruned in
   between is a `404`.
10. **No text in events, logs or activity.** The event payload is
    `id, changes, version, identifier, ...` as for any issue update. The
    description (and so the history) is user content, not a secret, but it is
    never copied into the change feed. It is also NOT a secret that gets
    purged: the history RETAINS text that was removed from the description
    (a pasted password, a name), and any reader of the issue can read it,
    agents too. See "Known limits" and #14.
11. **No event for the history.** A version row is derived from an issue update,
    which already has its event. No new event type; no notification; no MCP tool
    (the ticket does not ask for one).

## Move bundle

12. The table is `ModeCopy` in `internal/move/registry.go` (LAUN-248): the rows
    travel as they are.

## Web

13. The issue page has "Description history" (a button next to the description
    and in the issue menu). A dialog lists the versions (time, author, size) and
    shows a line diff against the live description for the selected version, with
    a Restore button. Restore asks for no confirmation: it is undoable (it adds a
    version). The list is a listbox: arrow keys, Home and End move; the Restore
    button restores (Enter does not, so a stray key never restores); Escape closes; focus returns to the opener. A diff row has a text
    marker (+ / -), not only a colour. Both texts are shown as plain text.

## Clear history (admin)

14. **`DELETE /issues/{issue}/description-versions`**, admin scope, 204, no
    body, no `Idempotency-Key` (a repeat is a no-op, as for T32). It deletes every
    version except the newest, which is the live text (if a direct writer left the
    newest row stale, that row is set to the live text). The issue does not
    change, so there is NO event and no activity row; nothing is logged but ids.
    A hidden or other-org issue is `404`. This deletes data the ticket did not
    describe, so it is org-admin only (`adminRule`, the T32 rule) and it is the
    only way to purge removed text short of deleting the issue. The web button
    and the org-wide purge came with LAUN-359 (decisions-T111).

## Known limits

- **Retention.** The history keeps removed text. Any reader of the issue (agents
  too) can read it. The move bundle (LAUN-248) and the backups copy the table as
  they copy the issues. The purges are #14 (per issue, web and API), the org-wide purge
  (decisions-T111) or the issue delete.
- **Restore is last write wins.** A restore overwrites the description even when
  someone else edited it after the restore dialog loaded (no `version` check). The
  overwritten text is saved as a version first, so it can be restored back.
- **Parallel edits.** Two edits of one issue serialise on the issue row lock; two
  edits by one author within 3 minutes fold into exactly one row.
- **The backfill in migration 0170** reads every issue once (a full scan) and
  copies each non-empty description, so the database grows by the total
  description bytes and the first boot after the upgrade is slower on a large
  install. The down drops the table.

## Choices the ticket left open

- Restore needs write scope only (a member who can edit the description can
  restore); no admin scope.
- Fold on author, with the first edit anchoring the window.
- 50 rows and 2 MiB; line-based diff on the web (no new dependency).
- Backfill with a NULL author instead of the issue creator (not known).
