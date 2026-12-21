-- Revert KOS-NEXT-7 cursor indexes.
DROP INDEX IF EXISTS wf_history_task_cursor_idx;
DROP INDEX IF EXISTS task_comments_parent_idx;
DROP INDEX IF EXISTS task_comments_roots_cursor_idx;
