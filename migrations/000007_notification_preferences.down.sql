-- Revert KOS-NEXT-6 notification preferences and mutes.
BEGIN;

DROP INDEX IF EXISTS notification_mutes_owner_idx;
DROP TABLE IF EXISTS notification_mutes;
DROP TABLE IF EXISTS notification_preferences;

COMMIT;
