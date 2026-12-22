-- Board reads fetch one board's live cards newest first
-- (BoardService.Snapshot -> TaskRepo.List: tenant_id + board_id, plus
-- workspace_id for a snapshot, ORDER BY number DESC, LIMIT 1000). Optional
-- state filters are passed as state_key = ANY($n) (buildTaskWhere), so an index
-- that puts state_key before number cannot supply the requested order:
-- Postgres has to sort the matching rows. tasks_board_idx
-- (tenant_id, board_id, archived_at) has the same problem, and the workspace
-- unique index can walk many workspace cards before finding the board's.
--
-- This partial composite index orders by card number within a board and is
-- restricted to live cards, which is exactly the ordered page the board read
-- asks for. State (and other) filters are applied to the rows in number order,
-- so they no longer force a sort. When workspace_id is present, the planner
-- may instead walk the workspace unique index backward; that also yields
-- number order with no Sort. The partial predicate only covers non-archived
-- rows: the include_cancelled snapshot path can still return cancelled
-- archived cards, and it does not use this index for them.
-- IF NOT EXISTS keeps the migration idempotent on databases that already have
-- the index.
CREATE INDEX IF NOT EXISTS tasks_board_column_idx
    ON tasks (tenant_id, board_id, number DESC)
    WHERE archived_at IS NULL;
