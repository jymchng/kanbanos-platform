-- Parts of an event that the worker could not handle (card #489): one row for
-- each part that failed, such as one automation rule or one recipient. The
-- worker tries it again until it succeeds, which deletes the row, or until it
-- has given up. The rest of the event is done and not repeated.
CREATE TABLE IF NOT EXISTS event_step_failures (
    id              UUID PRIMARY KEY,
    tenant_id       UUID NOT NULL,
    event_seq       BIGINT NOT NULL REFERENCES domain_events(seq) ON DELETE CASCADE,
    event_type      TEXT NOT NULL,
    step            TEXT NOT NULL,            -- automation | notification | webhook | agent_events
    part            TEXT NOT NULL DEFAULT '', -- rule or recipient; empty for the whole step
    status          TEXT NOT NULL DEFAULT 'retrying', -- retrying | given_up
    attempts        INTEGER NOT NULL DEFAULT 1,
    next_attempt_at TIMESTAMPTZ NOT NULL,
    last_error      TEXT NOT NULL DEFAULT '', -- shown to administrators, without values
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (event_seq, step, part)
);
CREATE INDEX IF NOT EXISTS event_step_failures_due_idx
    ON event_step_failures (next_attempt_at) WHERE status = 'retrying';
CREATE INDEX IF NOT EXISTS event_step_failures_tenant_idx ON event_step_failures (tenant_id);
