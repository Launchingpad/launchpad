-- LAUN-374: reverses 0182. The per-event-type choice, the dead-delivery count,
-- the auto-disable mark and the redelivery time are lost; a webhook that was
-- narrowed to event types then delivers every event of its resources.
ALTER TABLE outbound_webhook_deliveries DROP COLUMN redelivered_at;
ALTER TABLE outbound_webhooks
    DROP CONSTRAINT outbound_webhooks_dead_check,
    DROP CONSTRAINT outbound_webhooks_event_types_check,
    DROP COLUMN auto_disabled_at,
    DROP COLUMN consecutive_dead,
    DROP COLUMN event_types;
