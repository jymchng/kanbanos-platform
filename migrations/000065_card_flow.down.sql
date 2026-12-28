DROP TRIGGER IF EXISTS domain_events_card_flow ON domain_events;
DROP FUNCTION IF EXISTS track_card_flow();
DROP FUNCTION IF EXISTS refresh_card_flow(UUID[]);
DROP TABLE IF EXISTS card_completions;
DROP TABLE IF EXISTS card_state_changes;
