-- Remove the demo placeholder tasks seeded by 000002_seed_demo.
--
-- New deployments should start with an empty board: the demo tenants,
-- boards, workflows, identity and configuration remain, but the sample
-- cards (and their comments, attachments and history) are deleted. Existing
-- deployments get the same cleanup when they apply this migration.

CREATE TEMP TABLE placeholder_task_ids (id UUID PRIMARY KEY) ON COMMIT DROP;
INSERT INTO placeholder_task_ids (id) VALUES
    ('d1000000-0000-4000-8000-000000000001'),
    ('d1000000-0000-4000-8000-000000000002'),
    ('d1000000-0000-4000-8000-000000000003'),
    ('d1000000-0000-4000-8000-000000000004'),
    ('d1000000-0000-4000-8000-000000000005'),
    ('d1000000-0000-4000-8000-000000000006'),
    ('d1000000-0000-4000-8000-000000000007'),
    ('d1000000-0000-4000-8000-000000000008'),
    ('d1000000-0000-4000-8000-000000000101'),
    ('d1000000-0000-4000-8000-000000000102'),
    ('d1000000-0000-4000-8000-000000000103'),
    ('d1000000-0000-4000-8000-000000000104');

-- These two tables keep task_id without a foreign key.
DELETE FROM workflow_instances
WHERE task_id IN (SELECT id FROM placeholder_task_ids);
DELETE FROM workflow_transition_history
WHERE task_id IN (SELECT id FROM placeholder_task_ids);

-- Everything else that references a task (comments, attachments, review
-- requests, handoffs, filed cards, ...) cascades; nullable references are
-- set to NULL by their foreign keys.
DELETE FROM tasks
WHERE id IN (SELECT id FROM placeholder_task_ids);

-- Restart per-workspace numbering at 1 only where no tasks remain, so a
-- workspace with real cards keeps its sequence.
UPDATE workspace_sequences ws
SET next_number = 1
WHERE ws.workspace_id IN (
        'b0000000-0000-4000-8000-000000000001',
        'b0000000-0000-4000-8000-000000000002'
    )
  AND NOT EXISTS (
        SELECT 1 FROM tasks t WHERE t.workspace_id = ws.workspace_id
    );
