DROP TABLE IF EXISTS agent_presence_events;
DROP TABLE IF EXISTS agent_presence;

DROP INDEX IF EXISTS task_comments_unresolved_idx;
DROP INDEX IF EXISTS task_comments_parent_idx;
ALTER TABLE task_comments
    DROP COLUMN IF EXISTS resolution_note,
    DROP COLUMN IF EXISTS resolved_by,
    DROP COLUMN IF EXISTS resolved_at;
