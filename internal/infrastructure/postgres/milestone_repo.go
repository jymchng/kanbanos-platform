package postgres

import (
	"context"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const milestoneCols = `m.id, m.tenant_id, m.workspace_id, m.name, m.version, m.description,
	m.due_date, m.closed_at, m.created_by, m.created_at, m.updated_at`

// workflowStates lists each state st of each workflow definition wf.
const workflowStates = `workflow_definitions wf
	CROSS JOIN LATERAL jsonb_array_elements(
		CASE WHEN jsonb_typeof(wf.document->'states') = 'array'
		     THEN wf.document->'states' ELSE '[]'::jsonb END) st`

// closedState is true when the state st of workflowStates is terminal.
const closedState = `(st->>'is_terminal' = 'true' OR st->>'category' IN ('done','cancelled'))`

// closedTaskExpr is true when the aliased task sits in a terminal workflow
// state (same definition as the blocked-task expression).
const closedTaskExpr = `EXISTS (
	SELECT 1 FROM ` + workflowStates + `
	WHERE wf.tenant_id = t.tenant_id
	  AND wf.key = t.workflow_key
	  AND wf.version = t.workflow_version
	  AND st->>'key' = t.state_key
	  AND ` + closedState + `
)`

const milestoneRollup = `
	LEFT JOIN LATERAL (
		SELECT count(*)::int AS total,
		       count(*) FILTER (WHERE NOT (` + closedTaskExpr + `))::int AS open,
		       count(*) FILTER (WHERE (` + closedTaskExpr + `))::int AS closed
		FROM tasks t
		WHERE t.tenant_id = m.tenant_id AND t.milestone_id = m.id AND t.archived_at IS NULL
	) p ON true`

func scanMilestone(row pgxRow) (*dtask.Milestone, error) {
	var m dtask.Milestone
	var dueDate, closedAt *time.Time
	if err := row.Scan(&m.ID, &m.TenantID, &m.WorkspaceID, &m.Name, &m.Version, &m.Description,
		&dueDate, &closedAt, &m.CreatedBy, &m.CreatedAt, &m.UpdatedAt,
		&m.Total, &m.Open, &m.Closed); err != nil {
		return nil, wrapQuery(err, "milestone")
	}
	m.DueDate = dueDate
	m.ClosedAt = closedAt
	return &m, nil
}

func milestoneNameTaken() error {
	return apperrors.Conflict("a milestone with that name already exists in the workspace")
}

func (r *TaskRepo) CreateMilestone(ctx context.Context, m *dtask.Milestone) error {
	if err := r.store.requireWorkspace(ctx, m.TenantID, &m.WorkspaceID); err != nil {
		return err
	}
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO milestones (id, tenant_id, workspace_id, name, version, description, due_date, closed_at, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		m.ID, m.TenantID, m.WorkspaceID, m.Name, m.Version, m.Description, timePtr(m.DueDate), timePtr(m.ClosedAt),
		m.CreatedBy, m.CreatedAt, m.UpdatedAt)
	if uniqueViolation(err) {
		return milestoneNameTaken()
	}
	return wrapQuery(err, "create milestone")
}

func (r *TaskRepo) GetMilestone(ctx context.Context, tenantID, milestoneID string) (*dtask.Milestone, error) {
	return scanMilestone(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+milestoneCols+`, COALESCE(p.total,0), COALESCE(p.open,0), COALESCE(p.closed,0)
		 FROM milestones m`+milestoneRollup+`
		 WHERE m.tenant_id=$1 AND m.id=$2`, tenantID, milestoneID))
}

