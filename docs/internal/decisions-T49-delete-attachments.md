# T49 decisions (LAUN-331): delete attachments

T3b said "no delete or edit of an attachment". Delete is now allowed; edit
is still not. The wire shape is in `server/api/openapi.yaml`.

1. **Route.** `DELETE /orgs/{org}/attachments/{attachment}`, write scope,
   `204`, no body. A hard delete of the row. There is no soft delete and no
   undo. No migration: the table is unchanged.
2. **Who may delete.** The member who added the attachment (`creator_id`), or
   an org admin with an admin-scoped token (the moderator rule of comments).
   Any other caller is `403 forbidden`. An attachment with no creator (the
   creator was deleted) can be deleted by an admin only. An agent is a creator
   like any member: an agent may delete the attachments it added, never
   another's (an agent is never an org admin). A read-only token is `403` at
   the route.
3. **Team access (T20).** The row is found through its issue's team in the
   same query that locks it (`LockAttachment`, `-- scope: team`). A hidden or
   other-org attachment is `404`, before the 403 check, so the answer never
   tells a hidden row from a missing one. `teamrules.go` has the `pathRule`.
4. **The object goes with the row.** For a file, the server deletes the object
   from the store (its own presigned DELETE, T3b) INSIDE the transaction,
   before the event. If the store fails, the transaction rolls back: the row
   stays, nothing is emitted, and the answer is `500` with the standard error
   body (`503 attachments_unavailable` when the server has no store). An
   object that is already gone counts as removed (the store treats it so).
   A link has no object. Known gap: the commit can fail after the object is
   gone; the row then points at a missing object, and a retry succeeds.
5. **No `Idempotency-Key`** (as T47). A repeat is `404`.
6. **Event.** `attachment.deleted` (entity `attachment`), `events.Emit` the
   LAST statement of the transaction, scope the issue's team (as
   `attachment.created`), payload `id`, `issueId` and `kind` only: no title,
   filename, URL or object key. Backfill places it like `attachment.created`.
   Nothing notifies: the consumer and chat services ignore it.
7. **Description links.** Nothing special. A description or comment that
   links to the deleted file keeps its text; the link stops working. The web
   dialog says so.
8. **MCP.** No tool (as T32). The MCP server stays as is.
9. **Web.** The issue's attachment area shows a Delete button after each file
   to its uploader and to org admins; it asks first (Cancel has focus). A
   `403` shows a message in the dialog, a `404` closes it. The list refetches
   on success and on the `attachment.deleted` event.
