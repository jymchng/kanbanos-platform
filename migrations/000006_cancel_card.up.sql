-- KOS-IMP-14: first-class card cancellation with a persisted reason.
-- Cancellation metadata lives on the task row so a cancelled card keeps its
-- reason, actor and timestamp even when it is also archived (the fallback for
-- workflows without a terminal "cancelled" state).
BEGIN;

ALTER TABLE tasks ADD COLUMN IF NOT EXISTS cancelled_at TIMESTAMPTZ;
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS cancelled_by TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS cancel_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE tasks ADD COLUMN IF NOT EXISTS cancelled_from_state TEXT NOT NULL DEFAULT '';

-- Cancelled cards are looked up and filtered per tenant.
CREATE INDEX IF NOT EXISTS tasks_cancelled_idx
    ON tasks(tenant_id, cancelled_at DESC)
    WHERE cancelled_at IS NOT NULL;

COMMIT;
