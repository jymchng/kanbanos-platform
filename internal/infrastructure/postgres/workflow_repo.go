package postgres

import (
	"context"
	"strconv"

	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// WorkflowRepo implements application/workflow.Repository.
type WorkflowRepo struct {
	store *Store
}

func NewWorkflowRepo(store *Store) *WorkflowRepo { return &WorkflowRepo{store: store} }

func (r *WorkflowRepo) SavePublishedDefinition(ctx context.Context, w *dworkflow.Definition) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		INSERT INTO workflow_definitions (id, tenant_id, key, version, document, published_by, published_at, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,now(),now())
		ON CONFLICT (id, version) DO UPDATE SET document = EXCLUDED.document
		WHERE workflow_definitions.tenant_id = EXCLUDED.tenant_id`,
		w.ID, w.TenantID, w.Key, w.Version, jsonOrObject(mustJSON(w.Document)), "system")
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("workflow definition")
	}
	return wrapQuery(err, "save published workflow")
}

func scanWorkflowDef(row pgxRow) (*dworkflow.Definition, error) {
	var w dworkflow.Definition
	var document []byte
	if err := row.Scan(&w.ID, &w.TenantID, &w.Key, &w.Version, &document); err != nil {
		return nil, wrapQuery(err, "workflow definition")
	}
	if err := jsonUnmarshal(document, &w.Document); err != nil {
		return nil, apperrors.Internal("workflow document corrupt: %v", err)
	}
	return &w, nil
}

const wfCols = `id, tenant_id, key, version, document`

func (r *WorkflowRepo) GetPublishedLatest(ctx context.Context, tenantID, key string) (*dworkflow.Definition, error) {
	return scanWorkflowDef(r.store.db(ctx).QueryRow(ctx, `
		SELECT `+wfCols+` FROM workflow_definitions
		WHERE tenant_id=$1 AND key=$2 ORDER BY version DESC LIMIT 1`, tenantID, key))
}

func (r *WorkflowRepo) GetPublishedVersion(ctx context.Context, tenantID, key string, version int) (*dworkflow.Definition, error) {
	return scanWorkflowDef(r.store.db(ctx).QueryRow(ctx, `
		SELECT `+wfCols+` FROM workflow_definitions
		WHERE tenant_id=$1 AND key=$2 AND version=$3`, tenantID, key, version))
}

func (r *WorkflowRepo) ListPublished(ctx context.Context, tenantID string) ([]dworkflow.Definition, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT DISTINCT ON (key) `+wfCols+` FROM workflow_definitions
		WHERE tenant_id=$1 ORDER BY key, version DESC`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list published workflows")
	}
	defer rows.Close()
	out := []dworkflow.Definition{}
	for rows.Next() {
		w, err := scanWorkflowDef(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, wrapQuery(rows.Err(), "list published workflows")
}

func (r *WorkflowRepo) CreateInstance(ctx context.Context, wi *dworkflow.Instance) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO workflow_instances (id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		wi.ID, wi.TenantID, wi.WorkflowKey, wi.WorkflowVersion, wi.TaskID, wi.CurrentState, wi.EnteredAt)
	return wrapQuery(err, "create workflow instance")
}

func (r *WorkflowRepo) GetInstanceByTask(ctx context.Context, tenantID, taskID string) (*dworkflow.Instance, error) {
	var wi dworkflow.Instance
	err := r.store.db(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, workflow_key, workflow_version, task_id, current_state, entered_at
		FROM workflow_instances WHERE tenant_id=$1 AND task_id=$2`, tenantID, taskID).
		Scan(&wi.ID, &wi.TenantID, &wi.WorkflowKey, &wi.WorkflowVersion, &wi.TaskID, &wi.CurrentState, &wi.EnteredAt)
	if err != nil {
		return nil, wrapQuery(err, "workflow instance")
	}
	return &wi, nil
}

func (r *WorkflowRepo) UpdateInstanceState(ctx context.Context, tenantID, instanceID, toState string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE workflow_instances SET current_state=$3, entered_at=now()
		WHERE tenant_id=$1 AND id=$2`, tenantID, instanceID, toState)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("workflow instance")
	}
	return wrapQuery(err, "update instance state")
}

func (r *WorkflowRepo) InsertHistory(ctx context.Context, h *dworkflow.History) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO workflow_transition_history (id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, transition_key, actor_type, actor_id, note, at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		h.ID, h.TenantID, h.TaskID, h.WorkflowKey, h.WorkflowVersion, h.FromState, h.ToState,
		h.TransitionKey, h.ActorType, h.ActorID, h.Note, clock.Now())
	return wrapQuery(err, "insert transition history")
}

func (r *WorkflowRepo) ListHistory(ctx context.Context, tenantID, taskID string) ([]dworkflow.History, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, transition_key, actor_type, actor_id, note, at
		FROM workflow_transition_history WHERE tenant_id=$1 AND task_id=$2 ORDER BY at DESC`, tenantID, taskID)
	if err != nil {
		return nil, wrapQuery(err, "list transition history")
	}
	defer rows.Close()
	out := []dworkflow.History{}
	for rows.Next() {
		var h dworkflow.History
		if err := rows.Scan(&h.ID, &h.TenantID, &h.TaskID, &h.WorkflowKey, &h.WorkflowVersion,
			&h.FromState, &h.ToState, &h.TransitionKey, &h.ActorType, &h.ActorID, &h.Note, &h.At); err != nil {
			return nil, wrapQuery(err, "transition history row")
		}
		out = append(out, h)
	}
	return out, wrapQuery(rows.Err(), "transition history row")
}

// ListHistoryPage returns one keyset page of the transition history, newest
// first. The cursor is the (at, id) of the last entry on the page.
func (r *WorkflowRepo) ListHistoryPage(ctx context.Context, tenantID, taskID string, req pagination.CursorRequest) (pagination.CursorPage[dworkflow.History], error) {
	req = req.Normalize()
	q := `SELECT id, tenant_id, task_id, workflow_key, workflow_version, from_state, to_state, transition_key, actor_type, actor_id, note, at
		FROM workflow_transition_history WHERE tenant_id=$1 AND task_id=$2`
	args := []any{tenantID, taskID}
	if cursor := req.Cursor; cursor != nil {
		q += ` AND (at, id) < ($3, $4::uuid)`
		args = append(args, cursor.At, cursor.ID)
	}
	q += ` ORDER BY at DESC, id DESC LIMIT $` + strconv.Itoa(len(args)+1)
	args = append(args, req.Limit+1)

	rows, err := r.store.db(ctx).Query(ctx, q, args...)
	if err != nil {
		return pagination.CursorPage[dworkflow.History]{}, wrapQuery(err, "page transition history")
	}
	defer rows.Close()
	out := []dworkflow.History{}
	for rows.Next() {
		var h dworkflow.History
		if err := rows.Scan(&h.ID, &h.TenantID, &h.TaskID, &h.WorkflowKey, &h.WorkflowVersion,
			&h.FromState, &h.ToState, &h.TransitionKey, &h.ActorType, &h.ActorID, &h.Note, &h.At); err != nil {
			return pagination.CursorPage[dworkflow.History]{}, wrapQuery(err, "transition history row")
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return pagination.CursorPage[dworkflow.History]{}, wrapQuery(err, "page transition history")
	}
	hasMore := len(out) > req.Limit
	if hasMore {
		out = out[:req.Limit]
	}
	var next *pagination.Cursor
	if hasMore {
		last := out[len(out)-1]
		next = &pagination.Cursor{At: last.At, ID: last.ID}
	}
	return pagination.NewCursorPage(out, hasMore, next, req.Limit), nil
}
