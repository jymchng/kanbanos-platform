package postgres

import (
	"context"
	"encoding/json"
	"time"

	dhierarchy "github.com/kanbanos/platform/internal/domain/hierarchy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// HierarchyRepo implements application/hierarchy.Repository.
type HierarchyRepo struct {
	store *Store
}

func NewHierarchyRepo(store *Store) *HierarchyRepo { return &HierarchyRepo{store: store} }

// ReplaceSchemaArtifacts materializes node types and relationship rules
// for a schema (PRD 9.8: schema evolution materialization).
func (r *HierarchyRepo) ReplaceSchemaArtifacts(ctx context.Context, tenantID, schemaID string, nodeTypes []dhierarchy.NodeType, rules []dhierarchy.RelationshipRule) error {
	return r.store.InTx(ctx, func(tx context.Context) error {
		db := r.store.db(tx)
		if _, err := db.Exec(ctx, `DELETE FROM hierarchy_node_types WHERE tenant_id=$1 AND schema_id=$2`, tenantID, schemaID); err != nil {
			return wrapQuery(err, "clear node types")
		}
		if _, err := db.Exec(ctx, `DELETE FROM hierarchy_relationship_rules WHERE tenant_id=$1 AND schema_id=$2`, tenantID, schemaID); err != nil {
			return wrapQuery(err, "clear relationship rules")
		}
		for _, t := range nodeTypes {
			if _, err := db.Exec(ctx, `
				INSERT INTO hierarchy_node_types (id, tenant_id, schema_id, key, label_singular, label_plural, description, icon, color, is_container, is_board, sort_order, active, metadata_schema)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
				t.ID, t.TenantID, t.SchemaID, t.Key, t.LabelSingular, t.LabelPlural, t.Description, t.Icon, t.Color,
				t.IsContainer, t.IsBoard, t.SortOrder, t.Active, jsonOrObject(t.MetadataSchema)); err != nil {
				return wrapQuery(err, "insert node type")
			}
		}
		for _, rule := range rules {
			if _, err := db.Exec(ctx, `
				INSERT INTO hierarchy_relationship_rules (id, tenant_id, schema_id, parent_key, child_key, min_children, max_children, required, ordered, metadata)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				rule.ID, rule.TenantID, rule.SchemaID, rule.ParentKey, rule.ChildKey,
				intPtrAny(rule.MinChildren), intPtrAny(rule.MaxChildren), rule.Required, rule.Ordered,
				jsonOrObject(mustJSON(rule.Metadata))); err != nil {
				return wrapQuery(err, "insert relationship rule")
			}
		}
		return nil
	})
}

const nodeTypeCols = `id, tenant_id, schema_id, key, label_singular, label_plural, description, icon, color, is_container, is_board, sort_order, active, metadata_schema`

func scanNodeType(row pgxRow) (*dhierarchy.NodeType, error) {
	var t dhierarchy.NodeType
	var metaSchema []byte
	if err := row.Scan(&t.ID, &t.TenantID, &t.SchemaID, &t.Key, &t.LabelSingular, &t.LabelPlural, &t.Description,
		&t.Icon, &t.Color, &t.IsContainer, &t.IsBoard, &t.SortOrder, &t.Active, &metaSchema); err != nil {
		return nil, wrapQuery(err, "hierarchy node type")
	}
	t.MetadataSchema = rawOrNull(metaSchema)
	return &t, nil
}

func (r *HierarchyRepo) ListNodeTypes(ctx context.Context, tenantID, schemaID string) ([]dhierarchy.NodeType, error) {
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+nodeTypeCols+` FROM hierarchy_node_types WHERE tenant_id=$1 AND schema_id=$2 ORDER BY sort_order`, tenantID, schemaID)
	if err != nil {
		return nil, wrapQuery(err, "list node types")
	}
	defer rows.Close()
	out := []dhierarchy.NodeType{}
	for rows.Next() {
		t, err := scanNodeType(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, wrapQuery(rows.Err(), "list node types")
}

func (r *HierarchyRepo) GetNodeType(ctx context.Context, tenantID, schemaID, key string) (*dhierarchy.NodeType, error) {
	return scanNodeType(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+nodeTypeCols+` FROM hierarchy_node_types WHERE tenant_id=$1 AND schema_id=$2 AND key=$3`, tenantID, schemaID, key))
}

func (r *HierarchyRepo) ListRelationshipRules(ctx context.Context, tenantID, schemaID string) ([]dhierarchy.RelationshipRule, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, schema_id, parent_key, child_key, min_children, max_children, required, ordered, metadata
		FROM hierarchy_relationship_rules WHERE tenant_id=$1 AND schema_id=$2`, tenantID, schemaID)
	if err != nil {
		return nil, wrapQuery(err, "list relationship rules")
	}
	defer rows.Close()
	out := []dhierarchy.RelationshipRule{}
	for rows.Next() {
		var rule dhierarchy.RelationshipRule
		var minC, maxC *int
		var meta []byte
		if err := rows.Scan(&rule.ID, &rule.TenantID, &rule.SchemaID, &rule.ParentKey, &rule.ChildKey,
			&minC, &maxC, &rule.Required, &rule.Ordered, &meta); err != nil {
			return nil, wrapQuery(err, "relationship rule row")
		}
		rule.MinChildren = minC
		rule.MaxChildren = maxC
		rule.Metadata = scanMap(meta)
		out = append(out, rule)
	}
	return out, wrapQuery(rows.Err(), "relationship rule row")
}

const nodeCols = `id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, description, metadata, path, depth, position, created_by, created_at, updated_at, archived_at`

func scanNode(row pgxRow) (*dhierarchy.Node, error) {
	var n dhierarchy.Node
	var parentID *string
	var meta []byte
	var archivedAt *time.Time
	if err := row.Scan(&n.ID, &n.TenantID, &n.WorkspaceID, &n.SchemaID, &n.NodeTypeKey, &parentID, &n.Name,
		&n.Description, &meta, &n.Path, &n.Depth, &n.Position, &n.CreatedBy, &n.CreatedAt, &n.UpdatedAt, &archivedAt); err != nil {
		return nil, wrapQuery(err, "hierarchy node")
	}
	n.ParentID = parentID
	n.Metadata = json.RawMessage(meta)
	n.ArchivedAt = archivedAt
	return &n, nil
}

func (r *HierarchyRepo) CreateNode(ctx context.Context, n *dhierarchy.Node) error {
	// The service has compared the workspace with the parent's.
	if n.ParentID == nil {
		if err := r.store.requireWorkspace(ctx, n.TenantID, &n.WorkspaceID); err != nil {
			return err
		}
	}
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO hierarchy_nodes (id, tenant_id, workspace_id, schema_id, node_type_key, parent_id, name, description, metadata, path, depth, position, created_by, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		n.ID, n.TenantID, n.WorkspaceID, n.SchemaID, n.NodeTypeKey, interfaceOrNil(n.ParentID), n.Name,
		n.Description, jsonOrObject(n.Metadata), n.Path, n.Depth, n.Position, n.CreatedBy, n.CreatedAt, n.UpdatedAt)
	return wrapQuery(err, "create hierarchy node")
}

func (r *HierarchyRepo) GetNode(ctx context.Context, tenantID, nodeID string) (*dhierarchy.Node, error) {
	return scanNode(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+nodeCols+` FROM hierarchy_nodes WHERE tenant_id=$1 AND id=$2`, tenantID, nodeID))
}

func (r *HierarchyRepo) UpdateNodeMeta(ctx context.Context, n *dhierarchy.Node) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE hierarchy_nodes SET name=$3, description=$4, metadata=$5, updated_at=$6
		WHERE tenant_id=$1 AND id=$2`,
		n.TenantID, n.ID, n.Name, n.Description, jsonOrObject(n.Metadata), n.UpdatedAt)
	if err != nil {
		return wrapQuery(err, "update hierarchy node")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("hierarchy node")
	}
	return nil
}

