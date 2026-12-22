-- Task list pages are ordered by (number DESC, id DESC). Offset pages sorted
-- every matching task before discarding the offset; a keyset page with this
-- index is a bounded range scan that stops after one page.
CREATE INDEX IF NOT EXISTS tasks_tenant_number_idx
    ON tasks(tenant_id, number DESC, id DESC);
