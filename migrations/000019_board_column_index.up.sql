-- Board columns read a board's cards for its workflow states and render them
-- newest first (TaskRepo.List: board_id + state_key filter, ORDER BY number
-- DESC; TaskRepo.CountByStates uses the same shape for WIP counts). The only
-- board index, tasks_board_idx on (tenant_id, board_id, archived_at), cannot
-- order by number, so Postgres sorts every column page once a board is large.
--
-- This partial composite index matches that access path: equality on
-- tenant/board/state, ordering on number DESC, restricted to live cards.
-- Archived cards never appear in a board column, and the partial predicate
-- keeps the index small while also making per-column counts index-only scans.
-- IF NOT EXISTS keeps the migration idempotent on databases that already have
-- the index.
CREATE INDEX IF NOT EXISTS tasks_board_column_idx
    ON tasks (tenant_id, board_id, state_key, number DESC)
    WHERE archived_at IS NULL;
