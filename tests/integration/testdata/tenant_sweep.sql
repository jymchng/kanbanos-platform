-- Fills every table with one row of the tenant :owner. Every id, reference and
-- text column that has no fixed vocabulary holds the same value, :owner, so a
-- repository method called with that value finds a row whatever it looks for.
DO $$
DECLARE
    owner   TEXT := ':owner';
    pending TEXT[];
    failed  TEXT[];
    reason  TEXT;
    target  TEXT;
    stmt    TEXT;
BEGIN
    INSERT INTO tenants (id, name, slug) VALUES (owner::uuid, owner, owner);
    SELECT array_agg(relname::text ORDER BY relname) INTO pending
    FROM pg_class WHERE relnamespace = 'public'::regnamespace AND relkind = 'r'
      AND relname NOT IN ('tenants', 'schema_migrations');
    WHILE cardinality(pending) > 0 LOOP
        failed := '{}';
        FOREACH target IN ARRAY pending LOOP
            SELECT format('INSERT INTO %I (%s) VALUES (%s)', target,
                          string_agg(quote_ident(name), ', '), string_agg(val, ', '))
            INTO stmt
            FROM (
                SELECT c.column_name AS name, CASE
                    WHEN f.val IS NOT NULL THEN f.val
                    -- A row is not its own parent, and is not archived or closed.
                    WHEN c.column_name IN ('parent_id', 'duplicate_of_task_id', 'origin_run_id', 'parent_execution_id', 'resolution') THEN 'NULL'
                    WHEN c.column_name = 'status' THEN '''active'''
                    WHEN c.column_name = 'actor_type' THEN '''human'''
                    WHEN c.data_type = 'ARRAY' THEN format('ARRAY[%L]', owner)
                    WHEN c.data_type IN ('uuid', 'text') THEN quote_literal(owner)
                    WHEN c.is_nullable = 'YES' OR c.column_default IS NOT NULL THEN NULL
                    WHEN c.data_type IN ('integer', 'bigint', 'double precision') THEN '1'
                    WHEN c.data_type IN ('json', 'jsonb') THEN '''{}'''
                    WHEN c.data_type = 'date' THEN 'current_date'
                    ELSE 'now() + interval ''1 hour''' END AS val
                FROM information_schema.columns c
                LEFT JOIN (VALUES
                    ('agent_delegations', 'status', '''pending'''),
                    ('agent_endpoints', 'kind', '''uds'''),
                    ('agent_event_subscriptions', 'delivery_type', '''uds'''),
                    ('agent_event_subscriptions', 'cursor', '0'),
                    ('agent_event_subscriptions', 'delivery_generation', '1'),
                    ('agent_event_subscriptions', 'delivery_lease_until', 'now() + interval ''1 hour'''),
                    ('agent_event_deliveries', 'event_seq', '2'),
                    ('agent_message_deliveries', 'seq', '2'),
                    ('agent_presence', 'last_seen_at', 'now() + interval ''1 hour'''),
                    ('agent_executions', 'status', '''running'''),
                    ('agent_filed_cards', 'kind', '''follow_up'''),
                    ('agent_messages', 'kind', '''event'''),
                    ('agent_profiles', 'max_concurrent_tasks', '5'),
                    ('agent_profiles', 'capabilities', '''["fixture"]'''),
                    ('automation_alert_deliveries', 'status', '''dead_letter'''),
                    ('automation_alert_state', 'status', '''open'''),
                    ('automation_alert_state', 'pending_alerts', '1'),
                    -- A retry still running, which FailAbandonedRuns ends.
                    ('automation_runs', 'status', '''running'''),
                    ('automation_runs', 'origin_run_id', quote_literal(owner)),
                    -- A column that no argument names.
                    ('automation_wip_over', 'column_key', '''stored'''),
                    ('board_views', 'sharing', '''private'''),
                    ('card_completions', 'completed_at', 'now()'),
                    ('card_state_changes', 'changed_at', 'now()'),
                    ('configuration_versions', 'status', '''draft'''),
                    ('cycles', 'starts_at', 'now()'),
                    ('domain_events', 'published_at', 'now()'),
                    ('domain_events', 'occurred_at', 'now()'),
                    ('domain_events', 'aggregate_type', '''task'''),
                    ('domain_events', 'type', '''task.created'''),
                    ('email_deliveries', 'status', '''delivered'''),
                    ('event_step_failures', 'status', '''given_up'''),
                    ('event_step_failures', 'event_seq', format('(SELECT max(seq) FROM domain_events WHERE tenant_id=%L)', owner)),
                    ('hierarchy_nodes', 'path', quote_literal('root/' || owner)),
                    ('identities', 'type', '''agent'''),
                    ('notifications', 'channel', '''in_app'''),
                    ('notifications', 'created_at', 'now() + interval ''1 hour'''),
                    ('roles', 'permissions', '''["view"]'''),
                    ('task_reactions', 'target_type', '''task'''),
                    ('task_reviews', 'status', '''pending'''),
                    ('tasks', 'triage_state', '''accepted'''),
                    ('tasks', 'assignee_ids', quote_literal(jsonb_build_array(owner))),
                    ('webhook_deliveries', 'status', '''delivered'''),
                    ('workflow_definitions', 'document', quote_literal(format('{"states":[{"key":"%s","is_terminal":true}]}', owner))),
                    ('workspace_sequences', 'next_number', '10')
                ) AS f(tbl, col, val) ON f.tbl = c.table_name AND f.col = c.column_name
                WHERE c.table_schema = 'public' AND c.table_name = target
            ) columns WHERE val IS NOT NULL;
            BEGIN
                EXECUTE stmt;
            EXCEPTION WHEN foreign_key_violation THEN
                failed := failed || target; -- its parent comes later in the list
                reason := SQLERRM;
            WHEN OTHERS THEN
                RAISE EXCEPTION '%: % in %', target, SQLERRM, stmt;
            END;
        END LOOP;
        IF cardinality(failed) = cardinality(pending) THEN
            RAISE EXCEPTION 'cannot fill %: %', failed, reason;
        END IF;
        pending := failed;
    END LOOP;
    -- Children of the rows above, and a published version next to the draft.
    INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, path, created_by)
    VALUES (gen_random_uuid(), owner::uuid, owner::uuid, owner::uuid, owner, owner::uuid, 'child', owner || '/child', owner);
    INSERT INTO tasks (id, tenant_id, workspace_id, number, type_key, title, workflow_key, workflow_version, state_key, creator_id, parent_id, due_date)
    VALUES (':unassigned', owner::uuid, owner::uuid, 2, owner, 'child', owner, 1, 'open', owner, owner::uuid, now());
    -- An agent without presence.
    INSERT INTO agent_profiles (id, tenant_id) VALUES (':absent', owner::uuid);
    INSERT INTO configuration_versions (id, definition_id, tenant_id, version, status, document, created_by)
    VALUES (gen_random_uuid(), owner::uuid, owner::uuid, 2, 'published', '{}', owner);
END $$;
