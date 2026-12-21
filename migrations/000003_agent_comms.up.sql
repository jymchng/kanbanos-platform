-- Agent communication (KOS-IMP-02 mention lookup, KOS-IMP-03 inbox).
-- Index-only migration: the columns already exist in 000001.
BEGIN;

-- Resolve @mentions stored as JSONB arrays on comments.
CREATE INDEX IF NOT EXISTS task_comments_mentions_gin
    ON task_comments USING GIN (mentions jsonb_path_ops);

-- Inbox filters by recipient + notification type, newest first.
CREATE INDEX IF NOT EXISTS notifications_recipient_type_idx
    ON notifications (tenant_id, recipient_id, type, created_at DESC);

-- Unread badge counts scan only unread rows.
CREATE INDEX IF NOT EXISTS notifications_recipient_unread_idx
    ON notifications (tenant_id, recipient_id, created_at DESC)
    WHERE read = FALSE;

COMMIT;
