-- Review workflow and agent handoff notes (KOS-IMP-04, KOS-IMP-05).
--
-- task_reviews holds one row per (task, reviewer): a reviewer is asked to
-- review, then records an approve / request_changes verdict with a summary.
-- The unique key keeps the aggregate verdict counts unambiguous and lets a
-- new review round re-open the same row.
--
-- task_handoffs holds structured baton-pass notes between roles/identities,
-- written manually or automatically when an agent delegates a task.

BEGIN;

CREATE TABLE IF NOT EXISTS task_reviews (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    task_id       UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    requested_by  TEXT NOT NULL DEFAULT '',
    reviewer_id   TEXT NOT NULL,
    reviewer_type TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'pending', -- pending | approved | changes_requested | dismissed
    verdict       TEXT NOT NULL DEFAULT '',        -- approve | request_changes
    summary       TEXT NOT NULL DEFAULT '',
    note          TEXT NOT NULL DEFAULT '',
    requested_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    decided_at    TIMESTAMPTZ,
    UNIQUE (task_id, reviewer_id)
);
CREATE INDEX IF NOT EXISTS task_reviews_task_idx ON task_reviews(task_id, requested_at DESC);
CREATE INDEX IF NOT EXISTS task_reviews_reviewer_idx ON task_reviews(tenant_id, reviewer_id, status);
CREATE INDEX IF NOT EXISTS task_reviews_status_idx ON task_reviews(tenant_id, task_id, status);

CREATE TABLE IF NOT EXISTS task_handoffs (
    id               UUID PRIMARY KEY,
    tenant_id        UUID NOT NULL,
    task_id          UUID NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    from_identity_id TEXT NOT NULL DEFAULT '',
    from_role        TEXT NOT NULL DEFAULT '',
    to_identity_id   TEXT NOT NULL DEFAULT '',
    to_role          TEXT NOT NULL DEFAULT '',
    summary          TEXT NOT NULL,
    decisions        JSONB NOT NULL DEFAULT '[]'::jsonb,
    artifact_links   JSONB NOT NULL DEFAULT '[]'::jsonb,
    open_questions   JSONB NOT NULL DEFAULT '[]'::jsonb,
    task_state       TEXT NOT NULL DEFAULT '',
    source           TEXT NOT NULL DEFAULT 'manual', -- manual | delegation
    created_by       TEXT NOT NULL DEFAULT '',
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS task_handoffs_task_idx ON task_handoffs(task_id, created_at DESC);
CREATE INDEX IF NOT EXISTS task_handoffs_to_idx ON task_handoffs(tenant_id, to_identity_id, created_at DESC);

COMMIT;
