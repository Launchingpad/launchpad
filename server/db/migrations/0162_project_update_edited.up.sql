-- 0162_project_update_edited: LAUN-280 (decisions-T71). A project update can be
-- edited by its author; edited_at is the time of the last edit (null: never),
-- edited_health_changed says an edit ever changed the health word.
ALTER TABLE project_updates
    ADD COLUMN edited_at timestamptz,
    ADD COLUMN edited_health_changed boolean NOT NULL DEFAULT false;
