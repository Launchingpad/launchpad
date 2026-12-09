# Decisions T90: Outbound webhooks, signed event delivery (LAUN-312)

Ticket: an org admin registers a URL that receives issue, comment and project
events from the change feed, signed, with retries and a delivery log without
bodies. Linear has "API and webhooks"; Launchpad had only chat services (T36,
fixed sentences) and personal webhooks (T40). The ticket left the payload, the
team scope, the secret handling and the limits open. The builder decided each
one on a recommendation; the choices are marked "chosen" and are listed again
under "Open choices". Change any of them with a new record.

This record reuses: `decisions-T36-chat-services.md` (URL checks, the guarded
client, the sealed write-only URL, the sender policy), `decisions-T38-chat-service-team.md`
(one team per row, `409 team_in_use` on team delete), `decisions-T40-personal-webhooks.md`
(the sender and the outbox), `decisions-T35-mobile-push.md` (no allowlist, the
dial guard is the control), `decisions-T13-notifications.md` and T37 (the
consumer reads the change feed; no write path imports `internal/notify`) and
`decisions-T20-team-access.md` (every event has a scope; a hidden team is
never named).

## Threat model

- **SSRF.** The admin types the URL, so any admin can aim the server at an
  internal address. Control: the one guarded client (`notify.NewChatClient`, built
  on `netguard.NewClient`): public addresses only at dial time, no redirect, no
  proxy, the app's own subnets refused, TLS 1.2 or newer. Save-time checks are
  the custom-webhook checks (`ParseCustomWebhook`: https, no user info, no
  literal private or legacy IPv4 spelling, no local name), a second line only.
  No second HTTP client or dialer. The reply body is read up to 4 KiB and
  dropped; a redirect is a failure, never followed. The status code and a fixed
  word are the only things kept of a reply.
- **Oracle.** A test or a delivery tells the admin "unreachable", "blocked",
  a status code. That is a small port-and-host oracle against public hosts
  only (the guard refuses private ones before any packet). Bounded by the test
  limiter (6 a minute per org), the 10 webhooks per org, and the hourly cap.
  Accepted, as T36 and T40 accept it.
- **Forgery by a third party.** Anyone who knows the URL can post to the
  receiver. Control: the HMAC signature (below) with a secret only the
  receiver and this server know.
- **Replay.** A captured delivery can be sent again. Control: the timestamp is
  inside the signed string, the receiver checks a 5 minute window; each
  attempt is signed anew with a fresh timestamp; the delivery id is stable so
  a receiver can drop a duplicate.
- **Leak of the URL or secret.** The URL can hold a token (a query is allowed),
  the secret signs everything. Both are sealed, write-only, never logged, never
  in an event, a response (but the one-time reveal of a secret below) or an
  idempotency row.
- **Data egress.** A webhook sends data out of the install. The body holds ids,
  field names and fixed words only (payload section). No title, no name, no
  comment text, no description, no email.
- **Hidden teams.** A webhook is the delegate of ONE team (T20): it receives
  only events of that team.
- **A failing receiver** must not slow notifications, mail or chat: it has its
  own cursor, tables, lock and sender (isolation section).

## The shape

