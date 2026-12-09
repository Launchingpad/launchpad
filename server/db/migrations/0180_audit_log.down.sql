-- LAUN-321: reverses 0180. The audit log and its retention settings are
-- dropped with their data (the old schema has nowhere to keep them).
DROP INDEX events_audit_idx;
DROP TABLE audit_settings;
DROP TRIGGER audit_log_no_truncate ON audit_log;
DROP TRIGGER audit_log_no_change ON audit_log;
DROP TABLE audit_log;
DROP FUNCTION audit_log_guard();
