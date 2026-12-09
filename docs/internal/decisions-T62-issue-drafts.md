# Issue drafts, saved on the server (LAUN-266, step two)

Step one (a draft kept in the browser) is in `web-decisions.md`, "Local drafts". Step two keeps a copy on the
server, so a draft follows the person to another device, and adds the Drafts page. Migration `0165_issue_drafts`
(renumbered from 0055 on 2026-11-20: develop already holds 0070, and golang-migrate applies only versions above the database's current one, so a number below it would be skipped; 0071 to 0104 are held by other open MRs, merge this one after any that must come first).

1. **Table `issue_drafts`**: `id` (a UUID the client makes), `org_id`, `user_id`, `team_id` (nullable),
   `title`, `description`, `state` (a workflow state NAME), `priority`, `assignee` (a username), `labels`
   (names), `due_date`, `estimate`, timestamps. Composite FK `(org_id, user_id)` to `org_members` (cascade: a
   member who leaves takes the drafts), composite FK `(org_id, team_id)` to `teams` with
   `ON DELETE SET NULL (team_id)` (a deleted team leaves the draft without a team). A draft needs a title or a
   description (CHECK). No `parent`, `project` or `cycle`: those need more references and checks, and they stay
   in the local copy only. A draft opened from the Drafts page has none of the three.
2. **Routes** (own rows, `refuseAgents`, no event, no `Idempotency-Key`): `GET /me/drafts`,
   `PUT /me/drafts/{draft}` (create or replace the whole draft), `DELETE /me/drafts/{draft}` (204, a missing or
   foreign id is 404). The PUT is replay-safe by shape and holds draft text, so it never goes through the
   idempotency store. Team rules: GET is a list rule, PUT a body rule on `team`, DELETE a none rule
   (`teamrules.go`, samples in `issue_drafts_integration_test.go`).
3. **Team access (T20)**: a draft keeps a team id. The list leaves out a draft whose team the caller cannot see
   (`-- scope: team`); it comes back with the access. A hidden team in a PUT body is `400 validation_failed`,
   byte for byte like an unknown one. Delete is allowed on the person's own hidden-team draft (it is their row
   and reads no team).
4. **Privacy**: the draft text is never logged, emitted or put in an idempotency row. A draft is readable only by
   its owner: every query carries `org_id AND user_id`; a PUT with an id owned by another person or org is `404`
   (the upsert update is bound to the owner). Agents get `403`. Move (T46): the table is `ModeCopy` (a person's
   own rows travel with the install, like views and preferences).
5. **Expiry, 6 months** (183 days from the last save): a read-time filter (a stale draft is never listed) plus a
   cleanup at the owner's next PUT (it deletes the owner's expired rows). No new worker. A stale row that the
   owner never follows up stays until their next save or until the member is removed; it is never read.
6. **Cap**: 50 drafts per person and org (`400` past it; replacing an own draft still works). The PUT locks the
   member row so the cap holds under concurrent saves.
6a. **The cap counts every own, unexpired draft, also one whose team is hidden.** A count of visible rows only
    would let hidden rows grow without limit; the cap is a storage bound, so it counts rows. A hidden-team
    draft can still be deleted by id.
7. **Sync (web `lib/draftSync.ts`)**, one chain for the whole page:
   - The browser copy (`lp.draft.issue.<user>.<org>`) stays as the instant copy, written at each change, with the
     draft `id`, `serverAt` (the `updatedAt` the server gave the last save) and `sent` (the body last confirmed).
     The server copy is saved 1.5 s after the last change; only a body that differs from `sent` is sent, so
     opening a draft does not touch its date.
   - Close (unmount) sends a waiting change at once. `pagehide` and `visibilitychange` to hidden send it with
     `fetch keepalive` when the body is under 60 KiB, so a closed tab or a reload does not lose it; over that size
     the browser copy is the fallback.
   - Create: the server copy is deleted through the same chain, so it runs after a save still on its way and a
     waiting save is cancelled; it cannot land after the delete. A failed delete is tried once more (404 counts
     as gone), then a marker (`lp.draft.del.<user>.<org>`, up to 20 ids) is kept and the next open of the dialog
     tries again. Sign-out clears the marker too: the draft then waits on the Drafts page.
   - A failed save (offline, the 50 cap, a text over the limits, a team that became hidden: a plain 400 or a
     network error) shows the notice "Not saved to your other devices. It stays in this browser." (role status).
   - Across devices the last write wins; there is no conflict screen and no `updatedAt` precondition on the PUT.
     The rules of #8 keep a stale copy from overwriting a newer one in the common cases.
8. **The server owns a saved draft.** Before the dialog restores a local draft that has been stored on the server
   (it has an `id` and a `serverAt`), it waits for its own earlier saves, then reads `GET /me/drafts` (always
   fresh). The local copy is DROPPED when the id is not in the list (discarded on another device or on the Drafts
   page) and REPLACED by the server text when the server's `updatedAt` is newer than `serverAt` (edited on another
   device). A local draft that never reached the server (no `serverAt`), a failed read (offline), a pre-filled
   link and an opened draft skip the check. Discard on the Drafts page also removes the local copy with the same
   id, so a discarded draft is not brought back by the next plain open.
9. **Opening a draft from the Drafts page never silently drops a different unsent local draft.** The dialog shows
   the opened draft (it wins over the local one). A local draft that never reached the server is saved to the
   server first, so it waits on the Drafts page. One that was saved already is on the server, so nothing is lost.
   The single browser slot then holds the opened draft.
10. **Restore on open**: the dialog restores only its LOCAL draft. A draft from another device is found on the
    Drafts page, whose Open button puts it in the dialog. A pre-filled link (LAUN-264) neither reads nor writes
    either copy.
11. **Drafts page** `/:org/drafts` and the sidebar entry "Drafts" (a count badge when there are some): title (or
    "Untitled draft"), team key, first line of the description as plain text, time, Open, Discard (no confirm: a
    draft is cheap; focus moves to the next row, or the heading). "Create from draft" is Open, then Create.
12. **Comments**: unsent comments stay browser-local only (step one). Server-saved comment drafts are NOT built:
    they need a second kind of row with an issue reference whose team rule hides a draft with its issue, a
    sidebar list that mixes two kinds, and the same sync rules; that is separate work. The ticket's line "Same
    for unsent comments (sidebar Drafts)" is deferred to a follow-up ticket. **Done in LAUN-351: `decisions-T113-comment-drafts.md`.**
13. **Known limits of last write wins** (decided, no conflict screen):
    - A draft deleted on another device, or deleted after Create in another tab, is re-created by a later edit
      in a window that still holds it: the PUT is an upsert. Only the check at open (#8) drops such a copy.
    - A newer server copy replaces the unsent changes of this browser's local copy at open (#8); the
      "Draft restored" notice says a draft was restored, not which side won.
    - The wait for earlier saves and the list read at open each give up after 2 s; the local copy is then used as
      it is, and the next save may overwrite a newer server copy.
    - The keepalive size limit counts UTF-8 bytes.