func (r *HierarchyRepo) ArchiveNode(ctx context.Context, tenantID, nodeID string, at time.Time) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE hierarchy_nodes SET archived_at=$3, updated_at=$3
		WHERE tenant_id=$1 AND id=$2`, tenantID, nodeID, at)
	if err != nil {
		return wrapQuery(err, "archive hierarchy node")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("hierarchy node")
	}
	return nil
}

func (r *HierarchyRepo) RestoreNode(ctx context.Context, tenantID, nodeID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `
		UPDATE hierarchy_nodes SET archived_at=NULL, updated_at=now()
		WHERE tenant_id=$1 AND id=$2`, tenantID, nodeID)
	if err != nil {
		return wrapQuery(err, "restore hierarchy node")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("hierarchy node")
	}
	return nil
}

// InTreeTx runs fn in a transaction that holds the tenant's hierarchy lock, so
// what fn reads about the tree stays true until its writes are committed.
func (r *HierarchyRepo) InTreeTx(ctx context.Context, tenantID string, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, func(tx context.Context) error {
		if _, err := r.store.db(tx).Exec(tx,
			`SELECT pg_advisory_xact_lock(hashtextextended('hierarchy:' || $1::text, 0))`, tenantID); err != nil {
			return wrapQuery(err, "lock hierarchy")
		}
		return fn(tx)
	})
}

// SetNodePosition orders a node among its siblings; nil puts it last.
func (r *HierarchyRepo) SetNodePosition(ctx context.Context, tenantID, nodeID string, position *int) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		UPDATE hierarchy_nodes n
		SET position = COALESCE($3::int, (
			SELECT COALESCE(max(s.position)+1, 0) FROM hierarchy_nodes s
			WHERE s.tenant_id=$1 AND s.id<>n.id
				AND (s.parent_id=n.parent_id OR n.parent_id IS NULL AND s.parent_id IS NULL AND s.workspace_id=n.workspace_id)))
		WHERE n.tenant_id=$1 AND n.id=$2`, tenantID, nodeID, position)
	return wrapQuery(err, "position hierarchy node")
}

