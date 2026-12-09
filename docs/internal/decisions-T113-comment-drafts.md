# Comment drafts, saved on the server (LAUN-351; extends decisions-T62-issue-drafts.md)

T62 #12 left server-saved comment drafts for a follow-up. This is it. Migration `0166_comment_drafts`. The
ticket's questions are answered with the recommended option. This work is stacked on LAUN-266 (open MR !291):
merge that MR first.

1. **A new table `comment_drafts`**, not a second kind in `issue_drafts`. A comment draft has no title, team or
   properties, and a nullable `issue_id` plus a kind column would loosen the CHECKs of the issue table. Columns:
   `id`, `org_id`, `user_id`, `issue_id`, `body`, timestamps. Composite FKs `(org_id, user_id)` to
   `org_members` (cascade: a member who leaves takes the drafts) and `(org_id, issue_id)` to `issues` (cascade:
   a deleted issue takes its drafts). `UNIQUE (org_id, user_id, issue_id)`: ONE draft per person and issue.
   CHECK: body not blank, at most 100000 characters (the comment limit).
2. **Only a top-level comment** has a draft (as in the browser copy of T62 step one). A reply or an edit keeps
   nothing. A document comment has no draft (the comment box with a draft key is the issue page's).
3. **Routes** (own rows, `refuseAgents`, no event, no `Idempotency-Key`; the PUT is replay-safe by shape and
   holds draft text): `GET /me/comment-drafts`, `PUT /me/comment-drafts/{issue}`,
   `DELETE /me/comment-drafts/{issue}`. `{issue}` is the identifier (`ORB-12`) or the id, resolved like every
   issue path. The draft is keyed by issue, not by a client id, so a second device finds the same draft with no
   handover of an id. No event: per-user private rows (T62 #4).
4. **Team access (T20)**: the list joins the issue and its team (`-- scope: team`) and leaves out a draft whose
   issue the caller cannot see; it comes back with the access. PUT and DELETE resolve the issue as a path:
   a hidden issue is `404 not_found`, byte for byte like a missing one (path rules in `teamrules.go`, samples in
   `teamrules_integration_test.go`). A hidden-issue draft therefore cannot be deleted until the access returns;
   it expires at 6 months and goes with the member or the issue. (Unlike an issue draft it holds a reference to
   a row the caller may not even name.)
5. **Expiry 6 months and cap 50 per person and org**, the T62 values (#5, #6): a read-time filter, a cleanup at
   the owner's next PUT, the member row locked so the cap holds under concurrent saves, a replace of the draft
   on the same issue allowed at the cap. The cap counts rows including those of hidden issues (T62 #6a).
6. **Privacy**: text never logged, emitted or put in an idempotency row. Every query carries
   `org_id AND user_id`. Move (T46): `comment_drafts` is `ModeCopy`.
7. **Drafts page and badge**: the page merges both kinds into one list, newest save first. A comment row reads
   "Comment on ORB-12", the issue title, the first line, the time; Open links to the issue page (the box there
   holds the text), Discard deletes the server copy and the browser copy. The sidebar badge is the sum of both
   counts. A failed list of one kind does not hide the other.
8. **Sync** (web `useCommentDraft.ts`, the `DraftSync` class of T62 #7, now generic over the body): the browser
   copy stays the instant copy; the server copy is saved 1.5 s after the last change (only a changed body is
   sent), a waiting change is sent when the box closes and on `pagehide` / hidden (keepalive under 60 KiB);
   sending the comment, or emptying the box, deletes the server copy through the same chain; a failed save is
   silent (the browser copy stays). Last write wins; no conflict screen, no precondition on the PUT.
9. **Restore at open**: the box reads the server list once (after the page's earlier saves, at most 2 s). A
   server draft fills the box when the browser has none, or when the server's `updatedAt` is newer than the
   browser copy's write time, and only if the person has not typed yet. Otherwise the browser copy stays and
   is saved on the next change.
10. **A failed delete after a send** is tried once more, then a marker (`lp.draft.cdel.<user>.<org>`, up to 20
    issue identifiers) is kept; the next open of any issue retries it, and a draft named by a marker is never
    restored into the box. Sign-out clears the marker. In the meantime the sent text can show on the Drafts page.
11. **Known limits** (decided, no conflict screen):
    - A draft on a hidden issue cannot be deleted until the access returns (DELETE resolves the issue like any
      issue path, so it is `404`). It is left out of every list, counts toward the cap, and expires at 6 months
      or goes with the member or the issue.
    - A draft discarded on another device does not remove the copy still held in this browser; that copy is
      saved again at the next change in the box.
    - The browser write time and the server `updatedAt` are compared as they are (two clocks).
    - The comment box is keyed by issue (`Activity.tsx`), so the sync state never crosses issues.
