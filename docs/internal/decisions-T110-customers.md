# T110 decisions (LAUN-287): customers and customer requests

A customer is an org-wide record. A customer request is one piece of feedback
from a customer, attached to an issue or a project. This note lists the judgment
calls. The wire shapes are in `server/api/openapi.yaml`. Migration 0200.

## Scope of this ticket

Done: the customer and request model, the routes, the customer page, the
Customers block on an issue and a project, merge, the CSV export, the issue
filter by customer, tier and revenue, the MCP tools, the move bundle.
Not done (follow-ups, each named in the MR): the favourite (waits for LAUN-252),
the customer field on templates and forms (waits for LAUN-255), the notification
to the subscribers of an issue (#10), sorting issues by request count or
revenue (#8), a customer logo upload (#3), the customer filter in the web
Advanced dialog.

## Model

1. **Two tables.** `customers` and `customer_requests`. Every reference is a
   composite `(org_id, x_id)` foreign key: a request cannot name another org's
   customer, issue or project; the owner and the author are members of the org.
   The request has a CHECK `num_nonnulls(issue_id, project_id) <= 1`.
2. **Customer fields.** `name` (1 to 120 characters, unique ignoring case per
   org: `409 conflict`), `domains` (up to 10 lower-case host names, no scheme or
   path, no uniqueness across customers: the email-domain auto-linking of the
   Integrations pass will decide that), `owner` (an org member, a human or an
   agent; the owner leaving the org clears it), `status` (`prospect`, `active`,
   `churned`: three fixed values, not a catalogue), `tier` (free text up to 40
   characters, empty for none; a catalogue can come later), `size` (people,
   integer or null), `revenue` (a whole number of free units, or null: the
   install picks the currency and the period, the server never converts), `notes`
   (plain text, up to 10000).
3. **No logo in this ticket.** A logo needs the object store, an upload route and
   a delete rule (`orgs` and `projects` have them). The web shows no logo; the
   follow-up reuses the avatar path of `decisions-T3b.md`.
4. **Request fields.** `body` (1 to 10000), `sourceUrl` (an http or https link up
   to 2048 characters; the server never fetches it), `requesterName` (up to
   200), `requesterEmail` (a bare address up to 320), `important` (a flag),
   `requestedAt` (default now, not more than a day ahead, so an import of old
   feedback is possible), `createdBy`. A request with no issue and no project
   sits on the customer page alone.
5. **Visibility.** Customers are org-wide: every member reads them (agents too,
   under their token scopes). A request is visible when it has no issue and no
   project, or when its issue's team (T20 #8) or its project (T20 #36) is
   visible to the caller. A hidden request is `404` by path (`GET`, `PATCH`,
   `DELETE /customer-requests/{request}`, the issue and project blocks); the
   lists leave it out; `requestCount` counts only visible requests, so a count
   never shows a hidden row. A body that names a hidden issue or project is
   `400 validation_failed`, as an unknown one. The queries carry `-- scope: team`
   with the predicate; `internal/api/teamrules.go` has a rule per route and the
   Test B samples cover each.
6. **Deletes.** A customer delete removes its requests (the requester names and
   addresses go with them). An issue or project delete removes the requests
   attached to it (`ON DELETE CASCADE`), because detaching them would make a
   request about a hidden team's issue visible to every member. The member FK
   sets `owner_id` and `created_by` to null.
7. **Move bundle.** Both tables are `ModeCopy` in `internal/move/registry.go`;
   `customer_requests` holds personal data and travels only inside the
   passphrase-encrypted bundle (T46).

## Routes and rules

8. **Routes.** `GET|POST /customers`, `GET|PATCH|DELETE /customers/{customer}`,
   `POST /customers/{customer}/merge`, `GET|POST /customers/{customer}/requests`,
   `GET /customer-requests/export`, `GET|PATCH|DELETE /customer-requests/{request}`,
   `GET /issues/{issue}/customer-requests`, `GET /projects/{project}/customer-requests`.
   Read scope reads, write scope creates and edits (members, agents), admin scope
   deletes a customer, merges and exports. A `POST` takes `Idempotency-Key`
   after its scope check. The issue filter (T81) gets `customer` (id or name),
   `customerTier`, `customerRevenue` (lt, lte, gt, gte, one whole number) and
   `hasCustomerRequest`: an EXISTS over the requests attached to the issue, so
   only an issue the caller sees matches. Sorting issues by request count or
   revenue is a follow-up: the keyset cursor needs the sort key in it.
9. **A request moves.** `PATCH /customer-requests/{request}` with `issue` moves it
   to an issue (and off its project), `project` moves it to a project, `null`
   detaches the one named. Both non-null is `400`. An empty string is `400`, never a
   detach: only `null` detaches (review round). The row is read with the
   caller's scope first, then locked. The customer of a request does not change
   (merge moves them all).
10. **No notification yet.** The ticket asks that subscribers of an issue get new
    requests. A new notification kind touches the notifications and chat outbox
    CHECK constraints (open MRs rewrite them), the settings, the mail text, push,
    chat and the inbox. It is a ticket of its own, built on the
    `customer_request.created` event of this one (the consumer reads the change
    feed, T13).
11. **Merge.** `POST /customers/{target}/merge {sourceId}` is admin scope. Both rows
    are locked in id order; the requests move to the target; the domains join (more
    than 10 is `400`); the target's empty owner, tier, size and revenue come from the
    source; the notes join, and notes together longer than 10000 characters are `400`
    with nothing changed (the source's notes are never dropped); the source is deleted. A
    source that is not in the org, or the target itself, is `400`; a target that is not
    in the org is `404`. A request insert holds `FOR SHARE` on its customer, so a merge
    or delete waits for it.
12. **Export.** `GET /customer-requests/export` (admin scope) returns CSV, at most
    50000 rows, newest first; when more exist the response has `X-Export-Truncated: true`
    and the last row of the file says TRUNCATED. A cell that starts with `=`, `+`, `-`, `@`, a tab or a
    carriage return gets a leading apostrophe, so a customer's text is never a formula.
    The file holds requester names and addresses: the route says so.

## Events

13. **Events.** `customer.created|updated|deleted` have entityType `customer`, org
    scope, and the id and name (updated adds `changes`, a merge adds `mergedInto` on
    the deleted source and `mergedFrom` on the updated target). `customer_request.created|
    updated|deleted` have entityType `customer_request`, the scope of the issue's team
    or the project's teams (org when neither), and ids and changed field names only:
    never the text, the requester, the address or the link. Each is the LAST statement of
    its transaction. The backfill (T20 #57) places the customer kinds as org and the
    request kinds from the payload's `issueId` or `projectId`.

## Review round

15. **Detach is admin only.** A request with no issue and no project shows to the whole
    org, so removing its target widens who sees it. Only an org admin whose token has the
    admin scope may detach (`403 forbidden` otherwise, also for an admin token without the
    scope). A move between visible issues or projects, and a move onto a target, stay
    open to a writer. A create with no target stays open (it is a new org-visible row).
16. **Paging and caps.** `GET /customers` takes `limit` (1 to 1000, default 1000) and
    `cursor`; the request lists (customer, issue, project) take `limit` (1 to 500,
    default 500) and `cursor`. `nextCursor` is set when more rows exist. The cursor is an
    offset the server makes (a value that is not a number is `400`); a row added during
    paging can shift a page by one, which is accepted for lists of this size. The export
    keeps its cap of 50000 and marks a capped file (#12). The web shows the first page;
    a "load more" control is a follow-up.
17. **Events of a move, a merge and a customer delete.** A request update that moves it
    to another issue or project emits two `customer_request.updated` events: one scoped
    like the new target and one scoped like the old target (`movedAway: true`), so a team
    that lost the request sees it go. A merge emits one `customer_request.updated`
    (changes `customer`, `mergedFrom`) per re-pointed request, scoped like the request.
    A customer delete emits one `customer_request.deleted` per cascaded request, before
    `customer.deleted`. All carry ids only. A delete of an issue or a project still
    cascades its requests without an event (the issue and project events cover it).
18. **A concurrent target delete is `400`.** The insert or update of a request holds
    `FOR KEY SHARE` on its issue or project through the composite foreign key, so a
    delete either waits or happens first. When it happened first, the foreign key error
    (`23503`) is a `400` "the issue or project no longer exists", never a `500`.
19. **Search and links.** `q` on `GET /customers` matches text literally: `%`, `_` and
    `\` are escaped for `ILIKE`. A `sourceUrl` with a user name or password
    (`user:pass@host`) is `400`: the link shows to the whole org and a credential must
    not be stored in it.
20. **Web.** A request delete asks first (a dialog). A failed update or delete shows its
    message. The buttons name the requester (or the customer): "Delete request from Ann".
    Revenue and size show with thousands grouping.

## Privacy

14. **Personal data.** `requester_name` and `requester_email` are never logged,
    never in an event and never in an idempotency row beyond the stored response of
    the same caller (the same rule as a comment body). The web shows a request as plain
    text and opens a source link with `rel="noopener noreferrer nofollow"`.
