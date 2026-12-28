package postgres

import (
	"context"
	"encoding/json"
	"time"

	dboard "github.com/kanbanos/platform/internal/domain/board"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// BoardRepo implements application/board.Repository.
type BoardRepo struct {
	store *Store
}

func NewBoardRepo(store *Store) *BoardRepo { return &BoardRepo{store: store} }

const boardCols = `id, tenant_id, workspace_id, key, name, description, icon, color, type_key, workflow_key, task_types, owner_node_id, owner_identity_id, columns, swimlanes, filters, wip, default_view, allowed_views, card_fields, created_by, created_at, updated_at, archived_at, version`

func scanBoard(row pgxRow) (*dboard.BoardDefinition, error) {
	var b dboard.BoardDefinition
	var ownerNode, ownerIdentity *string
	var taskTypes, columns, filters, cardFields []byte
	var swimlanes, wip []byte
	var allowedViews []byte
	var archivedAt *time.Time
	if err := row.Scan(&b.ID, &b.TenantID, &b.WorkspaceID, &b.Key, &b.Name, &b.Description, &b.Icon, &b.Color,
		&b.TypeKey, &b.WorkflowKey, &taskTypes, &ownerNode, &ownerIdentity, &columns, &swimlanes, &filters, &wip,
		&b.DefaultView, &allowedViews, &cardFields, &b.CreatedBy, &b.CreatedAt, &b.UpdatedAt, &archivedAt, &b.Version); err != nil {
		return nil, wrapQuery(err, "board definition")
	}
	b.TaskTypes = scanStrings(taskTypes)
	b.OwnerNodeID = ownerNode
	b.OwnerIdentityID = ownerIdentity
	_ = jsonUnmarshal(columns, &b.Columns)
	_ = jsonUnmarshal(swimlanes, &b.Swimlanes)
	_ = jsonUnmarshal(wip, &b.WIP)
	b.Filters = rawOrNull(filters)
	_ = jsonUnmarshal(allowedViews, &b.AllowedViews)
	b.CardFields = scanStrings(cardFields)
	b.ArchivedAt = archivedAt
	return &b, nil
}

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *BoardRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

// HasCards reports whether any card, archived ones included, is on the board.
func (r *BoardRepo) HasCards(ctx context.Context, tenantID, boardID string) (bool, error) {
	var ok bool
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM tasks WHERE tenant_id=$1 AND board_id=$2)`, tenantID, boardID).Scan(&ok)
	return ok, wrapQuery(err, "check the board's cards")
}

func (r *BoardRepo) CreateDefinition(ctx context.Context, b *dboard.BoardDefinition) error {
	if err := r.store.requireWorkspace(ctx, b.TenantID, &b.WorkspaceID); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO board_definitions (id, tenant_id, workspace_id, key, name, description, icon, color, type_key,
			workflow_key, task_types, owner_node_id, owner_identity_id, columns, swimlanes, filters, wip,
			default_view, allowed_views, card_fields, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22,$23)`,
		b.ID, b.TenantID, b.WorkspaceID, b.Key, b.Name, b.Description, b.Icon, b.Color, b.TypeKey,
		b.WorkflowKey, jsonArray(mustJSON(b.TaskTypes)), interfaceOrNil(b.OwnerNodeID), interfaceOrNil(b.OwnerIdentityID),
		jsonArray(mustJSON(b.Columns)), jsonOrObject(mustJSON(b.Swimlanes)), jsonOrObject(b.Filters), jsonOrObject(mustJSON(b.WIP)),
		b.DefaultView, jsonArray(mustJSON(b.AllowedViews)), jsonArray(mustJSON(b.CardFields)),
		b.CreatedBy, b.CreatedAt, b.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("board key already exists in this workspace").OnField("key")
	}
	return wrapQuery(err, "create board")
}

// NodeWorkspace returns the workspace a hierarchy node is in.
func (r *BoardRepo) NodeWorkspace(ctx context.Context, tenantID, nodeID string) (string, error) {
	return nodeWorkspace(ctx, r.store.db(ctx), tenantID, nodeID)
}

func (r *BoardRepo) GetDefinition(ctx context.Context, tenantID, boardID string) (*dboard.BoardDefinition, error) {
	return scanBoard(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+boardCols+` FROM board_definitions WHERE tenant_id=$1 AND id=$2`, tenantID, boardID))
}

func (r *BoardRepo) GetDefinitionByKey(ctx context.Context, tenantID, workspaceID, key string) (*dboard.BoardDefinition, error) {
	return scanBoard(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+boardCols+` FROM board_definitions WHERE tenant_id=$1 AND workspace_id=$2 AND key=$3`, tenantID, workspaceID, key))
}

func (r *BoardRepo) ListDefinitions(ctx context.Context, tenantID, workspaceID, query string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dboard.BoardDefinition, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1 AND archived_at IS NULL`
	args := []any{tenantID}
	if workspaceID != "" {
		args = append(args, workspaceID)
		where += ` AND workspace_id=$` + itoaArg(len(args))
	}
	if query != "" {
		args = append(args, "%"+likeEscaper.Replace(query)+"%")
		where += ` AND name ILIKE $` + itoaArg(len(args))
	}
	where += ReadableBoards(scope, "board_definitions", &args)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM board_definitions WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count boards")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+boardCols+` FROM board_definitions WHERE `+where+
		` ORDER BY created_at LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list boards")
	}
	defer rows.Close()
	var out []dboard.BoardDefinition
	for rows.Next() {
		b, err := scanBoard(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *b)
	}
	return out, total, wrapQuery(rows.Err(), "list boards")
}

