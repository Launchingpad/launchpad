# T137: Releases follow-ups (LAUN-398)

Follows T119 (LAUN-308). The first slice had the API only. This slice adds the
list cursor, three MCP tools and a web page. No migration, no new route.

## Decisions

1. **List cursor.** `GET /teams/{team}/releases` takes `cursor`. It is a keyset
   on `(created_at, id)`, newest first (an id alone is not insertion order). The
   cursor is the shared opaque `cursor` struct with `o = "release"`; a malformed
   cursor, or a cursor of another list kind, is `400 validation_failed`. The
   query reads `limit + 1` rows; `nextCursor` is null on the last page. `limit`
   above 200 stays `400`. The team is resolved (and its access checked) BEFORE
   the cursor is read, so a hidden team stays `404` with any cursor. Amends T119
   #11 ("no cursor").
2. **MCP tools** (full profile 60, readonly 32, reviewer 3):
   `list_releases` and `get_release` (`ReadOnly`, so they are in `readonly`);
   `save_release` (create, update, link issues by identifier; never in
   `readonly`). A stage is named by name (any case) or id; the tool reads the
   pipeline to map it, and `list_releases` returns the `stages` too. The routes
   behind them let agents read and write (T119 #13), so the tools are open to
   agents. NOT tools: the pipeline PUT and the release DELETE (admin-only
   routes), `unlink`, and the CI `sync` route (CI uses the REST route). The
   tools call REST only, so team access, scope and cross-org rules are the
   route's (`404` for a hidden team; the integration test lists all three).
3. **Web page** `/{org}/team/{KEY}/releases` (sidebar link "Releases" under each
   team): a board with one column per stage, a Load more button that follows the
   cursor, a form for a new release (name, version, first stage), and a panel for
   the open release (`?release=<id>`): a stage select (a PATCH, so the T119 stage
   move runs on the server), the linked issues with Unlink, a field that links
   issues of the team by identifier, and the release notes. The notes are
   markdown shown as plain text in a `<pre>`; a title is never parsed as HTML
   (T119 #12). Write errors: `403` says write access is needed, `409` says the
   version exists. A team with no pipeline shows an empty state; the pipeline is
   still edited through the API (admin route). A hidden team is "Team not found".
   The `release.*` events already refetch `keys.releases`.

## Not built

- **Notifications on a stage change.** Not done. A notification kind needs a new
  value in the `notifications.kind` CHECK (a migration, which T137 avoids; the
  kind lists must carry every kind of the lower-numbered migrations), a decision
  on who is told (linked issue assignees? creator? followers?), settings and
  email text, and a rule for chat services (`ChatEvents`). The T13 and T119
  rules allow it: the `release.updated` event carries the ids and the field name
  `stage`, the consumer reads the change feed and no write path imports
  `internal/notify`, agents get nothing. It needs an owner decision on the
  audience first. Open question 4 below.
- A web editor for the pipeline, delete of a release in the web, drag between
  stage columns (the stage select is the move), an MCP tool for sync, unlink or
  delete, the pipeline access key (T119 #14), path filters, scheduled and
  continuous releases.

## Open questions for the project owner

4. Who is told when a release enters a stage: the assignees of its linked
   issues, the release creator, or both? (Blocks the notification slice.)
