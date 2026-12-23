-- KOS-NEXT-7: keyset pagination for the drawer's thread and timeline.
-- The cursor walks top-level comments by (created_at, id), so a partial index
-- on roots keeps the first page cheap regardless of how many replies exist.
CREATE INDEX IF NOT EXISTS task_comments_roots_cursor_idx
    ON task_comments(tenant_id, task_id, created_at, id)
    WHERE parent_id IS NULL;

-- Reply subtrees are walked from their root; the FK has no implicit index.
CREATE INDEX IF NOT EXISTS task_comments_parent_idx
    ON task_comments(parent_id)
    WHERE parent_id IS NOT NULL;

-- Transition history pages newest-first with (at, id) as the keyset.
CREATE INDEX IF NOT EXISTS wf_history_task_cursor_idx
    ON workflow_transition_history(tenant_id, task_id, at DESC, id DESC);
