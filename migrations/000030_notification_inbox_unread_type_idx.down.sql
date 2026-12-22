-- This migration owns notifications_recipient_unread_type_idx. The plain
-- unread index from 000003_agent_comms is left in place.
DROP INDEX IF EXISTS notifications_recipient_unread_type_idx;
