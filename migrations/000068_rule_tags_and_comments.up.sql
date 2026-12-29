-- Tags and comments of automation rules (card #491).
--
-- A card's tags are in tasks.tags, which the board, filters, search and rules
-- read. Rules and POST /tags/bind wrote them to tag_bindings instead, where
-- nobody saw them. Move them over. The version goes up with it: a page that was
-- opened before saves all tags of a card at once and would drop the new ones.
UPDATE tasks t
SET tags = CASE jsonb_typeof(t.tags) WHEN 'array' THEN t.tags ELSE '[]'::jsonb END || b.keys,
    version = t.version + 1
FROM (
    SELECT b.tenant_id, b.target_id, jsonb_agg(b.tag_key ORDER BY b.created_at, b.tag_key) AS keys
    FROM tag_bindings b
    JOIN tasks c ON c.id = b.target_id AND c.tenant_id = b.tenant_id
    WHERE b.target_type = 'task' AND NOT c.tags ? b.tag_key
    GROUP BY b.tenant_id, b.target_id
) b
WHERE t.id = b.target_id AND t.tenant_id = b.tenant_id;

-- A binding whose tag is not on a card, because the card is gone, stays.
DELETE FROM tag_bindings b
USING tasks t
WHERE b.target_type = 'task' AND t.id = b.target_id AND t.tenant_id = b.tenant_id AND t.tags ? b.tag_key;

-- A rule's comment began with "[automation:<rule key>:<run>:<action>] ", which
-- told it from others and which people saw. Only the executor writes as "system"
-- in exactly this form. Find them before the columns are added: until then
-- comments can be read. A key has no "]", so the first "] " ends the marker; a
-- pattern that takes the parts out as well is many times slower. Run "unknown" is not unique, so a
-- repeated one gets a number. On a second run, the comments that are done stay.
LOCK TABLE task_comments IN SHARE MODE;
CREATE TEMP TABLE rule_comments ON COMMIT DROP AS
SELECT id, tenant_id, marker, action, substr(marker, 13, length(marker) - 15 - length(action)) AS key,
       row_number() OVER (PARTITION BY task_id, marker ORDER BY created_at, id) AS n
FROM (
    SELECT id, tenant_id, task_id, created_at, left(body, strpos(body, '] ') + 1) AS marker
    FROM task_comments c
    WHERE author_id = 'system' AND author_type = 'system' AND body LIKE '[automation:%'
      AND to_jsonb(c)->>'automation_key' IS NULL
    OFFSET 0
) c, LATERAL (SELECT split_part(marker, ':', -2) || ':' || rtrim(split_part(marker, ':', -1), '] ') AS action) a
WHERE marker ~ '^\[automation:[^\n]+:(?:[0-9a-f-]{36}|unknown):[0-9]+\] $';
ANALYZE rule_comments;

-- These columns replace the marker; they are NULL for all other comments. The
-- unique index keeps an action that runs again from commenting twice.
ALTER TABLE task_comments
    ADD COLUMN IF NOT EXISTS automation_key    TEXT,
    ADD COLUMN IF NOT EXISTS automation_name   TEXT,
    ADD COLUMN IF NOT EXISTS automation_action TEXT;

UPDATE task_comments c
SET automation_key = m.key,
    automation_name = COALESCE((SELECT d.name FROM automation_definitions d WHERE d.tenant_id = m.tenant_id AND d.key = m.key LIMIT 1), 'Automation'),
    automation_action = m.action || CASE WHEN m.n > 1 THEN '#' || m.n ELSE '' END,
    body = substr(c.body, length(m.marker) + 1)
FROM rule_comments m
WHERE c.id = m.id;

CREATE UNIQUE INDEX IF NOT EXISTS task_comments_automation_idx
    ON task_comments (task_id, automation_key, automation_action) WHERE automation_key IS NOT NULL;
