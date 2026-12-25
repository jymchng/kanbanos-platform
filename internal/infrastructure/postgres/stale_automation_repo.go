package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"

	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

// staleCards selects the cards of tenant $1 that entered their state at or
// before $2, on board $3 if it is not empty and in one of the states $4, or in
// any open state without states. The trigger event names a rule's run for the
// card and this stay in the state: its start in nanoseconds, of which
// PostgreSQL stores microseconds. The closed states are read once; asking for
// each card like closedTaskExpr makes PostgreSQL look up every card by its id.
const staleCards = `
	SELECT concat_ws(':', 'task.stale', t.id, (extract(epoch FROM wi.entered_at) * 1000000)::bigint * 1000) AS trigger_event,
	       t.id, t.tenant_id, COALESCE(t.board_id::text, '') AS board_id, t.state_key, t.title,
	       t.type_key, t.priority, t.assignee_ids, t.tags, wi.entered_at
	FROM tasks t
	JOIN workflow_instances wi ON wi.task_id = t.id AND wi.tenant_id = t.tenant_id
	WHERE t.tenant_id = $1 AND t.archived_at IS NULL AND t.cancelled_at IS NULL
	  AND wi.entered_at <= $2
	  AND ($3 = '' OR t.board_id = $3::uuid)
	  AND CASE WHEN COALESCE(cardinality($4::text[]), 0) = 0
	      THEN (t.workflow_key, t.workflow_version, t.state_key) NOT IN (
	           SELECT wf.key, wf.version, st->>'key' FROM ` + workflowStates + `
	           WHERE wf.tenant_id = $1 AND st->>'key' IS NOT NULL AND ` + closedState + `)
	      ELSE t.state_key = ANY($4::text[]) END`

// staleRun finds the run of rule $5 for the card stale. It repeats the
// predicate of the unique index automation_runs_stale_once. A retry or replay
// (another kind) only exists next to the run it repeats.
const staleRun = `run.automation_id = $5 AND run.trigger_event = stale.trigger_event
	AND run.trigger_event LIKE 'task.stale:%' AND NOT run.dry_run AND run.kind = 'run'`

const staleCols = `trigger_event, id, tenant_id, board_id, state_key, title, type_key, priority, assignee_ids, tags, entered_at`

// ListStaleTasks returns up to limit cards that match the rule's trigger and
// that it has not run for yet, oldest first, from the one behind after on. The
// list is built before it is sorted: with the limit in the same step,
// PostgreSQL looks up the run of each card instead of reading the runs once.
func (r *AutomationRepo) ListStaleTasks(ctx context.Context, def *dautomation.Definition, cutoff time.Time, config dautomation.StaleTriggerConfig, after *dautomation.StaleTask, limit int) ([]dautomation.StaleTask, error) {
	var afterEntered *time.Time
	var afterID *string
	if after != nil {
		afterEntered, afterID = &after.EnteredAt, &after.ID
	}
	return r.staleTasks(ctx, `
		WITH pending AS MATERIALIZED (
			SELECT * FROM (`+staleCards+`) stale
			WHERE NOT EXISTS (SELECT 1 FROM automation_runs run WHERE `+staleRun+`)
			  AND ($6::timestamptz IS NULL OR (stale.entered_at, stale.id) > ($6, $7::uuid)))
		SELECT `+staleCols+`, FALSE FROM pending
		ORDER BY entered_at, id LIMIT $8`,
		def.TenantID, cutoff, config.BoardID, config.StateKeys, def.ID, afterEntered, afterID, limit)
}

// PreviewStaleTasks returns every card that matches the rule's trigger: first
// those it has not run for yet, then the others, oldest first.
func (r *AutomationRepo) PreviewStaleTasks(ctx context.Context, def *dautomation.Definition, cutoff time.Time, config dautomation.StaleTriggerConfig) ([]dautomation.StaleTask, error) {
	return r.staleTasks(ctx, `
		SELECT `+staleCols+`, already_fired FROM (
			SELECT stale.*, run.id IS NOT NULL AS already_fired
			FROM (`+staleCards+`) stale LEFT JOIN automation_runs run ON `+staleRun+`) cards
		ORDER BY already_fired, entered_at, id`,
		def.TenantID, cutoff, config.BoardID, config.StateKeys, def.ID)
}

// staleTasks plans the query for its arguments on every call. A plan that is
// kept for any rule expects few cards and looks up each of them.
func (r *AutomationRepo) staleTasks(ctx context.Context, sql string, args ...any) ([]dautomation.StaleTask, error) {
	rows, err := r.store.db(ctx).Query(ctx, sql, append([]any{pgx.QueryExecModeCacheDescribe}, args...)...)
	if err != nil {
		return nil, wrapQuery(err, "list stale tasks")
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (dautomation.StaleTask, error) {
		var task dautomation.StaleTask
		var assignees, tags []byte
		err := row.Scan(&task.TriggerEvent, &task.ID, &task.TenantID, &task.BoardID, &task.StateKey, &task.Title,
			&task.TypeKey, &task.Priority, &assignees, &tags, &task.EnteredAt, &task.AlreadyFired)
		_ = json.Unmarshal(assignees, &task.AssigneeIDs)
		_ = json.Unmarshal(tags, &task.Tags)
		return task, err
	})
	return out, wrapQuery(err, "stale task rows")
}
