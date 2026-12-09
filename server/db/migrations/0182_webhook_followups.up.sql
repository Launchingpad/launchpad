-- 0182_webhook_followups: LAUN-374 (decisions-T124-webhook-followups.md).
-- Per-event-type choice, auto-disable after consecutive dead deliveries, and
-- manual redelivery. Number assigned by the planner; the follow-up of 0181.

-- event_types narrows resources: empty means every event of the ticked
-- resources, otherwise only these exact event types (a subset of them).
ALTER TABLE outbound_webhooks
    ADD COLUMN event_types       text[]      NOT NULL DEFAULT '{}'::text[],
    -- Dead deliveries in a row since the last delivered one. Counts only.
    ADD COLUMN consecutive_dead  integer     NOT NULL DEFAULT 0,
    -- Set when the sender switched the webhook off after too many dead
    -- deliveries; cleared by any later change of the enabled switch.
    ADD COLUMN auto_disabled_at  timestamptz,
    ADD CONSTRAINT outbound_webhooks_event_types_check CHECK (cardinality(event_types) <= 64),
    ADD CONSTRAINT outbound_webhooks_dead_check CHECK (consecutive_dead >= 0);

-- A redelivered row waits again from this time (the 24 hour expiry counts
-- from it), the log shows it.
ALTER TABLE outbound_webhook_deliveries ADD COLUMN redelivered_at timestamptz;
