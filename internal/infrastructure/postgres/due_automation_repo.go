package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

// ListDueTasks returns the open cards due in [from, until) that the rule may
// act on: those of its tenant (and workspace, if it has one) without a run for
// the current due date. The run's trigger event names the event, the card and
// the due date in microseconds, PostgreSQL's precision.
func (r *AutomationRepo) ListDueTasks(ctx context.Context, def *dautomation.Definition, eventType string, from, until time.Time) ([]dautomation.DueTask, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT due.trigger_event, due.id, due.tenant_id, due.board_id, due.state_key, due.title,
		       due.type_key, due.priority, due.assignee_ids, due.tags, due.due_date
		FROM (
			SELECT concat_ws(':', $4::text, t.id, (extract(epoch FROM t.due_date) * 1000000)::bigint) AS trigger_event,
			       t.id, t.tenant_id, COALESCE(t.board_id::text, '') AS board_id, t.state_key, t.title,
			       t.type_key, t.priority, t.assignee_ids, t.tags, t.due_date
			FROM tasks t
			WHERE t.tenant_id = $3 AND ($6::uuid IS NULL OR t.workspace_id = $6)
			  AND `+openTaskDue+`
		) due
		WHERE NOT EXISTS (
			SELECT 1 FROM automation_runs run
			WHERE run.automation_id = $5 AND run.trigger_event = due.trigger_event
			  AND `+dueRunOnce+`)
		ORDER BY due.due_date, due.id`,
		from, until, def.TenantID, eventType, def.ID, def.WorkspaceID)
	if err != nil {
		return nil, wrapQuery(err, "list due tasks")
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (dautomation.DueTask, error) {
		var task dautomation.DueTask
		var assignees, tags []byte
		err := row.Scan(&task.TriggerEvent, &task.ID, &task.TenantID, &task.BoardID, &task.StateKey, &task.Title,
			&task.TypeKey, &task.Priority, &assignees, &tags, &task.DueDate)
		_ = json.Unmarshal(assignees, &task.AssigneeIDs)
		_ = json.Unmarshal(tags, &task.Tags)
		return task, err
	})
	return out, wrapQuery(err, "due task rows")
}

// dueRunOnce is the predicate of the unique index automation_runs_due_once.
const dueRunOnce = `run.trigger_type IN ('due_date_approaching', 'due_date_exceeded')
	AND run.kind = 'run' AND NOT run.dry_run`
