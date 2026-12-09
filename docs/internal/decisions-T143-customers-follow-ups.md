# T143 decisions (LAUN-394): customers follow-ups

Follow-up to T110 (LAUN-287). No migration, no new route, no MCP tool.

## Built

1. **Two issue sorts.** `GET /issues?orderBy=customerRequests` (the number of
   customer requests attached to the issue) and `orderBy=customerRevenue` (the
   sum of the revenue of the DISTINCT customers of those requests; a customer
   with two requests on one issue counts once; no revenue is 0). Largest first,
   then `i.id DESC` as the tie-break (a total order, never `ORDER BY id` alone).
2. **Hidden rows add nothing.** A request is visible exactly when its issue is.
   The sort key is a correlated subquery over the issue's own requests, and the
   list's own WHERE (org, then the T20 team predicate) decides which issues
   exist for the caller, so no count or sum, and no position, comes from a
   hidden row. The subqueries carry `org_id` and a `scope: team` tag.
3. **Cursor.** The cursor carries the sort key (`k`, an int64) next to the id.
   The key of the last row is read with one `scope: own` query (org and id)
   when a next page exists, as the triage wake time does. A cursor made for
   another `orderBy` is `400`. `sort=manual` and the insights route are
   unchanged (insights still refuses `orderBy`).
4. **Web: Advanced filter.** The dialog lists `customer`, `customerTier`,
   `customerRevenue` and `hasCustomerRequest` (the server filter of T110 #8).
5. **Web: Load more.** The Customers page, the customer page request list and
   the Customers block of an issue or project fetch pages of 100 with the
   server cursor (T110 #16) and show a "Load more" button. The pickers (new
   request, merge) keep the server default page. The web has no sort control
   for the two new sorts yet.

6. **No overflow.** `customers.revenue` is capped at 2^50, so the sum over
   the customers of one issue cannot overflow a bigint.
7. **Known limits.** The cursor key is read in a second query after the page,
   so a request change between the two can duplicate or skip one row at a page
   boundary (accepted, as for the offset cursors of T110 #16). Every page
   recomputes the key for the whole visible set (O(N) per page); the index
   `customer_requests_issue_idx` serves the subquery.

## Not built

- Favourite customers: `favorites.kind` has a CHECK (`project` or `team`) and
  one column per kind, so a customer target needs a migration.
- Notifications to issue subscribers (a new notification kind: CHECK rewrites).
- Customer logo upload (object store and a column).
- The customer field on templates and forms (LAUN-255).
- A web control for the two sorts; an MCP `orderBy` enum change (LAUN-380).
