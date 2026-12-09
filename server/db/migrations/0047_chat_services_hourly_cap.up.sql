-- 0047_chat_services_hourly_cap: LAUN-210 (decisions-T50-chat-hourly-cap.md).
-- A chat service gets its own hourly cap: the most posts it sends in a rolling
-- hour. NULL means no cap. The column default is 60, the value of the fixed cap
-- the sender used before, so every existing service keeps 60 and a new service
-- starts with 60. An admin can raise it (up to 10000) or clear it.
ALTER TABLE chat_services
    ADD COLUMN hourly_cap integer DEFAULT 60
    CONSTRAINT chat_services_hourly_cap_check CHECK (hourly_cap IS NULL OR hourly_cap BETWEEN 1 AND 10000);
