# T109 decisions (LAUN-318): the generic inbound webhook

One public route, `POST /api/v1/hooks/{hook}`, makes one issue in a team from
a JSON body. Zapier, a support tool or Sentry (through a relay, see #11) can
then create issues without a native app each. Migration 0199 (`inbound_hooks`).
The wire shapes are in `server/api/openapi.yaml`.

## The route

1. **Public, outside `Authenticate`, in front of nothing.** No rate limiter and
   no `Idempotency-Key` middleware, the rule of the git webhooks (AGENTS.md).
   The path is `/api/v1/hooks/{hook}` (the `/api/v1` prefix of every route; the
   hook id is a uuid). The route has an `outsideRules` entry (`none`: the hook
   names ONE team).
2. **The secret is checked BEFORE the body is read.** Header
   `X-Launchpad-Hook-Secret`. Order: header present and at most 200 bytes, the
   hook id parses, the hook row is read by id, the sha256 of the header is
   compared with `subtle.ConstantTimeCompare` (a missing hook compares against
   a fixed dummy hash), the hook is enabled. Every failure is ONE
   `401 unauthenticated` with one text: a malformed id, an unknown hook, a
   disabled hook, a wrong or missing secret look the same. Only then the body
   is read, through `http.MaxBytesReader` (256 KiB, `413 payload_too_large`) within an absolute read deadline (the git webhooks' value, `gitReadDeadline`, 5 seconds; a connection that cannot take a deadline is refused `503`, fail closed).
   A test sends a huge body with a wrong secret and wants `401`, not `413`.
3. **Delivery answers.** `201 {status: "created", issueId, identifier}`; `200
   {status: "ignored"}` for a body the mapping reads as no issue (a Sentry
   "resolved"); `400` for a body that is not JSON, has no title or a bad
   priority. The answer names the identifier of the issue the secret holder
   just made; it names nothing else. No dedupe: a sender that retries makes a
   second issue (see #12).

## The secret

4. **Stored as a sha256 only, no keyring.** The ticket asked for a sealed
   secret. A header secret needs no plaintext to be checked, so the stronger
   choice is the one the GitLab webhook token already has (T5): store
   `sha256(secret)` (`secret_hash bytea`, 32 bytes, CHECK). The secret
   (`lpin_` and 32 random bytes in base64url) is shown ONCE, in the create and
   rotate answers, which are never idempotency-stored (`idempotency.Reject`).
   No new keyring, no `SETTINGS_ENCRYPTION_KEY` dependency, and the secret
   cannot be read back by anyone, a DB reader included. If a later hook kind
   needs the plaintext (an HMAC of the body, as Sentry signs), it needs a
   sealed column through a keyring then; that is a new decision.
5. **Never logged or emitted.** The handler logs nothing of the header. The
   event payloads hold ids and a fixed word. `TestInboundHook_*` checks the
   logs and the events for the secret.
6. **Rotation is immediate.** `PATCH ... {"rotateSecret": true}` replaces the
   hash; the old secret is `401` at once (no overlap window). A sender that
   needs no gap makes a second hook, switches, and deletes the first.

## The admin routes

7. **Per team, org admins only.** `GET`, `POST` `/teams/{team}/inbound-hooks`,
   `PATCH`, `DELETE` `/teams/{team}/inbound-hooks/{hook}` (admin scope,
   `adminRule`). A hook has a name (1 to 100 characters), a kind, an enabled
   flag and the creator (kept for display; a deleted user leaves the hook).
   At most 10 hooks per team (`400 validation_failed`, checked under the team
   row lock). A team of another org, or a hook of another team, is `404`; the
   composite FK `(org_id, team_id)` stops a hook naming another org's team. A
   team delete cascades its hooks (they hold configuration only).
8. **Agents get none of these routes** (`403`, as T44 #9): the secret must not
   land in an agent's log. A hook can still be CALLED by anything that has the
   secret.
9. **Event: `team.updated`, no new type.** A create, a change, a rotation or a
   delete emits `team.updated` (the LAST statement of the transaction, scoped
   to the team) with `changes: ["inboundHooks"]`, the team id and key and the
   `hookId`. No name, no secret. A PATCH that changes nothing emits nothing.
   Reusing the type (as T44 does for `gitWorkflow`) adds nothing to the event
   enum, the backfill or the web client list.

## What a delivery writes

10. **One issue, no person.** The issue goes to the team's default state (when it is missing or archived, the first
    non-archived backlog state; with none, `409 conflict` with a fixed text and nothing written. A team deleted mid-request is the `401` of #2), at the top of its column, with the next number
    under the team's rank lock, the way `CreateIssue` does. `creator_id` and
    `assignee_id` are NULL: the sender is not a user. The state history row has
    `source = 'system'` and no actor (no new CHECK value, so no CHECK rewrite).
    `issue.created` is the LAST statement of the transaction, scoped to the
    team, with no actor and `source: "inbound_hook"` and `hookId` (ids only: no
    title, no text). Notifications: the consumer finds no assignee and no
    actor, so it notifies nobody; chat services post their fixed sentence
    (T37). The write path imports no `internal/notify`.

## The mapping (a pure function of the body)

11. **No outside service is called.** The mapping reads the body and nothing
    else. A link in a body is kept as text and never fetched; only an absolute
    `http(s)` URL is kept (no `javascript:`).
    - `generic`: `title` (required; trimmed; clipped to 500 characters),
      `description` (clipped to the issue limit), `priority` (0 to 4 or
      `none`, `urgent`, `high`, `medium`, `low`), `labels` (names; at most 20).
      A label that does not exist is skipped: a sender cannot make labels, and
      a stale name must not lose an alert. The team's label beats an org label
      of the same name (T21). Other keys are ignored.
    - `sentry`: an issue alert (`data.event`, `data.triggered_rule`), an issue
      webhook (`data.issue`) or the legacy webhook (`message`, `culprit`,
      `level`, `url`). Title: the event title (else `message`); description: a
      fixed first line, then the level, culprit, alert rule and link as text;
      priority from the level (fatal urgent, error high, warning medium, info
      and debug low). An `action` that is not `triggered` or `created`
      (resolved, assigned, archived) is `ignored`.
    **NUL characters** in any mapped field (title, description, labels, Sentry
    fields) are stripped, since the database refuses them and a relay cannot be
    asked to clean an alert. A title that is empty after the strip is `400`.
12. **Known limits, on purpose.** (a) The secret is a header, so a sender must
    be able to set a header. Sentry's own integration webhooks cannot; they
    sign the body (`Sentry-Hook-Signature`) instead. Checking that signature
    would need the plaintext secret (a sealed column) AND reading the body
    before the check, which the rule of this route forbids. Today Sentry
    reaches the `sentry` kind through a relay that can set a header (Zapier,
    a small function). (b) No dedupe key: Sentry sends one alert once per
    rule firing; a retry makes a second issue. A later ticket can add a
    `dedupeKey` field (a unique index per hook) without a change to this
    shape. (c) No per-hook rate limit: the route is open to a secret holder by
    design (AGENTS.md), bounded by the body cap.

## Shared create path (LAUN-416)

16. **A delivery goes through `createIssueTx`, the path of `POST /issues`.**
    `ReceiveInbound` no longer calls `InsertIssue` itself. It checks the hook
    and its team, picks the state (#10, the fallback stays), resolves label
    names leniently (#11), then calls `createIssueTx` with an unexported
    `inbound` marker (never from a request body). The marker only changes who
    is named: `creator_id` and the actor are NULL, the state change is
    `source 'system'`, and the event payload holds `source: "inbound_hook"` and
    `hookId` (ids only). Everything else is shared, so a delivery now meets:
    the Triage-off case (see below),
    the triage rules (T105), the duty fill and notify ids (T106), cycle
    auto-add, and the first description version (author NULL). The org of the
    call is the hook's own and sees only the hook's team. A default state of type Triage on a team with Triage OFF is
    unusable, like an archived default (#10): the hook falls back to the first backlog state and
    answers `201`, never a `400` (a sender such as Sentry would retry and lose the alert); no
    rule, duty fill or Triage gate runs for that issue. A team deleted before the number is
    taken is the single `401` of #2, never a `400` naming the team. A priority the
    sender did not set is left open, so a rule may set it; a priority the
    sender set is a caller value a rule never overwrites. The public route,
    the secret check before the body, no `Idempotency-Key` and the
    `issue.created` event as the LAST statement are unchanged. No migration:
    the existing source values are enough.

## Web, MCP and the move

13. **Web.** Settings, Teams, a "Webhooks" button per team (admins): list,
    add, turn on or off, new secret, delete. The secret and the address show
    once in component state, never in storage or a URL.
14. **No MCP tool.** The routes are admin and refuse agents; the MCP golden
    files do not change.
15. **Move (T46).** The table travels (`ModeCopy`): it holds hashes, so no
    re-sealing, and senders keep working after a move.
