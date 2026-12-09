# T111 decisions (LAUN-359): clear description history in the web, org-wide purge

Follow-up to LAUN-262 (`decisions-T75-description-history.md`). The history
keeps text a person removed. This ticket adds the web control and an org-wide
purge. No migration: the purge only deletes rows of `issue_description_versions`.
No security or privacy rule is weakened: both purges are admin scope, delete
only derived data, and tighten retention.

## Web

1. **Clear history** is a button in the footer of the description history
   dialog. It shows for org admins only (`useIsOrgAdmin`) and when the issue
   has more than one version. The server stays the control: `DELETE` is admin
   scope (T75 #14), a non-admin gets `403`.
2. **Confirm step.** The button opens a second dialog, "Clear the history of
   X?". It says the earlier versions are deleted for good, that only the current
   text stays and that nobody can restore the old text. Cancel has focus and
   goes back to the history; Escape goes back too. A double activation sends one
   request. A failure shows an alert in the dialog.
3. **No text left in memory.** On success the web drops (`removeQueries`) the
   cached single-version texts of the issue, then refetches the list, and the
   dialog closes.

## Org-wide purge

4. **Route.** `POST /orgs/{org}/description-history/purge`, admin scope (org
   admins only; `adminRule` in `teamrules.go`). Body `{before, team?,
   confirmVersions?}`. It deletes every version with `created_at < before`
   EXCEPT the newest version of each issue (the live text), so an issue never
   loses its current text. Shape chosen: by date, optionally narrowed to one team
   (the recommended shape: it matches how people reason about retention, and
   "by issue" already exists). No "by author": the author of older rows is often
   unknown (T75 #3).
5. **Dry run first.** `?dryRun=true` counts (`versions`, `issues`) and writes
   nothing. A real run REQUIRES `confirmVersions`, the count of the dry run
   (`400 validation_failed` without it). The delete and the count check run in
   one transaction: when the number of deleted rows differs from
   `confirmVersions` the transaction rolls back and the answer is `409 conflict`
   (the data changed since the dry run). `before` is required and not in the
   future.
6. **A kept newest row that is stale** (a direct writer changed
   `issues.description`, T75 #2) and is older than `before` is set to the live
   text, as clear does. A stale newest row that is NOT older than `before` is
   left alone (so "no removed text in the kept row" holds only for rows older
   than `before`). This refresh is not counted in `dryRun` or `confirmVersions`:
   both count deleted rows only.
   **Locks.** The purge first row-locks (`FOR UPDATE`, id order) every issue it
   touches, then deletes and refreshes, so a concurrent edit of one of them
   waits and a kept row cannot end older than the live text. A large purge
   holds those row locks for the whole transaction: edits of those issues wait
   until it ends. Run a big purge in a quiet period, or narrow it with `team`.
7. **Team.** `team` is a key or an id. An unknown team or a team of another org
   is `400 validation_failed` (a body reference). Rows of another org are never
   touched: every query filters by `org_id`.
8. **No event, no activity row, no notification, no `Idempotency-Key`.** The
   history is derived data and the issues do not change (as T75 #14); a repeat
   deletes nothing more. One audit log line holds the org, the actor and the
   counts (`audit: description history purged`): no text, no title, no id of a
   version. The answer holds counts only.
9. **No web page for the org-wide purge.** The ticket asks for the route; an
   admin uses the API (dry run, then the real run). A web page can follow.
10. **Move bundle and backups.** The table is `ModeCopy` (T75 #12) and a dump
    holds it. `docs/deploy.md` now says so in "Backup and restore" and "Move to a
    new server": purge before an export or a backup if removed text must not
    travel, and old dumps keep their copy until `BACKUP_KEEP_DAYS` removes them.
