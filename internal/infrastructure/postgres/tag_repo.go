package postgres

import (
	"context"
	"encoding/json"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtag "github.com/kanbanos/platform/internal/domain/tag"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TagRepo implements application/tag.Repository.
type TagRepo struct {
	store *Store
}

func NewTagRepo(store *Store) *TagRepo { return &TagRepo{store: store} }

func (r *TagRepo) CreateCategory(ctx context.Context, c *dtag.Category) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO tag_categories (id, tenant_id, key, name, description, created_at)
		VALUES ($1,$2,$3,$4,$5,$6)`, c.ID, c.TenantID, c.Key, c.Name, c.Description, c.CreatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("tag category key already exists")
	}
	return wrapQuery(err, "create tag category")
}

func (r *TagRepo) ListCategories(ctx context.Context, tenantID string) ([]dtag.Category, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, key, name, description, created_at
		FROM tag_categories WHERE tenant_id=$1 ORDER BY key`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list tag categories")
	}
	defer rows.Close()
	out := []dtag.Category{}
	for rows.Next() {
		var c dtag.Category
		if err := rows.Scan(&c.ID, &c.TenantID, &c.Key, &c.Name, &c.Description, &c.CreatedAt); err != nil {
			return nil, wrapQuery(err, "tag category row")
		}
		out = append(out, c)
	}
	return out, wrapQuery(rows.Err(), "tag category row")
}

func (r *TagRepo) UpsertTag(ctx context.Context, t *dtag.Tag) error {
	if err := r.store.requireWorkspace(ctx, t.TenantID, t.WorkspaceID); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO tags (id, tenant_id, workspace_id, key, name, description, color, icon, category_key, parent_key, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
		ON CONFLICT (tenant_id, key) DO UPDATE SET
			name=EXCLUDED.name, description=EXCLUDED.description, color=EXCLUDED.color, icon=EXCLUDED.icon,
			category_key=EXCLUDED.category_key, parent_key=EXCLUDED.parent_key`,
		t.ID, t.TenantID, interfaceOrNil(t.WorkspaceID), t.Key, t.Name, t.Description, t.Color, t.Icon,
		t.CategoryKey, t.ParentKey, t.CreatedAt)
	return wrapQuery(err, "upsert tag")
}

func scanTag(row pgxRow) (*dtag.Tag, error) {
	var t dtag.Tag
	var workspaceID, parentKey *string
	if err := row.Scan(&t.ID, &t.TenantID, &workspaceID, &t.Key, &t.Name, &t.Description, &t.Color, &t.Icon,
		&t.CategoryKey, &parentKey, &t.CreatedAt); err != nil {
		return nil, wrapQuery(err, "tag")
	}
	t.WorkspaceID = workspaceID
	t.ParentKey = parentKey
	return &t, nil
}

const tagCols = `id, tenant_id, workspace_id, key, name, description, color, icon, category_key, parent_key, created_at`

func (r *TagRepo) GetTag(ctx context.Context, tenantID, key string) (*dtag.Tag, error) {
	return scanTag(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+tagCols+` FROM tags WHERE tenant_id=$1 AND key=$2`, tenantID, key))
}

func (r *TagRepo) ListTags(ctx context.Context, tenantID string, categoryKey string, page pagination.PageRequest) ([]dtag.Tag, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if categoryKey != "" {
		args = append(args, categoryKey)
		where += ` AND category_key=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tags WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count tags")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+tagCols+` FROM tags WHERE `+where+
		` ORDER BY key LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list tags")
	}
	defer rows.Close()
	var out []dtag.Tag
	for rows.Next() {
		t, err := scanTag(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, wrapQuery(rows.Err(), "list tags")
}

func (r *TagRepo) SearchTags(ctx context.Context, tenantID, query string, page pagination.PageRequest) ([]dtag.Tag, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tags WHERE tenant_id=$1 AND (name ILIKE $2 OR key ILIKE $2)`,
		tenantID, "%"+query+"%").Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count tag search")
	}
	rows, err := db.Query(ctx, `SELECT `+tagCols+` FROM tags
		WHERE tenant_id=$1 AND (name ILIKE $2 OR key ILIKE $2)
		ORDER BY key LIMIT $3 OFFSET $4`, tenantID, "%"+query+"%", page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "search tags")
	}
	defer rows.Close()
	var out []dtag.Tag
	for rows.Next() {
		t, err := scanTag(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, wrapQuery(rows.Err(), "search tags")
}

func (r *TagRepo) Bind(ctx context.Context, b *dtag.Binding) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		INSERT INTO tag_bindings (id, tenant_id, tag_key, target_type, target_id, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (tag_key, target_type, target_id) DO UPDATE SET tag_key=EXCLUDED.tag_key
		WHERE tag_bindings.tenant_id=EXCLUDED.tenant_id`,
		b.ID, b.TenantID, b.TagKey, b.TargetType, b.TargetID, b.CreatedBy, b.CreatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("tag target")
	}
	return wrapQuery(err, "bind tag")
}

func (r *TagRepo) Unbind(ctx context.Context, tenantID, tagKey, targetType, targetID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		DELETE FROM tag_bindings WHERE tenant_id=$1 AND tag_key=$2 AND target_type=$3 AND target_id=$4`,
		tenantID, tagKey, targetType, targetID)
	if err != nil {
		return wrapQuery(err, "unbind tag")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("tag binding")
	}
	return nil
}

