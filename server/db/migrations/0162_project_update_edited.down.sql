-- Drops the edit marks; the edited text and health stay as they are.
ALTER TABLE project_updates DROP COLUMN edited_health_changed, DROP COLUMN edited_at;
