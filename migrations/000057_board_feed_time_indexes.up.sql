-- Card #398. The board's activity feed knows the time below which nothing is on
-- its page, but could only look comments and transitions up by card: three index
-- lookups for each card the board ever had. With these indexes it reads the
-- tenant's rows from that time on, which does not grow with the board.
--
-- Each build holds a SHARE lock on its table: reads continue, writes wait until
-- the migration commits. To avoid the pause on a large table, create the
-- indexes CONCURRENTLY under these names before migrating; IF NOT EXISTS then
-- skips the build.
CREATE INDEX IF NOT EXISTS task_comments_created_idx ON task_comments (tenant_id, created_at DESC);
CREATE INDEX IF NOT EXISTS task_comments_resolved_idx ON task_comments (tenant_id, resolved_at DESC) WHERE resolved_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS wf_history_time_idx ON workflow_transition_history (tenant_id, at DESC);
