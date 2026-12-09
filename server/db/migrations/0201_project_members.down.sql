-- The members are lost (the table goes). A follow made by a membership stays as
-- an ordinary follow: only the marker column goes.
ALTER TABLE project_follows DROP COLUMN from_membership;
DROP TABLE project_members;
