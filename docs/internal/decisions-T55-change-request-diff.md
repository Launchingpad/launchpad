# T55 decisions (LAUN-333): the diff of a linked change request

A member can open the files and patches of a pull or merge request linked to
an issue, on the issue page. This note lists the judgment calls. The wire
shape is in `server/api/openapi.yaml` (`getChangeRequestDiff`).

## Route and access

1. **One read route.** `GET /orgs/{org}/issues/{issue}/change-requests/{link}/diff`,
   read scope. An agent token may read it (owner, 2026-11-18): the diff is
   what the agent would open on the host anyway, and it is team-scoped like the
   issue.
2. **Same visibility as the issue (T20).** The issue is resolved under the
   caller's team access first. A hidden issue, another org's issue, a link
   that is not on that issue and a malformed link are all `404 not_found`; the
   host is not asked. The rule in `teamrules.go` is `pathRule("issue")`, with a
   Test B sample.
3. **No state.** No migration, no event, no `Idempotency-Key` (a GET), no MCP
   tool. One sqlc query (`GetIssueMRLink`, `-- scope: resolved`).

## Reading the host

4. **The connection's token, never the viewer's.** The route opens the
   integration's own sealed token (`openGitClient`) and calls through the
   guarded client of `internal/gitapi` (netguard). A webhook-only connection
   has no token: `409`. No second HTTP client exists.
5. **The calls.** GitHub `GET /pulls/{n}/files`; GitLab
   `GET /merge_requests/{iid}/diffs` (15.7 and later); Bitbucket Cloud
   `GET /pullrequests/{id}/diffstat` plus `GET /pullrequests/{id}/diff`;
   Bitbucket Data Center `GET /pull-requests/{id}/diff` (hunks as JSON, written
   back as unified text). Self-hosted hosts work through the connection's base
   URL. A client opts in through `scm.DiffReader`, as `ReviewReader` does.
6. **Redirects.** Bitbucket Cloud answers the raw diff with a redirect. The
   core follows at most two redirects, only for a call that asks
   (`CallOptions.FollowSameOrigin`), and only to the API root's own origin. Any
   other redirect is `provider_error`, and the token is never sent to another
   origin.
7. **Body cap.** A diff read raises the 1 MiB response cap to 6 MiB for that
   call only. Bitbucket Cloud over that cap gives the file list with no
   patches; Data Center gives an empty, truncated answer.

## Limits

8. **Caps, in `scm.FinishDiff`:** 300 files (GitHub and GitLab: 10 pages of 30,
   so one answer stays under the 6 MiB read cap; a page over it gives the files
   read so far with `truncated: true`, not an error), 1 MiB of patch
   per file, 5 MiB of patch in all (once it is spent, no later patch gets in,
   small or not). Past a cap the file keeps its path and its
   counts, `patch` is `null` and `truncated` is `true`. A binary file, or one
   the host left out (GitHub sends no `patch`; GitLab `collapsed` or
   `too_large`), has `patch: null` and does not set `truncated`. A patch with a
   NUL byte is binary. The web shows a link to the host's page.
9. **Counts.** GitHub and Bitbucket Cloud send them. GitLab and Data Center do
   not: the server counts the `+` and `-` lines of the hunks.

## Source code is private

10. **Memory only, 60 seconds.** A per-process cache keyed by (org, link, head
    sha) holds a result for 60 seconds. It sits after the
    visibility check, so a cache hit never shows a hidden issue. A link with no
    head sha is not cached. A failure is not cached.
11. **Never stored, logged or emitted.** Patch text is not in a log line, an
    event, an error text or a database row. A host failure is a fixed code and
    text (`provider_unauthorized`, `provider_forbidden`, `provider_unreachable`,
    `provider_rate_limited` as `503`, else `provider_error`); the host's words
    are never passed on.
    A cache hit within the 60 seconds still serves after an admin disables or
    removes the connection or its credential (the issue visibility check still
    runs first). `headSha` comes from the link row, so after a missed webhook
    the diff can lag a force push by up to 60 seconds. Entries are capped at 8
    and at 16 MiB of text in all (the oldest goes first); parallel misses of one
    key share one host call.
12. **`Cache-Control: private, no-store`** on the answer. The web keeps the
    query for one minute (`gcTime`) and shows paths and patches as plain text
    nodes, never as HTML or Markdown.

## Web

13. **On demand.** Each row of the Changes block has a "Show changes" toggle.
    Nothing is read until it opens. Each file opens on its own.

## Tests

Provider fixtures are written from the vendors' documentation, not recorded
deliveries. Unit tests cover each client, the caps, the redirect rule and the
error texts. The integration test `change_request_diff_integration_test.go`
covers the read, the cache, a new head sha, cross-org and link-of-another-issue
`404`, the `409`, the `502` text and the absence of source in logs, events and
rows.
