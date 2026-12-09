# T57 decisions (LAUN-309): the Reviews page

A member opens Reviews and sees the change requests that wait for them: the
ones that ask them for a review, and their own that need action. The owner
accepted the choices below on 2026-11-18. The wire shape is in
`server/api/openapi.yaml` (`listMyReviews`).

## "Mine" is a claim (a narrow extension of T34 #2)

1. **A handle picks the rows, nothing more.** T34 #2 limited the link of a git
   handle to display attribution. This page reads it for ONE more purpose: a
   personal filter ("the change requests whose reviewer or author handle is
   mine on that connection"). It is still a claim. It gives no permission, no
   scope, no notification, no assignment and no state move. Every row comes
   from an issue the caller already sees by team access (T20): both queries
   carry the team predicate, so a member who claims a colleague's handle sees
   only what their teams already show. The squatting risk of T34 #5 is
   unchanged. The second permitted use is `involved=me` on the issue list (T61 #5): the
   same personal-filter kind, still a claim and never a permission.
2. **No linked handle: an empty page and a hint.** The answer has
   `hasLinkedAccount: false` and no rows. The web points to Settings >
   Connected accounts.
3. **Compared per connection.** The handle must be the member's on the same
   connection as the link. Lower case; only an ASCII author is compared (as the
   Changes block, T34).

## Reviewer data

4. **New column, set from webhooks and the backfill.** Migration 0050 adds
   `mr_links.requested_reviewers text[]` (default empty, at most 50 entries,
   a GIN index; not partial, because the page filters by state). Each handle is
   ASCII lower case, cleaned and cut to 100 characters. A handle with a
   non-ASCII character is DROPPED, not folded: `strings.ToLower` would turn
   U+212A (Kelvin sign) into `k` and U+0130 into `i`, and a look-alike login
   could then match an ASCII claim (the claims and the author compare are ASCII
   only, T34 #4). It holds no email, no name, no token, no review status.
5. **The sources** (fixtures are written from documentation, not recorded):
   GitHub `pull_request.requested_reviewers` (teams are not read; the actions
   `review_requested` and `review_request_removed` are plain updates; a
   `pull_request_review` payload carries the same field, so an approval, a
   request for changes and a plain comment review all store it, and a comment
   review with the field is a refresh instead of a no-op), GitLab `reviewers`
   of the merge request event, Bitbucket Cloud `pullrequest.participants`
   (role REVIEWER) when the payload has them, else `pullrequest.reviewers`
   (nickname, else account id, as the author), Bitbucket Data Center
   `pullRequest.reviewers[].user` (slug, else name; the new event
   `pr:reviewer:updated`, added to the review events of the hook, so an admin
   runs "refresh hook" once for an old hook).
6. **A list replaces, an absent field keeps.** A delivery whose payload has the
   field (even an empty one) replaces the stored list; one without it never
   wipes it. The backfill reads the list from the host's list answer (GitHub
   `requested_reviewers`, GitLab `reviewers`, Bitbucket `participants` with role
   REVIEWER, Data Center `reviewers`). A list change on a link is a link change
   like any other (`issue.updated` with `changeRequests`); the event carries no
   handle.
7. **Who is still awaited.** GitHub removes a reviewer from the list once they
   review, so the list is already "who owes a review". Bitbucket Cloud
   (`participants[].approved` / `state`) and Data Center (`reviewers[].approved`
   / `status`) keep a reviewer after a review, but carry a per-person flag: a
   reviewer who approved or asked for changes (needs work) is LEFT OUT of the
   stored list on those two hosts, so "Awaiting my review" does not keep what
   the member already answered. GitLab has no per-person flag in the event, so
   a GitLab reviewer stays on the list after approving; the page shows the
   state and the review flag and does not hide the row.
8. **Old Data Center versions.** `pr:reviewer:updated` is in the review
   events of the Data Center hook. A Data Center version that does not know
   that event name refuses the hook (400) and the hook is not made. The 400
   retry of `EnsureHook` drops only the unverified build status event
   (`repo:build_status`); it is a single fallback and does not drop this name.
   An admin of such a host sees the hook fail and can open an issue; no list of
   reviewers is then kept for that host, and the rest of the page still works.

## The route

9. **`GET /orgs/{org}/me/reviews?role=reviewer|author&state=&team=`**, read
   scope, in `router.go`, `openapi.yaml` and `teamrules.go` (a list rule with
   `team` as a filter). `role` is required; `state` is `opened` (default),
   `merged` or `closed`; `team` is a key or id.
10. **Reviewer tab ("Awaiting my review")**: the link is in the state, is not a
   draft, and my handle is a requested reviewer.
   **Author tab ("Mine to act on")**: my handle wrote it. With `state=opened`
   only the ones where a reviewer asked for changes or the checks failed; with
   `merged` or `closed` it is the history of my own requests.
11. **Access.** A hidden team in `team` is `404 not_found`, as an unknown team.
    Rows of hidden teams never appear. Another org's rows never appear (every
    query filters by `org_id`; a connection is one org's). An agent token is
    `403 forbidden` (`refuseAgents`): an agent has no host account.
12. **No state.** No event, no `Idempotency-Key` (a GET), no host call, no MCP
    tool. At most 200 rows, newest update first (`truncated`). The rows carry
    host text (title, author, repo path): plain text in the web, never HTML.

## Web

13. A "Reviews" page, linked from the sidebar, with two tabs, a state filter
    and a team filter. Each row names the change request, its issue and team,
    its state, the changes-requested flag and the checks result, and links to
    the host and to the issue. Out of scope: the diff view and approve or merge
    from the app (T55 has the diff on the issue page).