func (r *BoardRepo) UpdateDefinition(ctx context.Context, b *dboard.BoardDefinition) error {
	return r.UpdateDefinitionIfVersion(ctx, b, 0)
}

func (r *BoardRepo) UpdateDefinitionIfVersion(ctx context.Context, b *dboard.BoardDefinition, expectedVersion int) error {
	err := r.store.db(ctx).QueryRow(ctx, `
		UPDATE board_definitions SET name=$3, description=$4, icon=$5, color=$6, task_types=$7,
			columns=$8, swimlanes=$9, filters=$10, wip=$11, card_fields=$12, updated_at=$13,
			type_key=$14, workflow_key=$15, owner_node_id=$16, default_view=$17, allowed_views=$18,
			version=version+1
		WHERE tenant_id=$1 AND id=$2 AND ($19::int=0 OR version=$19) RETURNING version`,
		b.TenantID, b.ID, b.Name, b.Description, b.Icon, b.Color,
		jsonArray(mustJSON(b.TaskTypes)), jsonArray(mustJSON(b.Columns)), jsonOrObject(mustJSON(b.Swimlanes)),
		jsonOrObject(b.Filters), jsonOrObject(mustJSON(b.WIP)), jsonArray(mustJSON(b.CardFields)), b.UpdatedAt,
		b.TypeKey, b.WorkflowKey, interfaceOrNil(b.OwnerNodeID), b.DefaultView, jsonArray(mustJSON(b.AllowedViews)),
		expectedVersion).Scan(&b.Version)
	return wrapVersioned(err, expectedVersion, "board")
}

func (r *BoardRepo) ArchiveDefinition(ctx context.Context, tenantID, boardID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE board_definitions SET archived_at=now(), updated_at=now(), version=version+1 WHERE tenant_id=$1 AND id=$2`, tenantID, boardID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("board")
	}
	return wrapQuery(err, "archive board")
}

func (r *BoardRepo) CreateView(ctx context.Context, v *dboard.SavedView) error {
	if err := r.store.requireReferences(ctx, v.TenantID, reference{aBoard, "board_id", v.BoardID}); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO board_views (id, tenant_id, board_id, owner_id, name, view_type, config, sharing, shared_with, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		v.ID, v.TenantID, interfaceOrNil(v.BoardID), v.OwnerID, v.Name, v.ViewType, jsonOrObject(v.Config),
		v.Sharing, jsonArray(mustJSON(v.SharedWith)), v.CreatedAt, v.UpdatedAt)
	return wrapQuery(err, "create view")
}

func scanView(row pgxRow) (*dboard.SavedView, error) {
	var v dboard.SavedView
	var boardID *string
	var sharedWith []byte
	var config []byte
	if err := row.Scan(&v.ID, &v.TenantID, &boardID, &v.OwnerID, &v.Name, &v.ViewType, &config, &v.Sharing, &sharedWith, &v.CreatedAt, &v.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "saved view")
	}
	v.ViewType = v.ViewType.Canonical()
	v.BoardID = boardID
	v.Config = json.RawMessage(config)
	v.SharedWith = scanStrings(sharedWith)
	return &v, nil
}

func (r *BoardRepo) GetView(ctx context.Context, tenantID, viewID string) (*dboard.SavedView, error) {
	return scanView(r.store.db(ctx).QueryRow(ctx, `
		SELECT id, tenant_id, board_id, owner_id, name, view_type, config, sharing, shared_with, created_at, updated_at
		FROM board_views WHERE tenant_id=$1 AND id=$2`, tenantID, viewID))
}

func (r *BoardRepo) ListViews(ctx context.Context, tenantID, ownerID string, boardID *string, scope dpolicy.ReadScope) ([]dboard.SavedView, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1 AND (owner_id=$2 OR sharing IN ('workspace','tenant'))`
	args := []any{tenantID, ownerID}
	if boardID != nil {
		args = append(args, *boardID)
		where += ` AND board_id=$` + itoaArg(len(args))
	}
	if !scope.All {
		where += ` AND (board_id IS NULL OR EXISTS (SELECT 1 FROM board_definitions b WHERE b.tenant_id=board_views.tenant_id AND b.id=board_views.board_id` +
			ReadableBoards(scope, "b", &args) + `))`
	}
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, board_id, owner_id, name, view_type, config, sharing, shared_with, created_at, updated_at
		FROM board_views WHERE `+where+` ORDER BY created_at`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list views")
	}
	defer rows.Close()
	out := []dboard.SavedView{}
	for rows.Next() {
		v, err := scanView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *v)
	}
	return out, wrapQuery(rows.Err(), "list views")
}

func (r *BoardRepo) UpdateView(ctx context.Context, v *dboard.SavedView) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE board_views SET name=$3, view_type=$4, config=$5, sharing=$6, shared_with=$7, updated_at=now()
		WHERE tenant_id=$1 AND id=$2`,
		v.TenantID, v.ID, v.Name, v.ViewType, jsonOrObject(v.Config), v.Sharing, jsonArray(mustJSON(v.SharedWith)))
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("saved view")
	}
	return wrapQuery(err, "update view")
}

func (r *BoardRepo) DeleteView(ctx context.Context, tenantID, viewID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM board_views WHERE tenant_id=$1 AND id=$2`, tenantID, viewID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("saved view")
	}
	return wrapQuery(err, "delete view")
}

var _ = json.Marshal // keep json import
var _ = pagination.DefaultLimit
