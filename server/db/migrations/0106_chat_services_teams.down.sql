-- LAUN-317: reverses 0106. The old CHECK has no 'teams', so a Teams service or
-- personal webhook becomes a 'custom' one (same sealed URL and host; it then
-- posts the custom body, which Teams refuses, so re-create it after the up).
-- Nothing else is lost.
UPDATE chat_services SET kind = 'custom' WHERE kind = 'teams';
ALTER TABLE chat_services DROP CONSTRAINT chat_services_kind_check;
ALTER TABLE chat_services ADD CONSTRAINT chat_services_kind_check
    CHECK (kind IN ('slack', 'discord', 'fluxer', 'custom'));
UPDATE personal_webhooks SET kind = 'custom' WHERE kind = 'teams';
ALTER TABLE personal_webhooks DROP CONSTRAINT personal_webhooks_kind_check;
ALTER TABLE personal_webhooks ADD CONSTRAINT personal_webhooks_kind_check
    CHECK (kind IN ('slack', 'discord', 'fluxer', 'custom'));
