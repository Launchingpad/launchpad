# T77 decisions (LAUN-269): cycle calendar feed (.ics)

A member can subscribe a calendar app (Google Calendar, Apple Calendar,
Outlook) to the current and upcoming cycles of the teams they see, and can
download the same calendar once. A calendar app cannot send a login, so the feed
URL holds a secret. This is a new credential type; this note is its rulebook.
The wire shapes are in `server/api/openapi.yaml`.

## The credential

1. **One feed for each member and org.** Migration 0173 adds `calendar_feeds`
   (`org_id`, `user_id`, `token_hash`; unique on both `(org_id, user_id)` and
   `token_hash`). One URL covers every team the member sees. There is no feed per
   team: a member who wants fewer teams hides them in the calendar app. The
   foreign key is composite `(org_id, user_id)` to `org_members`, `ON DELETE
   CASCADE`: a member who leaves the org, or a deleted user or agent, takes the
   feed with them.
2. **Only the sha256 is stored.** A token is 32 random bytes in unpadded
   base64url (43 characters). The table holds `sha256(token)` and `created_at`:
   no address, no User-Agent, no last-fetch time (a "last used" column would be a
   fetch log). The token cannot be read back.
3. **Shown once.** `PUT /me/calendar-feed` makes the feed and answers the URL
   once (`Cache-Control: no-store`, `Idempotency-Key` is `400`, nothing is stored
   by the idempotency layer). `GET /me/calendar-feed` answers `{enabled,
   createdAt}` and never the URL.
4. **Rotate and revoke.** A second PUT replaces the hash in one statement (an
   upsert): the old URL answers `404` at once. `DELETE` removes the row and
   answers `204` whether or not there was one. The web page says "Make a new
   URL" and "Turn off".
5. **The URL** is `{PUBLIC_BASE_URL}/api/v1/calendar/{token}.ics`. With no
   `PUBLIC_BASE_URL` the answer holds the path only and the web adds its origin.
6. **Who may make one.** Humans only, and only from a login credential (a web
   session or a native login). An agent gets `403` on all three routes (`refuseAgents`). A
   token of any kind (a PAT, and so a limited token when T67 lands) gets `403` on
   the PUT and the DELETE (`requireLoginCredential`): a feed is a read credential
   that outlives the token, so a token must not make one. A token with read scope
   may read the state (GET). Routes: write scope for PUT and DELETE, read scope for
   GET.
7. **No event, no notification.** The feed is a per-user private row, like the
   push devices (T35): no `events.Emit`, and nothing in the change feed names it.

## The public route

8. **`GET /api/v1/calendar/{token}.ics` is outside `Authenticate`**, with the
   public webhooks and the unsubscribe route. It reads no cookie and no bearer
   token, so a session or a token in the request changes nothing. It is GET and HEAD
   (HEAD runs the same check and sends no body; the rest are `405`). No rate limiter and no `Idempotency-Key`
   middleware sit in front of the token check; nothing is answered before it.
9. **It fails closed with one answer.** A path that is not exactly `{43 URL-safe
   characters}.ics` (no trimming, no padding) is `404` and is never looked up. Then the sha256 of the token
   is looked up (the compared value is a hash of the caller's input, so the
   lookup leaks nothing useful by its timing, and no constant-time compare of the
   token itself is needed). An unknown, revoked, rotated-away token, an owner who
   is deactivated, an agent, or no longer a member: the same `404 not_found` with
   the same body. The answer never says which.
10. **Access is read at each fetch.** The feed query joins the owner's
    membership and applies the T20 rule in SQL (`#61`): an org admin, an `all`
    member, or a `team_members` row for the cycle's team; any other
    `team_access` value fails closed. A hidden team's cycles never appear, a team
    removed from the member drops out of the same URL at the next fetch, and a
    cycle of an archived team or an archived cycle is left out. The query is
    tagged `-- scope: system` (no caller) and listed in `scope_optouts.golden`.
11. **Load.** At most 500 events. At most 8 feeds are built at once on one
    server; over that, a request that already has a valid token gets `503
    overloaded` with `Retry-After: 30` (an unknown token never reaches the
    limit, so it cannot use it up). The answer has an `ETag` (sha256 of the body)
    and `If-None-Match` gives `304` (a list, weak tags and `*` are accepted); `Cache-Control: private, max-age=900`;
    `REFRESH-INTERVAL` and `X-PUBLISHED-TTL` of one hour in the calendar.

## The content

12. **What an event holds.** Current and upcoming cycles (`ends_at` after now),
    one all-day event each, dates in the team's cycle time zone (`DTEND` is the
    exclusive day after the last one). `SUMMARY` is the fixed words `KEY cycle N`
    plus, when the cycle has a name, `: name`. `DESCRIPTION` is the fixed sentence
    `Cycle N of team KEY.` `URL` is the cycle page. `UID` is `cycle-{cycle id}@launchpad`
    (stable, so a calendar updates the event instead of duplicating it). `DTSTAMP`
    and `LAST-MODIFIED` are the cycle's `updated_at`, so equal data gives equal
    bytes and a stable ETag. No issue title, no count, no person, no cycle
    description. The cycle name is the one free text: it is written by the team's
    admins and members see it everywhere they see the cycle. It is kept because a
    calendar full of `ORB cycle 12` is hard to use; the ticket's "fixed sentence"
    rule is about issue text.
13. **RFC 5545 output.** CRLF line ends. Lines fold at 75 octets and a fold
    never cuts a UTF-8 sequence. TEXT values escape backslash, semicolon and
    comma; every control character (which includes CR and LF), U+0085, U+2028 and
    U+2029 becomes one space, and invalid UTF-8 becomes U+FFFD. So a cycle name can
    never end its line, start a property or an event, or add a calendar (tests).
    `X-WR-CALNAME` is the fixed text `Launchpad cycles`, never the org name.

## Logs and the proxy

14. **The token is never logged.** `logPath` shows `/api/v1/calendar/{token}`
    (the access log, the failure log and the 503 log). The production nginx
    (`deploy/nginx/default.conf.template`, and the CapRover file made from it)
    has a `location /api/v1/calendar/` with `access_log off` and `error_log` at
    `crit`, like the export ticket, because the nginx log format holds `$uri`. An
    outer proxy the operator runs may log the path: `docs/deploy.md` says to turn
    that off for this path. A revoked URL is harmless, so a leak is repaired by a
    rotate.
15. **The move bundle does not carry it** (`calendar_feeds` is `ModeSkip` in
    `internal/move/registry.go`). The token is not recoverable and the URL names
    the old host, so a copy would be a dead credential. Members make a new one on
    the new server.

## The one-off download

16. **`GET /orgs/{org}/cycles.ics`** is the same calendar for the signed-in
    caller, read scope, an attachment (`Content-Disposition`). It is a read of
    cycles like `GET /cycles`, so it follows the same team rule (`listRule`, a
    Test B sample checks that a restricted member's file holds no hidden team) and
    agents may call it. It is not a credential.

## Merge order

17. **Migration 0173 merges after every lower number.** develop ends at 0172
    and no open MR holds a higher number. golang-migrate applies versions in order and
    skips a version lower than the current one, so this migration takes the
    next free number above all of them (it was 0067, 0090, then 0151, gaps below the
    head that an install already past them would skip). Renumber again if
    another MR with a higher number merges first.
