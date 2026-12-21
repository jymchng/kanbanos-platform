-- KOS-NEXT-6: notification preferences, mutes/snoozes and grouped inbox.
--
-- notification_preferences is per identity, notification type and channel.
-- A missing row means the default (deliver); an explicit row with
-- enabled=false suppresses that type on that channel.
--
-- notification_mutes suppresses notifications for one resource (task or
-- thread). A NULL "until" is an indefinite mute; a timestamp is a snooze
-- that expires on its own. Rows are unique per owner and resource so a mute
-- can be replaced and undone by resource.
BEGIN;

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

-- Muting is resolved per recipient and resource on every dispatch.
CREATE INDEX IF NOT EXISTS notification_mutes_owner_idx
    ON notification_mutes (tenant_id, owner_id, resource_type, resource_id);

COMMIT;
