-- The index is owned by this migration (it is not part of the init schema),
-- so reverting removes it. Board column reads fall back to tasks_board_idx
-- plus a sort.
DROP INDEX IF EXISTS tasks_board_column_idx;
