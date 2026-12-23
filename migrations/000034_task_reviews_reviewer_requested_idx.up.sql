-- The review queue filters on (tenant_id, reviewer_id, status) and orders by
-- requested_at. The existing reviewer index stops at status, so Postgres has
-- to sort every match; extending it with requested_at lets the same index
-- serve the filter and the order.
CREATE INDEX IF NOT EXISTS task_reviews_reviewer_requested_idx
    ON task_reviews (tenant_id, reviewer_id, status, requested_at);