1. **An org webhook belongs to ONE team** (chosen, as chat T38 #1, #9). `team_id`
   is required, composite FK `(org_id, team_id)` to `teams`, no cascade. There
   is no "all teams" webhook; for several teams add several webhooks. Reason:
   the team is the access boundary of T20; an org-wide webhook would be a
   viewer of every team and could not honour a restricted team.
2. **At most 10 per org**, checked in the create transaction under the org
   row lock (`FOR NO KEY UPDATE`), `409 integration_limit` over it. Reason:
   bounds the deliveries one event can make.
3. **Org admins only.** Routes are admin scope, then `refuseAgents`. A member
   gets `403`. An agent token gets `403 forbidden` even with admin scope.
   Reason: the page shows where org data goes; agents never manage
   integrations (T10, T36).
4. **Fields.** `name` (1 to 40 characters, no control characters, unique per
   org ignoring case, `409 conflict` when taken), `teamId`, `url` (sealed,
   write-only; only the host is returned), `resources` (below), `enabled`, a
   status (`lastOkAt`, `lastStatus`, `lastError` as a fixed word). The kind
   is always the custom kind of T36: any public https host.
5. **Team delete.** A team with webhooks is `409 team_in_use` (T38 #10), same
   transaction rule. An archived team is refused on create and on a team
   change (T38). A webhook already in a team that is archived later keeps it;
   the sender skips its deliveries (`gone`).

## The secret and the signature

6. **The signing secret is made by the server** (chosen): 32 random bytes from
   `crypto/rand`, text form `whsec_` plus base64url without padding (49
   characters). It is returned ONCE, in the `201` of the create and in the `200`
   of a rotation, as `secret`; never again (a GET, a PATCH and every list omit
   it). Reason: a server-made secret has full entropy and the admin cannot
   pick a weak one; a one-time reveal is how tokens work here. These routes
   use `idempotency.Reject`, so the secret is never stored in an idempotency
   row. The create and the rotation responses carry `Cache-Control: no-store`.
7. **Sealing.** A new keyring, `platform.WebhookKeyring` (HKDF of
   `SETTINGS_ENCRYPTION_KEY`, info string `launchpad outbound_webhooks sealing v1`,
   frozen). Not `Keyring`, `GitKeyring`, `BackupKeyring`, nor the chat
   keyring. Columns: `outbound_webhooks.url_enc`, `outbound_webhooks.secret_enc`,
   `outbound_webhooks.secret_prev_enc`; scope per webhook, `owh.<org id>.<id>`,
   stored in `seal_scope` and checked on every open, so a blob copied to
   another row, org or column does not open. Without the key a create is
   `409 encryption_unavailable`.
8. **Rotation** (chosen): `POST /webhooks/{id}/rotate-secret` makes a new secret
   and keeps the old one as `secret_prev` for 24 hours (`secret_prev_until`).
   While it lasts, every delivery carries a signature for each secret, so the
   receiver can switch without a gap. A second rotation inside the window
   replaces the previous secret with the one it rotates away from. After the
   window the sender stops signing with it, and its pass sets `secret_prev_enc`
   and `secret_prev_until` to NULL (fix round: a dump of the database no
   longer holds a retired secret). Rotation does not need a new URL.
9. **The scheme** (the Stripe style, documented in `docs/features.md`). Headers:
   - `Launchpad-Signature: t=<unix seconds>,v1=<hex>[,v1=<hex>]`, where `v1` is
     lowercase hex of HMAC-SHA256 over the ASCII bytes `<t>.<raw body>` with the
     secret text (the whole `whsec_...` string) as the key. One `v1` per active
     secret, the current first.
   - `Launchpad-Event: issue.updated` (the event type),
   - `Launchpad-Delivery: <delivery id>` (stable over the retries),
   - `Content-Type: application/json`, `User-Agent: Launchpad-Webhooks/1`.
   The receiver must compare in constant time and refuse a `t` older than 5
   minutes. Each attempt (also a retry) uses a new `t`, with the same body.
   Reason: a retry hours later would otherwise always fail the window.

## The payload

10. **The body is an envelope of ids and field names** (chosen; the ticket
    allowed "ids only or a documented payload"):

    ```json
    {"id":"<delivery id>","type":"issue.updated","createdAt":"...Z","orgId":"...",
     "teamId":"<the webhook's team>","seq":1234,
     "entity":{"type":"issue","id":"..."},"actorId":"...|null",
     "data":{"id":"...","identifier":"ORB-12","teamId":"...","stateId":"...",
             "changes":["stateId","sortOrder"]}}
    ```

    `data` is the feed payload filtered through an ALLOWLIST (`webhookData`): a
    key is kept only when it is `identifier`, `changes`, `reason`, `kind`,
    `action`, `source`, `emoji`, `targetType`, or ends in `Id` or `Ids` with a uuid
    (or null, or a list of uuids) as value; `changes` and `reason` are string
    lists or a fixed word. Everything else (names, titles, text, numbers
    that may hold counts of hidden rows) is dropped. A key added to a payload
    later is dropped until this list names it, so the rule holds by default.
    Reason: the privacy rule of T33, T36 and T40: no title, no name, no text
    leaves the server in a push. A receiver that wants the text calls the REST
    API with its own token. The `emoji` key is the T41 one emoji sequence of a
    reaction, not free text.
11. **Which events** (`resources`, chosen): a webhook ticks resource types;
    the default is all. The event type is mapped to its resource by the part
    before the dot: `issue` (created, updated, deleted), `comment`, `relation`,
    `attachment`, `reaction`, `project` (created, updated, deleted, update_due),
    `project_update`, `milestone`, `document`, `cycle`. Never delivered: the
    org-wide and admin kinds (statuses, labels, products, views, org, onboarding,
    guidance, git identities, slack, chat services, push, member access,
    team events, `webhook.updated`). Reason: those are org settings, not work
    items, and several are admin-only data. `[]` is allowed (nothing is
    delivered; the webhook stays for the test ping).
12. **Team scope** (chosen). An event is delivered to a webhook when its
    stored scope names the webhook's team: scope `any` with the team in the
    list; scope `all` only when the list is exactly the webhook's team (a
    relation between two teams needs a viewer of both, a webhook sees one);
    scope `org`, `admin` and `legacy` never (T38 #7: no team, no post). A project
    with several teams delivers to the webhooks of each of them (T38 #8). The
    scope is the one frozen at emit time (T20 #53); the sender does not read
    the issue again, so an issue moved to another team later does not change
    which webhooks already got its earlier events.
13. **The body is built at send time** from the `events` row, so the outbox
    holds no copy of data. The event can be gone (retention or a restore): the
    row is skipped `gone`.

## Delivery

14. **The dispatcher** (`WebhookDispatcher`, in `internal/notify`, own file)
    reads the change feed like the notification consumer, with its OWN cursor
    (`webhook_cursors`, one row per org, seeded at the org's max seq on first
    run: no history) and its OWN org try-lock (`devops:webhook-dispatch:<org>`),
    in its own transaction. It makes one outbox row per matching enabled
    webhook per event (`UNIQUE (webhook_id, event_seq)`, so a replay makes no
    second delivery). It skips events older than 24 hours (T13) and events older
    than the webhook (`events.created_at < webhook.created_at`): a new webhook
    gets no backlog. No write path imports it (`TestNoWritePathImportsNotify`
    stays green). It wakes on the broker like the consumer.
15. **The sender** (`WebhookSender`) is the T40 sender with its own table and
    lock (`devops:webhook-send`): runs at boot and every 15 seconds; the chat
    constants (24 hour expiry, retries after 1m, 5m, 30m, 2h, 12h then dead,
    stuck rows back after 10 minutes, a 30 day prune, 10 rows per org per pass
    round-robin per webhook then 200 in all, the 60 second pass budget, the
    tarpit that releases the rest of an unreachable webhook's rows in the
    pass). One request per row, timeout 10 seconds, the guarded client.
16. **Failure words and what retries.** The chat words (`chat_unreachable`,
    `chat_blocked`, `chat_redirect`, `chat_rate_limited`, `chat_unavailable`,
    `chat_rejected`, `chat_gone`, `chat_unreadable`) in the log, plus the HTTP
    status. A 2xx is sent. A 3xx is `chat_redirect` and dead at once. A 429
    retries and honours `Retry-After` (cap 1 hour). A 5xx and a network failure
    retry. A `410` is dead at once. A `404`, `408` and `425` retry (a receiver
    may be in a deploy) unlike chat, where 404 is a removed webhook. Other 4xx
    are `chat_rejected`, dead at once: the same body would fail again. A dead
    row stays in the log 30 days.
17. **Send-time re-check**, in order, a skip with a fixed reason: the webhook is
    gone or off (`disabled`), the team is archived or gone (`gone`), the resource is no longer ticked (`not_selected`), the
    URL or secret does not open (`unreadable`), the event is gone (`gone`),
    the hourly cap (`rate_cap`). Reason: T20 #63 and T40 #13.
18. **Rate cap: 1000 delivered per webhook per rolling hour** (chosen; chat is
    60 because a post is for people; a receiver is a machine), counted from
    its own sent rows; over it the row is skipped `rate_cap`, dropped not
    queued, and counted in the log. A fixed constant, no setting.
19. **No auto-disable** (chosen, as T40 #18). A failing webhook stays on; its
    status shows the last word and status; each delivery dies after its
    retries. The admin switches it off.
20. **A change of the URL, the team or an off switch deletes the waiting
    rows** in the same transaction (T38 #11, LAUN-231): a delivery queued for
    the old URL or team must not reach the new one. A rotation changes no
    queue.

## The delivery log

21. **The log is the outbox**: one row per delivery with `id`, `eventSeq`,
    `eventType`, `state` (`pending`, `sending`, `sent`, `skipped`, `dead`),
    `attempts`, `lastStatus` (the HTTP status of the last attempt, or null),
    `lastError` (a fixed word), `skipReason`, `createdAt`, `sentAt`,
    `nextAttemptAt`. Never a body, a header, a URL or a reply.
    `GET /webhooks/{id}/deliveries?limit=` (1 to 100, default 50, newest
    first) is admin and read-only. The webhook list also holds the
    `rateCappedCount` of the last 24 hours. Rows older than 30 days are pruned.
    No manual redelivery in this ticket.

## Routes (under `/orgs/{org}`, admin scope, `refuseAgents`)

22.
    - `GET /webhooks`: `{available, limit, items}`.
    - `POST /webhooks` (201): `{name, teamId, url, resources?, enabled?}`; the
      response is the view plus `secret` once. `idempotency.Reject`.
    - `GET /webhooks/{webhook}`.
    - `PATCH /webhooks/{webhook}`: `{name?, teamId?, url?, resources?, enabled?}`;
      `idempotency.Reject` (the URL is a secret).
    - `DELETE /webhooks/{webhook}` (204, idempotent; the deliveries cascade).
    - `POST /webhooks/{webhook}/rotate-secret` (200): the view plus `secret`
      once. `idempotency.Reject`.
    - `POST /webhooks/{webhook}/test` (200 `{ok}`): one signed `ping` event
      (`data` empty) delivered at once, not queued; 6 a minute per org, in
      memory per process (`429 rate_limited`); a failure is `502
      chat_send_failed` with the fixed word (no new error code). Works for a webhook that is off. The webhook
      is read first, so another org's id is `404` and uses no token.
    Cross-org (AGENTS.md): another org's webhook in the path is `404` on every
    verb (delete: `204`, removes nothing); a `teamId` of another org or an
    unknown team is `400 validation_failed`. Each route has an `adminRule()` in
    `internal/api/teamrules.go`.

## Events and logs

23. **`webhook.updated`** (action `created`, `updated`, `deleted`, `rotated`):
    entityType `org`, the org id as the entity id, payload `action`, `webhookId`,
    `teamId`, `enabled`, `resources`; never the name, host, URL or secret. Scope
    `admin` (chosen, unlike chat services which use the team scope): that a
    webhook exists is integration data for admins. It is the LAST statement of
    the transaction. The test, the deliveries and the sender emit nothing. The
    dispatcher never delivers it. The web refetches on it.
24. **Nothing secret in a log.** The dispatcher, the sender and the test log
    counts, ids and fixed words only; never a URL, a host, a name, a secret, a
    signature or a body.

## Data (migration 0181)

25. `outbound_webhooks`, `outbound_webhook_deliveries`, `webhook_cursors`.
    The down drops all three (the webhooks and their log are lost; an older
    image has no such feature). The number 0181 is the next free number
    after develop's 0180 (the first plan said 0077; renumbered when the MR was
    brought up to date).
26. **Move (T46).** `outbound_webhooks` is `ModeCopyReseal` with its three sealed
    columns under the new ring; on import every webhook comes in with
    `enabled = false` (chosen, like backups off after import: two installs
    must not deliver the same events to one receiver; the admin switches it on
    after the cutover). `outbound_webhook_deliveries` and `webhook_cursors` are
    `ModeSkip` (a pending delivery would be sent twice; the cursor restarts at
    the org's last seq). A server without the key refuses the export or the
    import of sealed rows as for the other rings.

## Web

27. **Settings > Webhooks** (`/settings/webhooks`, admin only, group
    Organization): the list (name, team, host, resources, status chip), Add,
    Edit, Send test, Rotate secret, Remove, and a delivery log table (time,
    event type, state, status, attempts). The secret shows once in a dialog
    with a copy button and the words "shown once"; the URL and secret are
    `type=password` inputs, never shown again. A "What's new" entry.

## Open choices (builder's defaults, say if wrong)

- One team per webhook, no org-wide webhook (#1).
- Server-made secret, shown once, rotation with a 24 hour overlap (#6, #8).
- The payload is the allowlisted envelope, no names, no text (#10); an
  "include titles" option is NOT built, because it would weaken the privacy
  rule; it needs a new record.
- Resource types as listed (#11); project and document events of a project with
  no team are not delivered to anyone (#12).
- `webhook.updated` has admin scope (#23).
- 1000 deliveries per webhook per hour, 10 webhooks per org (#2, #18).
- 404 retries, unlike chat (#16).
- No auto-disable (#19); no manual redelivery (#21).
- Imported webhooks come in switched off (#26).

## Not built / honest limits

- No manual redelivery and no event replay from a given seq.
- No per-webhook rate setting and no auto-disable.
- No delivery of the org-level events (statuses, labels, members, teams).
- A webhook sees the stored scope of an event: a user who loses access to a
  team does not change what the webhook receives (the webhook is not a user).
- Delivery is at least once: a crash between the HTTP reply and the database
  write sends a delivery again, with the same `Launchpad-Delivery` id.
- Order is not guaranteed across retries; `seq` orders events.

## Build notes

What LAUN-312 built: migration `0181_outbound_webhooks`, queries `db/queries/outbound_webhooks.sql` (admin and
system tags, in the golden file), `platform.WebhookKeyring`, `notify.WebhookAdmin` (the admin API),
`notify.WebhookDispatcher` (own cursor and lock), `notify.WebhookSender`, `notify.WebhookPoster` (the signing and
the one guarded client), `webhookData` (the allowlist), the event `webhook.updated` (admin scope, backfill case),
the routes in `internal/api/webhooks.go` with `adminRule()` entries, the OpenAPI paths and schemas, the team delete
check in `internal/tracker/cycles.go`, the move registry rows and keyring, and the web page `WebhooksPage`.

Tests: notify `TestWebhook_*` (signed envelope without text, replay, team scope and resources, no backlog and stale
events, retries and the dead letter, send-time re-checks, rate cap, rotation overlap, test ping, sealing scope, limits)
and the unit tests (signature, secret format, resource map, scope rule, the allowlist); api `TestWebhooks_*` (auth
and agent 403, secret once, validation and SSRF refusals, Idempotency-Key 400, cap, no key, cross-org, team delete
and archive, no secret in a response, log, event or idempotency row) and `TestOpenAPIWebhookSchemasMatchModels`;
platform `TestWebhookKeyringBindsColumnAndScope`; move `TestRoundTrip` (reseal, off on import, deliveries and
cursors skipped); web `webhooks.test.tsx`.

### Not tested

- No real receiver: tests deliver to an `httptest` TLS server through the real dial guard (the test policy opens
  127.0.0.1 only). The dial-time refusal of a public name that resolves to a private address is the chat client's
  and is tested there (`netguard`).
- The web page was tested with a mocked API in jsdom, not a real browser.
- Two concurrent creates at the cap (the org row lock) are not raced in a test.

### Carried

- The migration number is 0181 (first planned as 0077, renumbered after develop reached 0180).
- The delivery log is read as the newest 100 rows; there is no paging and no filter by state.
- A webhook whose team has restricted members still delivers every event of the team (the webhook is not a user).

## Fix round after review

28. **The receiver contract is documented in one place:** `docs/features.md`,
    section "Webhooks (signed event delivery)": event types, the keys of
    `data` for each resource, a sample envelope and ping, the headers, the
    versioning rule (ignore unknown keys), order (`seq` orders events, delivery
    order is not guaranteed), dedupe on `Launchpad-Delivery`, the response
    contract and retry schedule, the cases that are never delivered, and the
    URL rules. `docs/deploy.md` keeps only the operator notes and a link (one
    source of truth).
29. **Receiver samples** (Node and Python) were run against a fixed
    known-answer vector. The vector is a literal in
    `TestWebhookSignatureKnownAnswer` (hex made by an independent HMAC) and is
    printed in the docs. A receiver accepts when ANY `v1` matches, compares in
    constant time, uses the raw bytes, and accepts a `t` within 5 minutes in
    either direction (a small future skew is fine).
30. **The previous secret leaves the row** once its window ends: every sender
    pass runs `ClearExpiredOutboundWebhookPrevSecrets` (system scope) and sets
    both `secret_prev_*` columns to NULL. Chosen over "clear at the next write"
    so a dump after the window never holds a retired secret, with no wait for a
    write.
31. **Web:** the delivery log has a legend for pending, sending, sent, skipped
    and dead, shows `nextAttemptAt` for pending rows, and shows the fixed
    words of `lastError` through `WEBHOOK_WORDS`. The row names the ticked
    resources. The limit text uses the server's `limit`. The create and rotate
    mutations use `gcTime: 0` and call `reset()` once the secret is captured,
    so the mutation cache never holds it (the dialog state holds it until it
    closes, as before).
32. **Tests added:** exact allowlist output for a realistic payload of each of
    the ten resources (fixtures copied from the emitters in `internal/tracker`,
    so a new emitted key fails the test until it is decided), the whole retry
    schedule with the injected clock (1m, 5m, 30m, 2h, 12h, dead on the sixth
    failure, no retry of a dead row), and the cleared previous secret.
33. **Not now (follow-up):** paging and a state filter on the delivery log.
