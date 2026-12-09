# T134 decisions (LAUN-395): the subscribe bell on a document

LAUN-303 (T117) left out a subscribe bell on a document. This change adds it:
a member subscribes to a document and gets an inbox item when the document is
edited or gets a comment. Related records: T13 (notifications), T20 (team
access), T100 (document parents), T117 (document history), T122 (documents in
the web), T86 (reminders, the same inbox rows).

## Model

1. **`document_subscriptions`** (migration 0209): `(org_id, document_id,
   user_id)` is the key, with `created_at`. Composite foreign keys to
   `documents (org_id, id)` and `org_members (org_id, user_id)`, both
   `ON DELETE CASCADE`: the row goes with the document and with the
   membership. It is a member's own private row: no event, no
   `Idempotency-Key` effect beyond the usual middleware, no audit line. It is
   in the move registry (`ModeCopy`).
2. **Subscribed or not, nothing else.** There is no "muted" state and no
   reason (an issue has implicit reasons: creator, assignee; a document has
   none). Authors are NOT subscribed automatically.

## Routes

3. `GET`, `PUT`, `DELETE /documents/{document}/subscription` (id or slug).
   `GET` is read scope; `PUT` and `DELETE` are write scope. `PUT` is repeat-safe
   and returns `{"subscribed": true}`; `DELETE` is `204` and repeat-safe.
4. **Own routes, no agents.** `refuseAgents` (agent token and team-limited
   token: `403`). The document is resolved with the caller's own access first:
   a hidden, unknown or other-org document is `404` and nothing is written. The
   three routes have `pathRule` entries in `teamrules.go` and samples in the
   team-rule harness (`teamrules_docsub_integration_test.go`).

## Notifications

5. **New kind `document_update`** on `notifications` (migration 0209 rebuilds
   `notifications_kind_check` and `notifications_one_target` from the LIVE
   constraint text, so a kind another migration added stays; the one-target
   rule gets a branch: a document row has `document_id` and no issue or
   project). `data` holds `what` (`edited` or `comment`) and, for a comment,
   `commentId`. Never a title, a quote or comment text.
6. **When.** The consumer reads `document.updated` whose `changes` hold `title`
   or `content`, and `comment.created` with a `documentId`. The actor gets
   nothing for their own change. One row per person and event (dedupe key
   `evt:<seq>:document_update:<what>`), so a replay makes none.
7. **Who.** A subscriber who is an active human member AND still sees the
   document, checked live (`documentEligibleUsers`): an org-level document is
   seen by every member; a project parent follows the project's teams; a team,
   issue or cycle parent is that one team (T100 #5). A subscriber who lost
   access keeps the row but gets nothing, and gets nothing again if access
   returns later only for the changes made after (no back-fill).
8. **Inbox only.** The row is made with `inbox = true` and no outbox row: no
   mail, no push, no chat post, no personal webhook, no quiet-hours or digest
   handling. The bell is the person's own switch, so it is NOT a notification
   setting event (`notification_settings` is unchanged; the settings page has no
   toggle). The kind is in `InboxKinds`, so the inbox filter and the Priority
   kinds list accept it.

## Fixes made on the way (T20)

9. **The inbox queries scoped a document by its project only.** A document
   parented by a team, an issue or a cycle (T100) counted as org-level in the
   nine inbox and reminder queries of `notifications.sql` (list, count, state
   change, read-all, stream, reminders), so a reminder on a team document would
   have shown its title to a member who cannot see the team. The nine clauses
   now carry the full `documentScope` rule. The reminder delivery check
   (`reminderRecipientSees`) uses the same `documentEligibleUsers` as the bell.

## Web

10. A Subscribe / Unsubscribe button beside Edit on the document page. It is
    hidden while loading and when the read is refused (an agent token, `403`).
    The cache key sits under `documentsAll`, so losing a team empties it
    (T122 #6). An inbox row of this kind says "<who> edited this document" or
    "<who> commented on this document" and links to the document page (a
    reminder on a document links there too now).

11. **Amends T86 #19.** T86 said the web has no document page, so document
    reminders were API-only. T122 added the page; the inbox row of a document
    reminder now links to it, like a `document_update` row.

## Not built

- Email, push, chat, webhook or digest for document updates (needs a settings
  event, a mail template and a CHECK rewrite of `notification_settings`).
- A "muted" state, auto-subscribe of the author or a commenter, a mention in a
  document comment.
- The subscription in the Settings notification list, an MCP tool (the bell is
  a human setting; agents are refused).
- Deletion of a subscription when a member loses team access (the consumer and
  the inbox re-check access, so the stale row is inert).
- The document comment edit event (`comment.updated`) and thread resolution do
  not notify.
