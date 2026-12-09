# T60 decisions (LAUN-261): resolve a thread, issue from a comment

A thread of comments on an issue can be resolved and reopened (on top of the
document threads of T117). An issue or a sub-issue can be made from a comment. This note lists the judgment calls. The owner accepted all
ten recommendations on the ticket. The wire shapes are in
`server/api/openapi.yaml`.

## Resolve (extends T117 #13 to #17 to issue comments)

Develop already has resolvable threads on DOCUMENT comments (T117,
migration 0161: `document_comment_threads`, `POST /comments/{comment}/resolve`
and `/unresolve`, event `comment.updated` with `resolved`). This ticket adds no
second mechanism. It lets the same routes, table and event work on a root
comment of an ISSUE.

1. **Same routes, same rules.** `POST /comments/{comment}/resolve` and
   `/unresolve` (write scope, no body). Only the first comment of a thread:
   a reply is `400`. Any writer who sees the issue (an agent with write scope
   too) may resolve or reopen. A hidden or other-org comment is `404`. A repeat
   changes nothing and emits nothing. Before this ticket an issue comment was
   `400` here; now it is allowed.
2. **State.** The side table `document_comment_threads` (the name is historic)
   holds the row for an issue comment too (`quote` stays NULL). No column on
   `comments`. The row is removed with the comment (cascade) and is already in
   the move registry.
3. **Reads.** `GET /issues/{issue}/comments` adds `resolvedAt` and `resolvedBy`
   to a resolved root (`ListIssueThreads`), like the document list.
4. **Event.** `comment.updated` with `id`, `issueId`, `resolved` (T117 #16); the
   scope is the comment's issue team. No new event type. Nothing notifies.
5. **Folding in the web.** A resolved thread shows as one line ("Resolved by X,
   N replies") with Show and Reopen. It is collapsed by default and the choice
   is not remembered. A new reply does NOT reopen a resolved thread; a person
   reopens it.

## Issue from a comment

7. **Route.** `POST /comments/{comment}/issues`, body `{asSubIssue, title?,
   description?}`, `201` with the issue; write scope; `Idempotency-Key` after the
   scope check. A comment on a document is `400 validation_failed`. The web
   menu ("Create issue from comment", "Create sub-issue from comment") posts at
   once with the generated title and description and opens the new issue; the
   route also takes the overrides, so the MCP can call it.
8. **What is copied.** Team and project of the comment's issue (a project the
   caller cannot see is left out, as everywhere). No assignee, no labels, no
   priority; the caller is the creator. Title: the first non-empty line of the
   comment as plain text, at most 120 characters (cut on a rune boundary, never
   after a dangling joiner), else "Comment on ORB-12". Only a Markdown line
   MARKER is dropped (a heading `#` to `######`, a quote `>`, a bullet or a
   number, each followed by a space except `>`), so "+1 for this", "#123 broke"
   and "**Bold** start" keep their first characters; an image-only line and a
   code fence line are skipped. Description: the comment as a blockquote (every
   line break form, `\n`, `\r\n` and `\r`, starts a quoted line; clamped with a
   closing `> …` line so the description never passes 200000 characters), then
   `From [a comment by author on ORB-12](link)`. The author is the plain
   username with NO `@`: the notify consumer reads the description of
   `issue.created` for mentions and this line is not quoted, so an `@name` would
   notify a human author who is not the caller (T60 #5; found in review). The
   link is identifier based: `PUBLIC_BASE_URL/{org}/issue/ORB-12#comment-{id}` (a
   path alone when the base is not set). The source comment is neither moved nor
   edited. The new issue is always in the source issue's team in v1.
9. **The link back is stored.** `issues.source_comment_id` (migration 0204,
   composite `(org_id, source_comment_id)` foreign key, `ON DELETE SET NULL
   (source_comment_id)` so `org_id` stays). It is set inside the create
   transaction by this route only; `POST /issues` has no such field. The issue
   reads show `sourceComment: {id, issue}`, which is `null` when the comment is
   gone or its issue is in a team the viewer cannot see (read-time redaction, T20).
   `issue.created` is unchanged (it holds ids only already). The move bundle lists
   `source_comment_id` as a Deferred column (issues and comments point at each
   other).
10. **Copy a comment link.** There was no such control. The web adds one to the
    comment menu: it copies the issue URL plus `#comment-{id}`. The comment cards
    carry that id, and the page scrolls to and highlights it on load. No API.

## MCP

`resolve_comment` (`commentId`, `resolved` default true; it calls the T117 routes) and `save_issue` with
`fromComment` (create only; `title` and `description` optional, `subIssue`;
no other field). The full profile has 53 tools. Golden files are pinned.

## Merge order

Migration 0204 adds only `issues.source_comment_id`. Golang-migrate applies only
versions above the database's current one, so the number must be above the
highest on develop at merge time (re-check it).
