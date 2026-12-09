-- LAUN-210: reverses 0047. The per-service caps are dropped; the sender goes
-- back to its fixed 60 per hour only in the previous release's code.
ALTER TABLE chat_services DROP COLUMN hourly_cap;
