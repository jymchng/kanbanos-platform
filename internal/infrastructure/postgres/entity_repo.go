package postgres

import (
	"context"
	"encoding/json"
	"time"

	appentity "github.com/kanbanos/platform/internal/application/entity"
	dentity "github.com/kanbanos/platform/internal/domain/entity"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// EntityRepo implements application/entity.Repository.
type EntityRepo struct {
	store *Store
}

func NewEntityRepo(store *Store) *EntityRepo { return &EntityRepo{store: store} }

const entityTypeCols = `id, tenant_id, workspace_id, key, name, description, icon, color, is_hierarchy_bound, bound_node_types, attributes, default_permissions, lifecycle_statuses, display_config, created_at, updated_at`

func scanEntityType(row pgxRow) (*dentity.EntityTypeDefinition, error) {
	var t dentity.EntityTypeDefinition
	var workspaceID *string
	var boundTypes, attrs, perms, statuses, display []byte
	if err := row.Scan(&t.ID, &t.TenantID, &workspaceID, &t.Key, &t.Name, &t.Description, &t.Icon, &t.Color,
		&t.IsHierarchyBound, &boundTypes, &attrs, &perms, &statuses, &display, &t.CreatedAt, &t.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "entity type")
	}
	t.WorkspaceID = workspaceID
	t.BoundNodeTypes = scanStrings(boundTypes)
	_ = jsonUnmarshal(attrs, &t.Attributes)
	t.DefaultPermissions = scanStrings(perms)
	t.LifecycleStatuses = scanStrings(statuses)
	t.DisplayConfig = scanMap(display)
	return &t, nil
}

func (r *EntityRepo) UpsertType(ctx context.Context, t *dentity.EntityTypeDefinition) error {
	if err := r.store.requireWorkspace(ctx, t.TenantID, t.WorkspaceID); err != nil {
		return err
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO entity_type_definitions (id, tenant_id, workspace_id, key, name, description, icon, color,
                        is_hierarchy_bound, bound_node_types, attributes, default_permissions, lifecycle_statuses, display_config, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
                ON CONFLICT (tenant_id, key) DO UPDATE SET
                        name=EXCLUDED.name, description=EXCLUDED.description, icon=EXCLUDED.icon, color=EXCLUDED.color,
                        is_hierarchy_bound=EXCLUDED.is_hierarchy_bound, bound_node_types=EXCLUDED.bound_node_types,
                        attributes=EXCLUDED.attributes, default_permissions=EXCLUDED.default_permissions,
                        lifecycle_statuses=EXCLUDED.lifecycle_statuses, display_config=EXCLUDED.display_config, updated_at=now()`,
		t.ID, t.TenantID, interfaceOrNil(t.WorkspaceID), t.Key, t.Name, t.Description, t.Icon, t.Color,
		t.IsHierarchyBound, jsonArray(mustJSON(t.BoundNodeTypes)), jsonArray(mustJSON(t.Attributes)),
		jsonArray(mustJSON(t.DefaultPermissions)), jsonArray(mustJSON(t.LifecycleStatuses)),
		jsonOrObject(mustJSON(t.DisplayConfig)), t.CreatedAt, t.UpdatedAt)
	return wrapQuery(err, "upsert entity type")
}

func (r *EntityRepo) GetType(ctx context.Context, tenantID, key string) (*dentity.EntityTypeDefinition, error) {
	return scanEntityType(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+entityTypeCols+` FROM entity_type_definitions WHERE tenant_id=$1 AND key=$2`, tenantID, key))
}

func (r *EntityRepo) ListTypes(ctx context.Context, tenantID string, page pagination.PageRequest) ([]dentity.EntityTypeDefinition, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM entity_type_definitions WHERE tenant_id=$1`, tenantID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count entity types")
	}
	rows, err := db.Query(ctx, `SELECT `+entityTypeCols+` FROM entity_type_definitions WHERE tenant_id=$1
                ORDER BY key LIMIT $2 OFFSET $3`, tenantID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list entity types")
	}
	defer rows.Close()
	var out []dentity.EntityTypeDefinition
	for rows.Next() {
		t, err := scanEntityType(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *t)
	}
	return out, total, wrapQuery(rows.Err(), "list entity types")
}

const entityCols = `id, tenant_id, workspace_id, type_key, hierarchy_node_id, title, status, attributes, created_by, created_at, updated_at, archived_at`

func scanEntity(row pgxRow) (*dentity.Entity, error) {
	var e dentity.Entity
	var nodeID *string
	var attributes []byte
	var archivedAt *time.Time
	if err := row.Scan(&e.ID, &e.TenantID, &e.WorkspaceID, &e.TypeKey, &nodeID, &e.Title, &e.Status,
		&attributes, &e.CreatedBy, &e.CreatedAt, &e.UpdatedAt, &archivedAt); err != nil {
		return nil, wrapQuery(err, "entity")
	}
	e.HierarchyNodeID = nodeID
	e.Attributes = json.RawMessage(attributes)
	e.ArchivedAt = archivedAt
	return &e, nil
}

func (r *EntityRepo) CreateEntity(ctx context.Context, e *dentity.Entity) error {
	// The service has compared the workspace with the node's.
	if e.HierarchyNodeID == nil {
		if err := r.store.requireWorkspace(ctx, e.TenantID, &e.WorkspaceID); err != nil {
			return err
		}
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO entities (id, tenant_id, workspace_id, type_key, hierarchy_node_id, title, status, attributes, created_by, created_at, updated_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		e.ID, e.TenantID, e.WorkspaceID, e.TypeKey, interfaceOrNil(e.HierarchyNodeID), e.Title, e.Status,
		jsonOrObject(e.Attributes), e.CreatedBy, e.CreatedAt, e.UpdatedAt)
	if uniqueViolation(err) {
		return apperrors.Conflict("entity conflicts with an existing record")
	}
	return wrapQuery(err, "create entity")
}

func (r *EntityRepo) GetEntity(ctx context.Context, tenantID, entityID string) (*dentity.Entity, error) {
	return scanEntity(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+entityCols+` FROM entities WHERE tenant_id=$1 AND id=$2`, tenantID, entityID))
}

func (r *EntityRepo) UpdateEntity(ctx context.Context, e *dentity.Entity) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
                UPDATE entities SET title=$3, status=$4, attributes=$5, updated_at=$6
                WHERE tenant_id=$1 AND id=$2`,
		e.TenantID, e.ID, e.Title, e.Status, jsonOrObject(e.Attributes), e.UpdatedAt)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("entity")
	}
	return wrapQuery(err, "update entity")
}

func (r *EntityRepo) ArchiveEntity(ctx context.Context, tenantID, entityID string, at time.Time) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE entities SET archived_at=$3, updated_at=$3 WHERE tenant_id=$1 AND id=$2`, tenantID, entityID, at)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("entity")
	}
	return wrapQuery(err, "archive entity")
}

