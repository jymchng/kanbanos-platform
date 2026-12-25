package postgres

import (
	"context"
	"time"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

const worklogCols = `id, tenant_id, task_id, author_id, work_date, minutes, note, created_at, updated_at`

func scanWorklog(row pgxRow) (*dtask.Worklog, error) {
	var entry dtask.Worklog
	var date time.Time
	if err := row.Scan(&entry.ID, &entry.TenantID, &entry.TaskID, &entry.AuthorID, &date,
		&entry.Minutes, &entry.Note, &entry.CreatedAt, &entry.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "worklog")
	}
	entry.WorkDate = date.Format("2006-01-02")
	return &entry, nil
}

func (r *TaskRepo) ListWorklogs(ctx context.Context, tenantID, taskID string, filter dtask.WorklogFilter) ([]dtask.Worklog, error) {
	where := `tenant_id=$1 AND task_id=$2`
	args := []any{tenantID, taskID}
	if filter.From != nil {
		args = append(args, *filter.From)
		where += ` AND work_date >= $` + itoaArg(len(args))
	}
	if filter.To != nil {
		args = append(args, *filter.To)
		where += ` AND work_date <= $` + itoaArg(len(args))
	}
	if filter.AuthorID != "" {
		args = append(args, filter.AuthorID)
		where += ` AND author_id = $` + itoaArg(len(args))
	}
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+worklogCols+` FROM task_worklogs WHERE `+where+` ORDER BY work_date DESC, created_at DESC`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list worklogs")
	}
	defer rows.Close()
	out := []dtask.Worklog{}
	for rows.Next() {
		entry, err := scanWorklog(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *entry)
	}
	return out, wrapQuery(rows.Err(), "list worklogs")
}

func (r *TaskRepo) GetWorklog(ctx context.Context, tenantID, taskID, worklogID string) (*dtask.Worklog, error) {
	return scanWorklog(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+worklogCols+` FROM task_worklogs WHERE tenant_id=$1 AND task_id=$2 AND id=$3`,
		tenantID, taskID, worklogID))
}

func (r *TaskRepo) CreateWorklog(ctx context.Context, entry *dtask.Worklog) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO task_worklogs (id, tenant_id, task_id, author_id, work_date, minutes, note, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		entry.ID, entry.TenantID, entry.TaskID, entry.AuthorID, entry.WorkDate,
		entry.Minutes, entry.Note, entry.CreatedAt, entry.UpdatedAt)
	return wrapQuery(err, "create worklog")
}

func (r *TaskRepo) UpdateWorklog(ctx context.Context, entry *dtask.Worklog) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE task_worklogs SET work_date=$4, minutes=$5, note=$6, updated_at=$7
		WHERE tenant_id=$1 AND task_id=$2 AND id=$3`,
		entry.TenantID, entry.TaskID, entry.ID, entry.WorkDate, entry.Minutes, entry.Note, entry.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("worklog")
	}
	return wrapQuery(err, "update worklog")
}

func (r *TaskRepo) DeleteWorklog(ctx context.Context, tenantID, taskID, worklogID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM task_worklogs WHERE tenant_id=$1 AND task_id=$2 AND id=$3`, tenantID, taskID, worklogID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("worklog")
	}
	return wrapQuery(err, "delete worklog")
}

// WorklogRollup sums spent time for a workspace/board, grouped by board and
// by parent card. Date bounds are optional and applied to the work date.
func (r *TaskRepo) WorklogRollup(ctx context.Context, tenantID, workspaceID, boardID string, from, to *time.Time) (dtask.WorklogRollup, error) {
	rollup := dtask.WorklogRollup{ByBoard: []dtask.WorklogBucket{}, ByParent: []dtask.WorklogBucket{}}
	where := `w.tenant_id=$1`
	args := []any{tenantID}
	if workspaceID != "" {
		args = append(args, workspaceID)
		where += ` AND t.workspace_id=$` + itoaArg(len(args))
	}
	if boardID != "" {
		args = append(args, boardID)
		where += ` AND t.board_id=$` + itoaArg(len(args))
	}
	if from != nil {
		args = append(args, *from)
		where += ` AND w.work_date >= $` + itoaArg(len(args))
	}
	if to != nil {
		args = append(args, *to)
		where += ` AND w.work_date <= $` + itoaArg(len(args))
	}
	db := r.store.db(ctx)
	if err := db.QueryRow(ctx, `SELECT COALESCE(sum(w.minutes),0) FROM task_worklogs w JOIN tasks t ON t.id=w.task_id WHERE `+where,
		args...).Scan(&rollup.TotalMinutes); err != nil {
		return rollup, wrapQuery(err, "total worklog rollup")
	}

	rows, err := db.Query(ctx, `
		SELECT COALESCE(t.board_id::text,''), COALESCE(b.name,'No board'), sum(w.minutes)
		FROM task_worklogs w JOIN tasks t ON t.id=w.task_id
		LEFT JOIN board_definitions b ON b.id=t.board_id
		WHERE `+where+` GROUP BY 1,2 ORDER BY 3 DESC LIMIT 100`, args...)
	if err != nil {
		return rollup, wrapQuery(err, "board worklog rollup")
	}
	for rows.Next() {
		var bucket dtask.WorklogBucket
		if err := rows.Scan(&bucket.ID, &bucket.Label, &bucket.Minutes); err != nil {
			rows.Close()
			return rollup, err
		}
		rollup.ByBoard = append(rollup.ByBoard, bucket)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rollup, wrapQuery(err, "worklog rollup")
	}

	rows, err = db.Query(ctx, `
		SELECT COALESCE(t.parent_id::text,''), COALESCE(p.title,'No parent'), sum(w.minutes)
		FROM task_worklogs w JOIN tasks t ON t.id=w.task_id
		LEFT JOIN tasks p ON p.id=t.parent_id
		WHERE `+where+` GROUP BY 1,2 ORDER BY 3 DESC LIMIT 100`, args...)
	if err != nil {
		return rollup, wrapQuery(err, "parent worklog rollup")
	}
	defer rows.Close()
	for rows.Next() {
		var bucket dtask.WorklogBucket
		if err := rows.Scan(&bucket.ID, &bucket.Label, &bucket.Minutes); err != nil {
			return rollup, err
		}
		rollup.ByParent = append(rollup.ByParent, bucket)
	}
	return rollup, wrapQuery(rows.Err(), "parent worklog rollup")
}