// MoveSubtree rewrites the subtree paths and depths in one transaction
// (PRD 9.7). Uses materialized path prefix rewriting: a path holds only node
// ids and slashes, so it needs no escaping in LIKE. Call it within InTreeTx,
// with the old path read there.
func (r *HierarchyRepo) MoveSubtree(ctx context.Context, tenantID, nodeID string, newParentID *string, oldPath, newPath string, depthDelta int) error {
	return r.store.InTx(ctx, func(tx context.Context) error {
		db := r.store.db(tx)
		// Update the node row itself.
		ct, err := db.Exec(ctx, `
			UPDATE hierarchy_nodes
			SET parent_id=$3, path=$4, depth=depth+$5, position=0, updated_at=now()
			WHERE tenant_id=$1 AND id=$2`,
			tenantID, nodeID, interfaceOrNil(newParentID), newPath, depthDelta)
		if err != nil {
			return wrapQuery(err, "move node")
		}
		if ct.RowsAffected() == 0 {
			return errNotFound("hierarchy node")
		}
		// Rewrite descendant paths: replace oldPath prefix with newPath.
		if _, err := db.Exec(ctx, `
			UPDATE hierarchy_nodes
			SET path = $3::text || substring(path FROM length($2::text)+1), depth = depth + $4, updated_at=now()
			WHERE tenant_id=$1 AND path LIKE $2::text || '%' AND id <> $5`,
			tenantID, oldPath, newPath, depthDelta, nodeID); err != nil {
			return wrapQuery(err, "rewrite descendant paths")
		}
		return nil
	})
}

func (r *HierarchyRepo) ListChildren(ctx context.Context, tenantID, parentID string, includeArchived bool, scope dpolicy.ReadScope) ([]dhierarchy.Node, error) {
	where := `tenant_id=$1 AND parent_id=$2`
	if !includeArchived {
		where += ` AND archived_at IS NULL`
	}
	args := []any{tenantID, parentID}
	where += ReadableNodes(scope, "hierarchy_nodes", &args)
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+nodeCols+` FROM hierarchy_nodes WHERE `+where+` ORDER BY position, created_at`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list children")
	}
	defer rows.Close()
	out := []dhierarchy.Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, wrapQuery(rows.Err(), "list children")
}

