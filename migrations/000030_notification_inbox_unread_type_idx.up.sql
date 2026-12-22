-- The plain unread inbox already has notifications_recipient_unread_idx
-- (tenant_id, recipient_id, created_at DESC) WHERE read = FALSE from
-- 000003_agent_comms. Type-filtered unread views (assigned, review requested)
-- add an equality on type, so keep type in the key ahead of created_at: the
-- ordered page then comes straight from the index and read rows stay out of
-- it. The ANY-type mention filter still uses the plain unread index.
CREATE INDEX IF NOT EXISTS notifications_recipient_unread_type_idx
    ON notifications (tenant_id, recipient_id, type, created_at DESC)
    WHERE read = FALSE;
