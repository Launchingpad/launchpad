# T121: Triage follow-ups (LAUN-377)

Addendum to `decisions-T94-triage-inbox.md`. It builds the four items T94 left
open ("Not built"). No migration: the `triage` activity kind already exists
(T94), and `from` / `to` are JSON. Stacked on the LAUN-281 branch. Code:
`server/internal/tracker/triage_carry.go`, `triage.go`, `issue_read.go`,
`server/db/queries/triage.sql`, `web/src/features/triage/`.

## Carry-over on a duplicate

1. **Opt-in, per kind.** `POST /issues/{issue}/triage` with `action: duplicate`
   takes `carryOver`: any of `comments`, `attachments`, `relations`,
   `followers`. Default none, so T94 #7 stays the default. Any other value, or
   `carryOver` with another action, is `400`. The web dialog has four tick
   boxes; the MCP tool has the same field.
2. **Copy, never move, never delete.** Nothing on the duplicate changes. This
   keeps T94 #7's reason (nothing is deleted or rewritten) and makes the
   choice safe to repeat by hand.
3. **Comments** are copied oldest first with their author, body and times
   (threads keep their parents); at most 500, else `400`. A copy emits NO
   `comment.created`: it is not news, and 50 copies must not send 50 mails.
   Reactions are not copied.
4. **Attachments.** Links are copied as rows. A file is streamed from the store
   to a NEW object key (so a delete on one issue never removes the other's
   file, the T94 #7 worry). The object copies run BEFORE the decision
   transaction, so the store traffic holds neither the team rank lock nor a
   database connection; the transaction then inserts the rows on the copied
   keys. Limits: 20 files and 100 MiB in total (`400`); a missing source object
   is `409`; the store off is `503 attachments_unavailable`; a file added
   between the copy and the transaction is `409` (try again). When the
   decision fails for any reason (a precondition, the transaction), the new
   objects are deleted (best effort). `storage.Store` gains `Put` for this.
   **Orphans.** If the process dies between a `Put` and the commit, the new
   objects stay in the store with no row. No sweep exists (no sweep of
   unreferenced attachment objects exists for uploads either: a prepared
   upload that is never attached has the same gap). A copy whose source file
   was deleted meanwhile is also left unused. This is accepted: the objects are
   private, keyed by a random id and cost only space.
4a. **Disclosure.** A carry-over copies the comments, files and links of the
   duplicate's team into the original's team: everyone who can see the
   original can then read them, including people who could not see the
   duplicate. The caller must see BOTH issues (a hidden issue is `404` or `400`
   as before); that is the only check, and it is kept. The web dialog says so
   in one line. Relations are copied only when the caller sees the other issue;
   followers only when they see the original's team (#7).
5. **One event.** The original gets one `issue.updated` with
   `changes: ["carryOver"]` (ids only), so the web refetches. Copied relations
   emit `relation.created` as a normal create does.
6. **Relations.** `blocks` and `related` edges the caller can see (T20 #41),
   re-created on the original in the same direction; `duplicate_of` edges, an
   edge to the original itself and an edge that already exists (either
   direction) are skipped.
7. **Followers.** People with state `subscribed` (a muted row is not a
   follower) who are active humans and see the original's team
   (`ListNotifyEligibleUsers`, T13 #14, T20 #61); a row that exists on the
   original is kept as it is.

## Chain re-point

8. When the issue being marked already has duplicates of its own (A to B, and
   now B to C), the old rule was `400`. Now each `duplicate_of` row that named B
   names C instead (the row id stays; `relation.deleted` and `relation.created`
   events, a `relationRemoved` activity row on both old sides; the normal create path
   writes no "added" row, so none is written for the new side). The caller must
   see every such duplicate, else `409` (names nothing). A duplicate that is C,
   or that already has a duplicate relation with C, is `409`. A target that is
   itself a duplicate stays `400` (T94 #6).

## Woken snoozes

9. With `triageSnoozed` and `orderBy=updatedAt` the sort key is the later of
   `updated_at` and the caller's own clock-ended `until`. An issue the clock
   woke therefore returns by its wake time, ahead of issues that were last
   edited before it woke. The cursor carries the same key. Agents (no
   snoozes) and other lists are unchanged. Still no background job.

## Undo

10. **`action: undo`** on the same route and MCP tool (no new route or team
    rule). It reverses the caller's own newest Triage decision: the issue
    returns to the state it left (kept in the `triage` row's `from`:
    `stateId`, `relationId`, `carried`, `repointed`; ids and flags only), and
    for a duplicate the relation that action made is deleted (`relation.deleted`,
    `relationRemoved` rows). A `triage` row `to.action = "undone"` is written.
11. **When it is allowed.** Only the person who acted (else `403`); only while
    the newest `triage` row is a decision (not an undo) and the issue has had
    no state change since (the newest state change is that move, same
    transaction time); the issue not archived; the old state still active.
    Otherwise `409`. No time limit.
12. **Refused after a carry-over or a re-point** (`409`): undoing would have to
    delete copies or move rows back. The web hides the Undo button after a
    decision that copied things. The decline or accept comment stays (a
    comment is never deleted by an undo).
13. **Snoozes.** A decision deleted every snooze of the issue (T94 #15); an
    undo does not bring them back.

## Judgment calls and doubts

- The only deletion in this change is the undo of a plain duplicate: it removes
  the one `duplicate_of` row that the undone action created. Reviewers who read
  "no data-deleting step" strictly should look at #10.
- Triage-duty notification, required priority and the team switch stay in
  LAUN-283.