func (r *TagRepo) ListBindingsForTarget(ctx context.Context, tenantID, targetType, targetID string) ([]dtag.Binding, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, tag_key, target_type, target_id, created_by, created_at
		FROM tag_bindings WHERE tenant_id=$1 AND target_type=$2 AND target_id=$3 ORDER BY created_at`, tenantID, targetType, targetID)
	if err != nil {
		return nil, wrapQuery(err, "list bindings")
	}
	defer rows.Close()
	out := []dtag.Binding{}
	for rows.Next() {
		var b dtag.Binding
		if err := rows.Scan(&b.ID, &b.TenantID, &b.TagKey, &b.TargetType, &b.TargetID, &b.CreatedBy, &b.CreatedAt); err != nil {
			return nil, wrapQuery(err, "binding row")
		}
		out = append(out, b)
	}
	return out, wrapQuery(rows.Err(), "binding row")
}

func (r *TagRepo) ListBindingsForTag(ctx context.Context, tenantID, tagKey string, page pagination.PageRequest) ([]dtag.Binding, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM tag_bindings WHERE tenant_id=$1 AND tag_key=$2`, tenantID, tagKey).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count bindings")
	}
	rows, err := db.Query(ctx, `
		SELECT id, tenant_id, tag_key, target_type, target_id, created_by, created_at
		FROM tag_bindings WHERE tenant_id=$1 AND tag_key=$2 ORDER BY created_at LIMIT $3 OFFSET $4`,
		tenantID, tagKey, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list bindings for tag")
	}
	defer rows.Close()
	var out []dtag.Binding
	for rows.Next() {
		var b dtag.Binding
		if err := rows.Scan(&b.ID, &b.TenantID, &b.TagKey, &b.TargetType, &b.TargetID, &b.CreatedBy, &b.CreatedAt); err != nil {
			return nil, 0, err
		}
		out = append(out, b)
	}
	return out, total, wrapQuery(rows.Err(), "list bindings for tag")
}

// TargetResource implements tag.Repository. The attributes match the ones the
// owning service passes, so the same policy rules apply to tagging.
func (r *TagRepo) TargetResource(ctx context.Context, tenantID, targetType, targetID string) (dpolicy.Resource, error) {
	res := dpolicy.Resource{Type: targetType, ID: targetID, TenantID: tenantID}
	db := r.store.db(ctx)
	var creator, workspace, typeKey string
	switch dtag.TargetType(targetType) {
	case dtag.TargetTask:
		var state string
		var raw []byte
		if err := db.QueryRow(ctx, `
			SELECT node_id, board_id, creator_id, workspace_id, type_key, state_key, assignee_ids
			FROM tasks WHERE tenant_id=$1 AND id=$2`, tenantID, targetID).
			Scan(&res.NodeID, &res.BoardID, &creator, &workspace, &typeKey, &state, &raw); err != nil {
			return res, wrapQuery(err, "task")
		}
		var assignees []string
		if err := json.Unmarshal(raw, &assignees); err != nil {
			return res, apperrors.Internal("task assignees: %v", err)
		}
		res.AnyMembership = true
		res.Attributes = map[string]any{
			"assignee_ids": assignees, "creator_id": creator, "state_key": state, "type_key": typeKey, "workspace_id": workspace,
		}
	case dtag.TargetEntity:
		if err := db.QueryRow(ctx, `
			SELECT hierarchy_node_id, created_by, workspace_id, type_key
			FROM entities WHERE tenant_id=$1 AND id=$2`, tenantID, targetID).
			Scan(&res.NodeID, &creator, &workspace, &typeKey); err != nil {
			return res, wrapQuery(err, "entity")
		}
		res.AnyMembership = true
		res.Attributes = map[string]any{"creator_id": creator, "type_key": typeKey, "workspace_id": workspace}
	case dtag.TargetHierarchyNode:
		if err := db.QueryRow(ctx, `
			SELECT created_by, workspace_id, node_type_key
			FROM hierarchy_nodes WHERE tenant_id=$1 AND id=$2`, tenantID, targetID).
			Scan(&creator, &workspace, &typeKey); err != nil {
			return res, wrapQuery(err, "hierarchy node")
		}
		res.NodeID = &targetID
		res.Attributes = map[string]any{"creator_id": creator, "node_type_key": typeKey, "workspace_id": workspace}
	default:
		return res, apperrors.Validation("unknown tag target type %q", targetType)
	}
	return res, nil
}
