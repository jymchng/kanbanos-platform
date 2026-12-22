-- Task title search filters with `title ILIKE '%q%'` (TaskRepo.buildTaskWhere),
-- a leading-wildcard match no btree index can serve. pg_trgm's GIN index turns
-- it into a bitmap index scan instead of a sequential scan as tenants grow.
-- 000001 creates both for fresh databases; re-asserting them here repairs
-- databases that were migrated before the index existed, since an already
-- applied version is never re-run.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE INDEX IF NOT EXISTS tasks_title_trgm ON tasks USING GIN (title gin_trgm_ops);
