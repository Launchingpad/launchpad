-- Drops the column; the priority of every project is lost (the up adds it empty).
ALTER TABLE projects DROP COLUMN priority;