func (r *EntityRepo) RestoreEntity(ctx context.Context, tenantID, entityID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `UPDATE entities SET archived_at=NULL, updated_at=now() WHERE tenant_id=$1 AND id=$2`, tenantID, entityID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("entity")
	}
	return wrapQuery(err, "restore entity")
}

func (r *EntityRepo) ListEntities(ctx context.Context, tenantID string, f appentity.Filter, page pagination.PageRequest) ([]dentity.Entity, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1 AND archived_at IS NULL`
	args := []any{tenantID}
	if f.WorkspaceID != "" {
		args = append(args, f.WorkspaceID)
		where += ` AND workspace_id=$` + itoaArg(len(args))
	}
	if f.TypeKey != "" {
		args = append(args, f.TypeKey)
		where += ` AND type_key=$` + itoaArg(len(args))
	}
	if f.NodeID != nil && *f.NodeID != "" {
		args = append(args, *f.NodeID)
		where += ` AND hierarchy_node_id=$` + itoaArg(len(args))
	}
	if f.Status != "" {
		args = append(args, f.Status)
		where += ` AND status=$` + itoaArg(len(args))
	}
	if f.Search != "" {
		args = append(args, "%"+f.Search+"%")
		where += ` AND title ILIKE $` + itoaArg(len(args))
	}
	if len(f.Attributes) > 0 {
		args = append(args, []byte(f.Attributes))
		where += ` AND attributes @> $` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM entities WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count entities")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+entityCols+` FROM entities WHERE `+where+
		` ORDER BY created_at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list entities")
	}
	defer rows.Close()
	var out []dentity.Entity
	for rows.Next() {
		e, err := scanEntity(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *e)
	}
	return out, total, wrapQuery(rows.Err(), "list entities")
}

func (r *EntityRepo) CreateRelationship(ctx context.Context, rel *dentity.RelationshipInstance) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
                INSERT INTO entity_relationships (id, tenant_id, def_key, source_id, target_id, metadata, created_by, created_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		rel.ID, rel.TenantID, rel.DefKey, rel.SourceID, rel.TargetID, jsonOrObject(rel.Metadata), rel.CreatedBy, rel.CreatedAt)
	return wrapQuery(err, "create entity relationship")
}

func (r *EntityRepo) ListRelationships(ctx context.Context, tenantID, entityID string) ([]dentity.RelationshipInstance, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT id, tenant_id, def_key, source_id, target_id, metadata, created_by, created_at
                FROM entity_relationships WHERE tenant_id=$1 AND (source_id=$2 OR target_id=$2)`, tenantID, entityID)
	if err != nil {
		return nil, wrapQuery(err, "list entity relationships")
	}
	defer rows.Close()
	out := []dentity.RelationshipInstance{}
	for rows.Next() {
		var rel dentity.RelationshipInstance
		var meta []byte
		if err := rows.Scan(&rel.ID, &rel.TenantID, &rel.DefKey, &rel.SourceID, &rel.TargetID, &meta, &rel.CreatedBy, &rel.CreatedAt); err != nil {
			return nil, wrapQuery(err, "entity relationship row")
		}
		rel.Metadata = rawOrNull(meta)
		out = append(out, rel)
	}
	return out, wrapQuery(rows.Err(), "entity relationship row")
}

func (r *EntityRepo) GetRelationship(ctx context.Context, tenantID, relID string) (*dentity.RelationshipInstance, error) {
	var rel dentity.RelationshipInstance
	var meta []byte
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT id, tenant_id, def_key, source_id, target_id, metadata, created_by, created_at
                FROM entity_relationships WHERE tenant_id=$1 AND id=$2`, tenantID, relID).
		Scan(&rel.ID, &rel.TenantID, &rel.DefKey, &rel.SourceID, &rel.TargetID, &meta, &rel.CreatedBy, &rel.CreatedAt)
	if err != nil {
		return nil, wrapQuery(err, "entity relationship")
	}
	rel.Metadata = rawOrNull(meta)
	return &rel, nil
}

func (r *EntityRepo) DeleteRelationship(ctx context.Context, tenantID, relID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM entity_relationships WHERE tenant_id=$1 AND id=$2`, tenantID, relID)
	if err == nil && ct.RowsAffected() == 0 {
		return errNotFound("entity relationship")
	}
	return wrapQuery(err, "delete entity relationship")
}

// NodeWorkspace returns the workspace a hierarchy node is in.
func (r *EntityRepo) NodeWorkspace(ctx context.Context, tenantID, nodeID string) (string, error) {
	return nodeWorkspace(ctx, r.store.db(ctx), tenantID, nodeID)
}
