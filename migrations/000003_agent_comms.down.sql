-- Revert the agent communication indexes from 000003.
BEGIN;

DROP INDEX IF EXISTS notifications_recipient_unread_idx;
DROP INDEX IF EXISTS notifications_recipient_type_idx;
DROP INDEX IF EXISTS task_comments_mentions_gin;

COMMIT;
