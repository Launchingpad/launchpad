-- LAUN-307: reverses 0174. The column is dropped with its data (the choice is
-- lost; every team measures in issues again).
ALTER TABLE teams DROP COLUMN cycle_measure;