func (r *TaskRepo) ListMilestones(ctx context.Context, tenantID, workspaceID string) ([]dtask.Milestone, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+milestoneCols+`, COALESCE(p.total,0), COALESCE(p.open,0), COALESCE(p.closed,0)
		 FROM milestones m`+milestoneRollup+`
		 WHERE m.tenant_id=$1 AND m.workspace_id=$2
		 ORDER BY m.due_date NULLS LAST, m.name`, tenantID, workspaceID)
	if err != nil {
		return nil, wrapQuery(err, "list milestones")
	}
	defer rows.Close()
	out := []dtask.Milestone{}
	for rows.Next() {
		m, err := scanMilestone(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *m)
	}
	return out, wrapQuery(rows.Err(), "list milestones")
}

func (r *TaskRepo) UpdateMilestone(ctx context.Context, m *dtask.Milestone) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE milestones SET name=$3, version=$4, description=$5, due_date=$6, closed_at=$7, updated_at=$8
		WHERE tenant_id=$1 AND id=$2`,
		m.TenantID, m.ID, m.Name, m.Version, m.Description, timePtr(m.DueDate), timePtr(m.ClosedAt), m.UpdatedAt)
	if uniqueViolation(err) {
		return milestoneNameTaken()
	}
	if err != nil {
		return wrapQuery(err, "update milestone")
	}
	if ct.RowsAffected() == 0 {
		return apperrors.NotFound("milestone %q not found", m.ID)
	}
	return nil
}

func (r *TaskRepo) DeleteMilestone(ctx context.Context, tenantID, milestoneID string) error {
	ct, err := r.store.db(ctx).Exec(ctx, `DELETE FROM milestones WHERE tenant_id=$1 AND id=$2`, tenantID, milestoneID)
	if err != nil {
		return wrapQuery(err, "delete milestone")
	}
	if ct.RowsAffected() == 0 {
		return apperrors.NotFound("milestone %q not found", milestoneID)
	}
	return nil
}

func (r *TaskRepo) AssignMilestone(ctx context.Context, tenantID, milestoneID, taskID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`UPDATE tasks SET milestone_id=$3, version=version+1, updated_at=now() WHERE tenant_id=$1 AND id=$2`,
		tenantID, taskID, milestoneID)
	if err != nil {
		return wrapQuery(err, "assign milestone")
	}
	if ct.RowsAffected() == 0 {
		return apperrors.NotFound("task %q not found", taskID)
	}
	return nil
}

// UnassignMilestone clears the card's milestone only if it is milestoneID.
func (r *TaskRepo) UnassignMilestone(ctx context.Context, tenantID, milestoneID, taskID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`UPDATE tasks SET milestone_id=NULL, version=version+1, updated_at=now()
		 WHERE tenant_id=$1 AND id=$2 AND milestone_id=$3`,
		tenantID, taskID, milestoneID)
	if err != nil {
		return wrapQuery(err, "unassign milestone")
	}
	if ct.RowsAffected() == 0 {
		return apperrors.NotFound("task %q is not in milestone %q", taskID, milestoneID)
	}
	return nil
}

func (r *TaskRepo) MilestoneTasks(ctx context.Context, tenantID, milestoneID string) ([]dtask.Task, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+taskCols+` FROM tasks WHERE tenant_id=$1 AND milestone_id=$2 AND archived_at IS NULL
		 ORDER BY state_key, number`, tenantID, milestoneID)
	if err != nil {
		return nil, wrapQuery(err, "milestone tasks")
	}
	defer rows.Close()
	out := []dtask.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, wrapQuery(rows.Err(), "milestone tasks")
}

func (r *TaskRepo) MilestoneClosedTaskIDs(ctx context.Context, tenantID, milestoneID string) ([]string, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT t.id FROM tasks t
		 WHERE t.tenant_id=$1 AND t.milestone_id=$2 AND t.archived_at IS NULL AND `+closedTaskExpr,
		tenantID, milestoneID)
	if err != nil {
		return nil, wrapQuery(err, "milestone closed tasks")
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var taskID string
		if err := rows.Scan(&taskID); err != nil {
			return nil, wrapQuery(err, "milestone closed task")
		}
		out = append(out, taskID)
	}
	return out, wrapQuery(rows.Err(), "milestone closed task")
}
