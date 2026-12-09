-- LAUN-312: reverses 0181. The org's outbound webhooks, their delivery log and
-- the dispatcher cursors are lost; an older image has no such feature.
DROP TABLE webhook_cursors;
DROP TABLE outbound_webhook_deliveries;
DROP TABLE outbound_webhooks;
