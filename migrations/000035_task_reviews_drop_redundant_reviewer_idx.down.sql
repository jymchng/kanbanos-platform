CREATE INDEX IF NOT EXISTS task_reviews_reviewer_idx
    ON task_reviews (tenant_id, reviewer_id, status);
