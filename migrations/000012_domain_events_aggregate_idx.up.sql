-- The board activity feed reads the events of a board's tasks (KOS-IMP-35).
-- Without this index it scans every event of the tenant on each request.
CREATE INDEX IF NOT EXISTS domain_events_aggregate_idx
    ON domain_events(tenant_id, aggregate_id, occurred_at DESC);
