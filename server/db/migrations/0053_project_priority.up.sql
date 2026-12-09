-- LAUN-275 (decisions-T59-project-priority.md): an optional priority on a
-- project, on the issue scale (1 urgent, 2 high, 3 medium, 4 low). NULL means
-- none. Existing projects stay NULL.
ALTER TABLE projects
    ADD COLUMN priority smallint
    CONSTRAINT projects_priority_check CHECK (priority IS NULL OR priority BETWEEN 1 AND 4);