// DescendantsByPath returns the active nodes below path, without the node that
// path belongs to.
func (r *HierarchyRepo) DescendantsByPath(ctx context.Context, tenantID, path string, limit int) ([]dhierarchy.Node, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT `+nodeCols+` FROM hierarchy_nodes
		WHERE tenant_id=$1 AND path LIKE $2::text || '%' AND path<>$2 AND archived_at IS NULL
		ORDER BY depth, position, created_at LIMIT $3`, tenantID, path, limit)
	if err != nil {
		return nil, wrapQuery(err, "descendants")
	}
	defer rows.Close()
	out := []dhierarchy.Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, wrapQuery(rows.Err(), "descendants")
}

func (r *HierarchyRepo) NodesByIDs(ctx context.Context, tenantID string, ids []string) ([]dhierarchy.Node, error) {
	if len(ids) == 0 {
		return []dhierarchy.Node{}, nil
	}
	rows, err := r.store.db(ctx).Query(ctx,
		`SELECT `+nodeCols+` FROM hierarchy_nodes WHERE tenant_id=$1 AND id = ANY($2)`, tenantID, ids)
	if err != nil {
		return nil, wrapQuery(err, "nodes by ids")
	}
	defer rows.Close()
	out := []dhierarchy.Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, wrapQuery(rows.Err(), "nodes by ids")
}

func (r *HierarchyRepo) SearchNodes(ctx context.Context, tenantID, workspaceID, query string, typeKeys []string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dhierarchy.Node, int64, error) {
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
	if len(typeKeys) > 0 {
		args = append(args, typeKeys)
		where += ` AND node_type_key = ANY($` + itoaArg(len(args)) + `)`
	}
	where += ReadableNodes(scope, "hierarchy_nodes", &args)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM hierarchy_nodes WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count nodes")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `SELECT `+nodeCols+` FROM hierarchy_nodes WHERE `+where+
		` ORDER BY depth, position, created_at LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "search nodes")
	}
	defer rows.Close()
	var out []dhierarchy.Node
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *n)
	}
	return out, total, wrapQuery(rows.Err(), "search nodes")
}

func (r *HierarchyRepo) CountChildren(ctx context.Context, tenantID, parentID string) (map[string]int, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT node_type_key, count(*) FROM hierarchy_nodes
		WHERE tenant_id=$1 AND parent_id=$2 AND archived_at IS NULL
		GROUP BY node_type_key`, tenantID, parentID)
	if err != nil {
		return nil, wrapQuery(err, "count children")
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var key string
		var n int
		if err := rows.Scan(&key, &n); err != nil {
			return nil, wrapQuery(err, "count children row")
		}
		out[key] = n
	}
	return out, wrapQuery(rows.Err(), "count children row")
}

func (r *HierarchyRepo) AddNodeRelationship(ctx context.Context, rel dhierarchy.NodeRelationship) error {
	db := r.store.db(ctx)
	_, err := db.Exec(ctx, `
		INSERT INTO hierarchy_node_relationships (id, tenant_id, from_node_id, to_node_id, rel_type, metadata, created_by, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
		rel.ID, rel.TenantID, rel.FromNodeID, rel.ToNodeID, rel.RelType, jsonOrObject(rel.Metadata), rel.CreatedBy, rel.CreatedAt)
	return wrapQuery(err, "add node relationship")
}

func (r *HierarchyRepo) ListNodeRelationships(ctx context.Context, tenantID, nodeID string) ([]dhierarchy.NodeRelationship, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, from_node_id, to_node_id, rel_type, metadata, created_by, created_at
		FROM hierarchy_node_relationships WHERE tenant_id=$1 AND (from_node_id=$2 OR to_node_id=$2)`, tenantID, nodeID)
	if err != nil {
		return nil, wrapQuery(err, "list node relationships")
	}
	defer rows.Close()
	out := []dhierarchy.NodeRelationship{}
	for rows.Next() {
		var rel dhierarchy.NodeRelationship
		var meta []byte
		if err := rows.Scan(&rel.ID, &rel.TenantID, &rel.FromNodeID, &rel.ToNodeID, &rel.RelType, &meta, &rel.CreatedBy, &rel.CreatedAt); err != nil {
			return nil, wrapQuery(err, "node relationship row")
		}
		rel.Metadata = rawOrNull(meta)
		out = append(out, rel)
	}
	return out, wrapQuery(rows.Err(), "node relationship row")
}

func (r *HierarchyRepo) DeleteNodeRelationship(ctx context.Context, tenantID, relID string) error {
	db := r.store.db(ctx)
	ct, err := db.Exec(ctx, `DELETE FROM hierarchy_node_relationships WHERE tenant_id=$1 AND id=$2`, tenantID, relID)
	if err != nil {
		return wrapQuery(err, "delete node relationship")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("node relationship")
	}
	return nil
}
