-- The index is owned by this migration (it is not part of the init schema),
-- so reverting removes it. Ordered board reads fall back to tasks_board_idx or
-- the workspace unique index plus a sort.
DROP INDEX IF EXISTS tasks_board_column_idx;
