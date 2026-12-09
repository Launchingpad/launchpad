-- LAUN-317: chat service kind 'teams' (Microsoft Teams, Adaptive Card body). A
-- member's personal webhook may be a Teams one too (decisions-T63 #5).
ALTER TABLE chat_services DROP CONSTRAINT chat_services_kind_check;
ALTER TABLE chat_services ADD CONSTRAINT chat_services_kind_check
    CHECK (kind IN ('slack', 'discord', 'fluxer', 'teams', 'custom'));
ALTER TABLE personal_webhooks DROP CONSTRAINT personal_webhooks_kind_check;
ALTER TABLE personal_webhooks ADD CONSTRAINT personal_webhooks_kind_check
    CHECK (kind IN ('slack', 'discord', 'fluxer', 'teams', 'custom'));
