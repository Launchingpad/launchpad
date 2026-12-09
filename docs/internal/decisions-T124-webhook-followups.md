# Decisions T124: Outbound webhooks, follow-ups (LAUN-374)

Ticket: the follow-ups that `decisions-T90-outbound-webhooks.md` left open:
manual redelivery, a choice of event types, auto-disable, delivery log paging
and a state filter, org-level events, cross-team relation events and a Go
receiver guide. This record only adds to T90. Where T90 said "no auto-disable"
(#19), "no manual redelivery" (#21) and "no paging" (#33), this record replaces
that line. Everything else in T90 stands: the guarded client, the sealed URL
and secrets, the allowlisted body, the one-team scope, the admin-only routes.

The ticket asked questions. Each was decided on the recommendation; the choices
are listed again under "Open choices". Change any of them with a new record.

## What is built

1. **Manual redelivery.** `POST /webhooks/{webhook}/deliveries/{delivery}/redeliver`
   (admin scope, `refuseAgents`, no `Idempotency-Key`: it carries no secret and
   a second call is `409`). A `dead` or `skipped` delivery goes back to
   `pending` with the SAME id (so `Launchpad-Delivery` is the same and a
   receiver can drop a duplicate), `attempts` 0, `skip_reason` NULL, due now,
   and `redelivered_at` set. The sender does the rest, so every send-time
   re-check of T90 #17 still runs: a team archived, a resource no longer ticked,
   a URL that does not open, a gone event or the hourly cap skips it again.
   Nothing is posted by the route itself, so no second HTTP path exists and the
   guarded client stays the only one. Answers: `404` for an unknown webhook,
   delivery or another org's (a delivery is looked up by org, webhook and id);
   `409 conflict` when the delivery is `pending`, `sending` or `sent`, or when
   the webhook is switched off (it would only be skipped again). The event is
   `webhook.updated` with action `redelivered`, the LAST statement of the
   transaction; ids only. A `sent` delivery cannot be sent again: a receiver that
   lost it can read the REST API (a replay of a delivered event is not in scope).
2. **The 24 hour expiry counts from the redelivery.** `ExpireOutboundDeliveries`
   uses `COALESCE(redelivered_at, created_at)`, so a row redelivered a week
   later is not expired at once. The 30 day prune still counts from `created_at`.
3. **Event types.** `outbound_webhooks.event_types text[]` narrows `resources`.
   Empty (the default) is every event of the ticked resources, as before.
   Otherwise only the listed types (`issue.created`, `issue.updated`, ...; the
   list is `notify.WebhookEventTypes`, the same 25 types as docs/features.md) are
   delivered. Rules: every type must be in that list, and its resource must be
   ticked (`400 validation_failed`, text `eventTypes: ...`); the list is stored in
   the canonical order, without duplicates; on a PATCH an absent `eventTypes`
   keeps the list, `[]` removes the narrowing, and a PATCH of `resources` that
   would drop the resource of a kept type is `400` (the caller must send the
   types too: dropping them silently would WIDEN the webhook). The dispatcher
   and the sender both check it (`webhookWantsType`); a row made before a change
   is skipped `not_selected` at send time. The view and `webhook.updated` carry
   the list (event type names are not names or text).
4. **Delivery log paging and filter.** `GET .../deliveries?limit=&state=&cursor=`.
   `state` is one of `pending`, `sending`, `sent`, `skipped`, `dead` (else
   `400`). Keyset paging on `(created_at, id)`, newest first. `cursor` is the
   base64url of `<created_at in microseconds>.<id>`: it holds no secret and the
   query is still filtered by org and webhook, so a forged cursor cannot reach
   another webhook's rows; a malformed one is `400`. The answer has
   `nextCursor` (null on the last page). The server reads `limit + 1` rows to know
   there is a next page. The page size stays 1 to 100, default 50.
5. **Auto-disable after 10 dead deliveries in a row** (`WebhookAutoDisableAfter`,
   a constant, no setting). `outbound_webhooks.consecutive_dead` counts `dead`
   deliveries since the last delivered one. It resets to 0 on a successful
   delivery and on a successful test ping (the receiver works). Only a
   delivery that DIES counts (a retry does not, a skip does not, a 429 that
   retries does not). The tenth switches `enabled` off and sets
   `auto_disabled_at`, in ONE transaction with the delivery's own failure record,
   and appends `webhook.updated` with action `auto_disabled` (actor NULL: the
   system; payload ids, `enabled: false`, resources and event types; admin
   scope) as the LAST statement. The waiting deliveries are NOT deleted (T90 #20
   deletes them on a manual off): the sender skips them `disabled`, so the admin
   can switch the webhook on and send them again from the log. The notice is
   the `webhook.updated` event (the web page refetches on it), the `autoDisabledAt`
   field of the view, and a plain sentence on the row. No mail, no inbox item, no
   chat post: a new channel would be a new place for the data to go, and the page
   is admin-only like the webhook (T90 #3). The log line holds the org id and
   webhook id only.
6. **Any set of `enabled` clears the mark.** A PATCH with `enabled` (true or
   false) sets `consecutive_dead` to 0 and `auto_disabled_at` to NULL. So an admin
   who switches the webhook on starts a new count. The raw API can also clear
   `auto_disabled_at` with `enabled: false` (the webhook stays off, the notice
   goes). Documented and accepted: only an org admin can do it, and the off state
   is unchanged.
   **Concurrency.** The count locks the webhook row first (`countDeadDelivery`),
   so racing counts run in turn and only the call that finds it enabled and
   switches it off emits `auto_disabled` (test `TestWebhook_ConcurrentDeadCountsSwitchOffOnce`).
   **Order.** A redelivered event keeps its `seq` and `createdAt` and can arrive
   after newer events; receivers dedupe on the delivery id and assume no order.
7. **Receiver guide in Go.** `docs/features.md` has a Go sample beside Node and
   Python. It was run against the known-answer vector of the doc (accepts the
   current and the previous secret, refuses a wrong secret and a clock one hour
   away).

## Not built (stop and report: needs a decision of the owner)

- **Org-level events and an org-wide webhook** (statuses, labels, products,
  teams). T90 #1 and #11 record that a webhook is the delegate of ONE team
  because the team is the access boundary of T20, and that org-level and admin
  events are never delivered. An org-wide webhook would see every team,
  including restricted ones, and the org-level kinds hold admin-only data. That
  contradicts T90 #1 and #11 and weakens T20, so it is not built. It needs a
  new record that decides who may create such a webhook and what it sees.
  Tracked as LAUN-400 (org-wide webhook, org-level events and cross-team events).
  Do not build it without that record.
- **Cross-team relation events.** T90 #12 delivers a relation between two teams
  to no webhook, because a webhook sees one team and the event names an issue of
  the other. Delivering it to the webhooks of either team would show the id of
  an issue the webhook cannot see. Not built, for the same reason.

## Open choices (builder's defaults, say if wrong)

- Redeliver a `dead` or `skipped` delivery only; same delivery id (#1).
- 10 consecutive dead deliveries, a fixed constant (#5).
- The notice is an event, a view field and a row sentence; no mail or inbox (#5).
- A manual off still deletes the waiting rows; the auto-disable keeps them (#5).
- A PATCH of `resources` that would orphan a kept event type is `400` (#3).
- A new route and two new columns on `outbound_webhooks`, one on the deliveries.

## Data (migration 0182)

`outbound_webhooks.event_types`, `consecutive_dead`, `auto_disabled_at` and
`outbound_webhook_deliveries.redelivered_at`. The number 0182 follows T90's 0181 (both renumbered from 0123 and 0077 when the
MR was brought up to date with develop). The down drops the four columns: a
narrowed webhook then delivers every event of its resources. The move registry
copies every column of `outbound_webhooks`, so the event types travel and a
moved webhook still comes in switched off; the auto-disable mark and the dead
count come across as they are, and the first change of the enabled switch clears
them.

## Web

Settings, Webhooks: the add and edit dialog has "Only some events (optional)"
(a checkbox per event type of the ticked resources; none ticked is all; unticking
a resource drops its events); the row names the narrowed events and, for an
auto-disabled webhook, says "Off after failures" with the date and what to do;
the delivery dialog has a state filter, "Load older deliveries", and a "Send
again" button on a dead or skipped row (greyed with a hint while the webhook is
off). A "What's new" entry.

## Drift guard (event types)

The list exists in four places: `notify.WebhookEventTypes`, the three `eventTypes`
enums in `openapi.yaml` (Webhook, WebhookCreated, WebhookCreate, WebhookPatch) and
`WEBHOOK_EVENT_TYPES` in `web/src/features/settings/webhooksText.ts`. Tests tie
them together: `TestWebhookEventTypesCoverEveryEventConstant` (every string
constant of `internal/events` that names a webhook resource is in the list, and
nothing else; it parses `events.go`), `TestOpenAPIWebhookEventTypesMatch` (the
enums equal the list) and a web test that reads `server/api/openapi.yaml` and
compares it to `WEBHOOK_EVENT_TYPES`. A new event type fails one of them until all
four agree.

## Tests

notify `TestWebhook_EventTypesNarrowDelivery`, `TestWebhook_AutoDisableAfterConsecutiveDead`
(9 dead then a sent resets; the tenth switches off with one event and only that
webhook; enabling clears), `TestWebhook_RedeliverDeadAndSkipped` (same delivery
id, not expired after 48 hours, a re-check still skips), `TestWebhook_DeliveryPagingAndFilter`
(rows with equal `created_at`, no row twice); api `TestWebhooks_RedeliverFilterAndPaging`,
`TestWebhooks_EventTypes`, the auth table and the cross-org table with the new
route; `TestOpenAPIWebhookSchemasMatchModels`; web `webhooks.test.tsx`.
