-- On 2026-12-22 two migrations had the number 7. A database that was migrated
-- that day applied only 000007_thread_timeline_cursor, and since the numbers were
-- made unique its number 7 counts as done, so 000007_notification_preferences
-- never ran. Without these tables no notification can be delivered.
-- Everywhere else this changes nothing. Keep it equal to 000007.
CREATE TABLE IF NOT EXISTS notification_preferences (
    tenant_id  UUID NOT NULL,
    owner_id   UUID NOT NULL,
    event_type TEXT NOT NULL,
    channel    TEXT NOT NULL,
    enabled    BOOLEAN NOT NULL DEFAULT TRUE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, owner_id, event_type, channel)
);

CREATE TABLE IF NOT EXISTS notification_mutes (
    id            UUID PRIMARY KEY,
    tenant_id     UUID NOT NULL,
    owner_id      UUID NOT NULL,
    resource_type TEXT NOT NULL,
    resource_id   TEXT NOT NULL,
    until         TIMESTAMPTZ,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, owner_id, resource_type, resource_id)
);

CREATE INDEX IF NOT EXISTS notification_mutes_owner_idx
    ON notification_mutes (tenant_id, owner_id, resource_type, resource_id);
