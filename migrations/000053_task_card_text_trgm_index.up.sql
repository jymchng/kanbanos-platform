-- Card #365. The board's text filter matches the text a card shows: title,
-- number, type, priority, state, "cancelled" and tags, joined by spaces, so a
-- search may span two of them. The trigram indexes on title and description
-- cannot answer that, so each search read every card of the workspace.
--
-- cardTextExpr in internal/infrastructure/postgres/task_repo.go repeats the
-- indexed expression. PostgreSQL uses the index only while both are the same:
-- change them together, in a new migration.
--
-- The build holds a SHARE lock on tasks: reads continue, writes wait until the
-- migration commits. For 50,000 cards that took about 0.7 s, and
-- 4 s on an overloaded machine. To avoid the pause on a large table, create the
-- function and then the index CONCURRENTLY under this name before migrating; IF
-- NOT EXISTS then skips the build. See docs/development/database.md, also for
-- the cost of each write.

-- An index expression cannot hold a subquery, so the tags need a function.
CREATE OR REPLACE FUNCTION card_tags_text(tags jsonb) RETURNS text
LANGUAGE sql IMMUTABLE STRICT PARALLEL SAFE AS $$
    SELECT string_agg(tag, ' ' ORDER BY n) FROM jsonb_array_elements_text(tags) WITH ORDINALITY AS t(tag, n)
$$;

CREATE INDEX IF NOT EXISTS tasks_card_text_trgm ON tasks USING GIN ((
    title || ' ' || number::text || ' ' || type_key
    || CASE WHEN priority = '' THEN '' ELSE ' ' || priority END
    || ' ' || state_key
    || CASE WHEN cancelled_at IS NOT NULL THEN ' cancelled' ELSE '' END
    || CASE WHEN tags <> '[]'::jsonb THEN ' ' || card_tags_text(tags) ELSE '' END
) gin_trgm_ops);
