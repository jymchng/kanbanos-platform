package postgres

import (
	"context"

	dcycle "github.com/kanbanos/platform/internal/domain/cycle"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// CycleRepo implements application/cycle.Repository.
type CycleRepo struct {
	store *Store
}

func NewCycleRepo(store *Store) *CycleRepo { return &CycleRepo{store: store} }

const cycleCols = `id, tenant_id, board_id, name, goal, starts_at, ends_at, status, created_by, created_at, updated_at`

func scanCycle(row pgxRow) (*dcycle.Cycle, error) {
	var c dcycle.Cycle
	var status string
	if err := row.Scan(&c.ID, &c.TenantID, &c.BoardID, &c.Name, &c.Goal, &c.StartsAt, &c.EndsAt,
		&status, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "cycle")
	}
	c.Status = dcycle.Status(status)
	return &c, nil
}

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *CycleRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

func (r *CycleRepo) Create(ctx context.Context, c *dcycle.Cycle) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO cycles (`+cycleCols+`)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		c.ID, c.TenantID, c.BoardID, c.Name, c.Goal, c.StartsAt, c.EndsAt, string(c.Status),
		c.CreatedBy, c.CreatedAt, c.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("a cycle with that name already exists on this board")
	}
	return wrapQuery(err, "create cycle")
}

func (r *CycleRepo) Get(ctx context.Context, tenantID, cycleID string) (*dcycle.Cycle, error) {
	return scanCycle(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+cycleCols+` FROM cycles WHERE tenant_id=$1 AND id=$2`, tenantID, cycleID))
}

func (r *CycleRepo) ListByBoard(ctx context.Context, tenantID, boardID string) ([]dcycle.Cycle, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT `+cycleCols+` FROM cycles
		WHERE tenant_id=$1 AND board_id=$2
		ORDER BY starts_at, created_at`, tenantID, boardID)
	if err != nil {
		return nil, wrapQuery(err, "list cycles")
	}
	defer rows.Close()
	out := []dcycle.Cycle{}
	for rows.Next() {
		c, err := scanCycle(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, wrapQuery(rows.Err(), "list cycles")
}

func (r *CycleRepo) Update(ctx context.Context, c *dcycle.Cycle) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE cycles SET name=$3, goal=$4, starts_at=$5, ends_at=$6, status=$7, updated_at=$8
		WHERE tenant_id=$1 AND id=$2`,
		c.TenantID, c.ID, c.Name, c.Goal, c.StartsAt, c.EndsAt, string(c.Status), c.UpdatedAt)
	if err != nil {
		if uniqueViolation(err) {
			return apperrors.Conflict("a cycle with that name already exists on this board")
		}
		return wrapQuery(err, "update cycle")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("cycle")
	}
	return nil
}

func (r *CycleRepo) Delete(ctx context.Context, tenantID, cycleID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM cycles WHERE tenant_id=$1 AND id=$2`, tenantID, cycleID)
	if err != nil {
		return wrapQuery(err, "delete cycle")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("cycle")
	}
	return nil
}

func (r *CycleRepo) AssignTask(ctx context.Context, tenantID, cycleID, taskID string) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE tasks SET cycle_id=$3::uuid, updated_at=now()
		WHERE tenant_id=$1 AND id=$2::uuid
		  AND board_id=(SELECT board_id FROM cycles WHERE id=$3::uuid AND tenant_id=$1)`,
		tenantID, taskID, cycleID)
	if err != nil {
		return false, wrapQuery(err, "assign task to cycle")
	}
	return ct.RowsAffected() > 0, nil
}

func (r *CycleRepo) ClearTaskCycle(ctx context.Context, tenantID, cycleID, taskID string) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE tasks SET cycle_id=NULL, updated_at=now()
		WHERE tenant_id=$1 AND id=$2::uuid AND cycle_id=$3::uuid`,
		tenantID, taskID, cycleID)
	if err != nil {
		return false, wrapQuery(err, "clear task cycle")
	}
	return ct.RowsAffected() > 0, nil
}

func (r *CycleRepo) ListTasks(ctx context.Context, tenantID, cycleID string, scope dpolicy.ReadScope) ([]dcycle.Task, error) {
	args := []any{tenantID, cycleID}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, number, title, state_key, workflow_key, workflow_version, updated_at
		FROM tasks WHERE tenant_id=$1 AND cycle_id=$2`+ReadableCards(scope, "tasks", &args)+`
		ORDER BY number`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list cycle tasks")
	}
	defer rows.Close()
	out := []dcycle.Task{}
	for rows.Next() {
		var t dcycle.Task
		if err := rows.Scan(&t.ID, &t.Number, &t.Title, &t.StateKey, &t.WorkflowKey,
			&t.WorkflowVersion, &t.UpdatedAt); err != nil {
			return nil, wrapQuery(err, "cycle task row")
		}
		out = append(out, t)
	}
	return out, wrapQuery(rows.Err(), "cycle task row")
}

func (r *CycleRepo) MoveTasks(ctx context.Context, tenantID, fromCycleID, toCycleID string, taskIDs []string) (int, error) {
	if len(taskIDs) == 0 {
		return 0, nil
	}
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE tasks SET cycle_id=$3::uuid, updated_at=now()
		WHERE tenant_id=$1 AND cycle_id=$2::uuid AND id = ANY($4::uuid[])`,
		tenantID, fromCycleID, toCycleID, taskIDs)
	if err != nil {
		return 0, wrapQuery(err, "move cycle tasks")
	}
	return int(ct.RowsAffected()), nil
}
