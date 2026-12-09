# Decisions T67: limit an API token to chosen teams (LAUN-300)

A token may list teams when it is made. It then sees the teams of its owner
that it also lists, and nothing else. This is open point I of T20 (#32 said "not
in v1, a small follow-up"). It only narrows: a token never reaches a team its
owner cannot reach, and a list never grows. Every other T20 rule holds.

## Model

1. **A column and a join table.** Migration 0164 adds `api_tokens.team_limited`
   (boolean, default false) and `token_teams (org_id, token_id, team_id)`.
   The column is the limit; the table is its list. Why both: deleting a team
   cascades its `token_teams` rows, and "no rows" must not mean "no limit". A
   limited token whose last listed team is deleted keeps the flag and sees no
   team; it never widens. (Choice: join table over a `uuid[]` column, because
   the composite foreign keys below are the T20 tenancy rule and an array has
   none.)
2. **Composite keys.** `(org_id, token_id)` references a new
   `api_tokens (org_id, id)` unique key, and `(org_id, team_id)` references
   `teams (org_id, id)`; both cascade. A row cannot name another org's team or
   file itself under another org. A CHECK says `team_limited` needs
   `kind = 'pat'` and a non-null `org_id`: a web session or native token is
   never limited ("sessions never carry this") and an unpinned token cannot be.
3. **Down.** It refuses while a live (not revoked, not expired) limited token
   exists, and changes nothing: an older image would read the token as
   unlimited and its reach would grow. Revoke those tokens first (docs/deploy.md,
   "Rollback past team access"). It then drops the table, the column and the
   keys. This is the same shape as the 0041 down.
4. **Move an install.** `token_teams` is copied with `api_tokens`
   (`internal/move/registry.go`), so a limited token stays limited.

## Reach

5. **One place narrows.** `auth.RequireOrgMember` builds the owner's access
   exactly as before (T20 #13), then, for a limited token, reads
   `ListTokenTeamIDs` and calls `TeamAccess.Narrow`: the intersection. Every
   query already filters by `org.Access`, so every route class (list, path,
   body, filter, own, inbox) follows with no change. `tracker.StillAuthorized`
   does the same on every stream page, so the event and inbox streams follow the
   owner's later change (a team the owner loses is lost by the token at the
   next page, with the `access` event of T20 #56). An owner who gains a team
   gives the token that team only if the token lists it.
6. **A limited token acts as a member.** `Org.Role` is `member`
   (`auth.LimitedRole`) whatever its owner's role. So the admin-only reads
   (admin events in the feed, member emails and team access in `GET /users`)
   are left out, and `GET /orgs` shows role `member`. The token's access is
   never `All`, even for an org admin owner: an admin owner's token limited to
   ORB sees ORB only.
7. **No admin scope.** A limited token cannot have the `admin` scope
   (`400 validation_failed` at creation). The admin routes act on the whole
   org (members, tokens, team settings) and would let the token mint an
   unlimited token. Even a row that has the scope anyway is refused on the
   admin routes by the role in #6 (`403 forbidden`; a test inserts one).
8. **A hidden row is still `404`.** The same words and shape as a missing row
   (T20 #23). A body reference to a team outside the token is `400`. Org-level
   resources (labels, products, members, the org row) are unchanged, as for a
   member who lacks the team; the org's default team key is `null` in the org
   row and in `GET /orgs` when the token does not list it.
9. **Agent users.** The agent's own access mode (`all` or `selected`, T20
   #31) is the owner's set; the token narrows it. One agent, one team: an agent
   with `all` and a token listing `ORB`.
10. **Delivery and notification settings are refused.** Delivery (personal
    webhooks, push devices, mail, follows, subscriptions, the inbox and its
    stream) follows the OWNER's access, not the token's. A webhook set through
    a token limited to ORB would carry identifiers and activity of the owner's
    other teams out. So a team-limited token gets `403 forbidden` ("not
    available to a team-limited token") on every route that `refuseAgents`
    refuses for agents: `/me/webhooks*`, `/me/push-devices*`,
    `/me/notification-settings*`, `/me/teams/{team}/follow`,
    `/issues/{issue}/subscription`, `/notifications*`, `/me/views`,
    `/me/reviews`, `/me/git-accounts*`, `/me/preferences`, `/me/sessions*`, `/teams/{team}/git-workflow`, GETs
    included. The check is in ONE place, `refuseAgentsWith` in
    `internal/api/notify.go`, so a new route that agents are refused on gets it
    too. `refusesLimitedToken` in `teamrules.go` lists them for
    `TestTeamRules_LimitedToken`, which probes each. Chat services and `/push` stay
    refused by ROLE (admin only), not by this rule. Agents and tokens' secrets
    are unchanged.
10a. **Idempotency keys are per user (T11), so a limited token has its own
    namespace**: the stored key is a sha256 of the token id and the key. It
    never replays the answer of a wider token of the same user.
10b. **Org export (LAUN-324).** A route that reads the whole org (the export
    in MR !281) must be an admin route, so a limited token gets `403`, or must
    filter by `org.Access`.

## API, CLI, web

11. **`POST /tokens` takes `teams`** (keys or ids; 1 to 50; optional, absent is
    no limit). An empty list is `400` (it reads as "no limit" to one client and
    "no team" to another). Each team is resolved with the CALLER's access: an
    unknown team, another org's team and a team the caller cannot see are the
    same `400 unknown team`. A team the OWNER cannot see (an agent without it)
    is allowed: the intersection decides, and the owner may gain it later.
    Duplicates collapse. The token and its rows are one transaction. A web
    session may set `teams`; it narrows.
12. **`Token.teams`** in `POST` and `GET /tokens`: the sorted team keys, or
    `null` for no limit. An empty list is a limited token whose teams were all
    deleted. **A token's teams are fixed**: there is no edit. To change them,
    make a new token and revoke the old one.
13. **`server mint-token --teams KEY[,KEY]`** (comma list, as `--scopes`). Not
    given is no limit; given and empty is refused. The operator may name any
    team of the org. The line on stderr says which teams. (Choice: a comma list
    flag, not a repeated `--team`, to match `--scopes`.) `deploy.sh --mint-token`
    passes it on unchanged.
14. **Web.** The token form (Settings, API tokens and the agent dialog) has the
    "All teams / Selected teams" control of T20 #75 (`TeamAccessField`). "All
    teams" sends no `teams`. The list has a Teams column (`All teams`, the keys,
    or `No team`), read only. The audit line of the create names the teams.
15. **MCP.** No code: it calls REST with its token. `docs/mcp.md` says how to
    make a token for one team. The golden tool files do not change.

## Tests

16. `TestRequireOrgMemberTeamLimitedToken` and `TestTeamAccessNarrow`
    (auth); `TestTeamRules_LimitedToken` runs Test B (every rule, every Ref,
    every admin route) with `f.restricted` swapped for a limited token of an
    all-teams user (`limitRestricted`), so any new rule is run against it;
    `TestTeamRules_LimitedToken_Admin`, `TestEventsFeed_LimitedToken` (Test D:
    the feed equals a restricted member's, an admin owner's has no admin
    events, the stream hides HID), `TestEventsStream_LimitedTokenFollowsOwner`,
    `TestTokenTeams_API` (create, list, refusals, owner gains and loses a team,
    team deleted does not widen, cross-org), `TestTokenTeams_Database`,
    `TestMigration0164_TokenTeams`, `TestMintToken_Teams`. Test C: the three new
    queries carry scope tags (`system` for the per-request read, `admin` for the
    write and the list).

## Choices made here (not settled by an earlier record)

- Join table plus a `team_limited` flag (#1), not an array column.
- A limited token acts as `member`, even for an admin owner (#6), and cannot
  have the admin scope (#7).
- An empty `teams` list is `400` (#11); a team the owner lacks is allowed (#11).
- Fixed at creation, no edit (#12), as the ticket says.
- `--teams` comma list for `mint-token` (#13).
- The down refuses while a live limited token exists (#3).
- Delivery and notification routes refuse a limited token (#10); the
  idempotency key is namespaced per limited token (#10a).
- Migration number 0164: develop was at 0163 and no open branch uses a higher number;
  this change was renumbered from 0058, 0102 and 0141, and merges after them.
