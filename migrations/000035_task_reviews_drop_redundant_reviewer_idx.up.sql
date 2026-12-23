-- task_reviews_reviewer_requested_idx has the same prefix plus requested_at,
-- so the old (tenant_id, reviewer_id, status) index is fully redundant and
-- only adds write amplification.
DROP INDEX IF EXISTS task_reviews_reviewer_idx;
