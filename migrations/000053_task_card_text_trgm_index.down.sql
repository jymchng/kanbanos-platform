-- The board search of servers from this version on calls card_tags_text: go
-- back to an older server first.
DROP INDEX IF EXISTS tasks_card_text_trgm;
DROP FUNCTION IF EXISTS card_tags_text(jsonb);
