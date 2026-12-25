-- The index is owned by this migration. Without it text search still returns
-- the same cards, but reads every card of the workspace again.
DROP INDEX IF EXISTS tasks_description_trgm;
