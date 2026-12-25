package postgres

import (
	"context"
	"strings"

	"github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

// PolicyRepo implements application/policy.Repository on top of roles,
// policy rules, memberships, and the hierarchy path index.
type PolicyRepo struct {
	store *Store
}

func NewPolicyRepo(store *Store) *PolicyRepo { return &PolicyRepo{store: store} }

func (r *PolicyRepo) RolesByKeys(ctx context.Context, tenantID string, keys []string) ([]dpolicy.Role, error) {
	if len(keys) == 0 {
		return []dpolicy.Role{}, nil
	}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, key, name, description, permissions, scope_type, scope_id, is_system, created_at
		FROM roles WHERE tenant_id=$1 AND key = ANY($2)`, tenantID, keys)
	if err != nil {
		return nil, wrapQuery(err, "roles by keys")
	}
	defer rows.Close()
	var out []dpolicy.Role
	for rows.Next() {
		var role dpolicy.Role
		var scopeID *string
		var perms []byte
		if err := rows.Scan(&role.ID, &role.TenantID, &role.Key, &role.Name, &role.Description,
			&perms, &role.ScopeType, &scopeID, &role.IsSystem, &role.CreatedAt); err != nil {
			return nil, wrapQuery(err, "role row")
		}
		role.Permissions = scanStrings(perms)
		role.ScopeID = scopeID
		out = append(out, role)
	}
	return out, rows.Err()
}

func (r *PolicyRepo) ListRules(ctx context.Context, tenantID string) ([]dpolicy.Rule, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id, tenant_id, key, description, effect, actions, resource_type, condition, condition_field, condition_value, priority, enabled, created_at
		FROM policy_rules WHERE tenant_id=$1 AND enabled=TRUE ORDER BY priority ASC`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "list policy rules")
	}
	defer rows.Close()
	out := []dpolicy.Rule{}
	for rows.Next() {
		var rule dpolicy.Rule
		var actions, conditionValue []byte
		if err := rows.Scan(&rule.ID, &rule.TenantID, &rule.Key, &rule.Description, &rule.Effect,
			&actions, &rule.ResourceType, &rule.Condition, &rule.ConditionField, &conditionValue,
			&rule.Priority, &rule.Enabled, &rule.CreatedAt); err != nil {
			return nil, wrapQuery(err, "policy rule row")
		}
		rule.Actions = scanStrings(actions)
		rule.ConditionValue = rawOrNull(conditionValue)
		out = append(out, rule)
	}
	return out, rows.Err()
}

// MembershipsForIdentity returns the memberships with the workspace their scope
// lies in. A membership on a node that no longer exists grants nothing.
func (r *PolicyRepo) MembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]policy.MembershipRow, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT m.resource_type, COALESCE(m.resource_id::text, ''),
			COALESCE(COALESCE(n.workspace_id, b.workspace_id, m.workspace_id)::text, ''), m.role_keys
		FROM memberships m
		LEFT JOIN hierarchy_nodes n ON m.resource_type='hierarchy_node' AND n.tenant_id=m.tenant_id AND n.id=m.resource_id
		LEFT JOIN board_definitions b ON m.resource_type='board' AND b.tenant_id=m.tenant_id AND b.id=m.resource_id
		WHERE m.tenant_id=$1 AND m.identity_id=$2 AND (m.resource_type<>'hierarchy_node' OR n.id IS NOT NULL)`, tenantID, identityID)
	if err != nil {
		return nil, wrapQuery(err, "policy memberships")
	}
	defer rows.Close()
	var out []policy.MembershipRow
	for rows.Next() {
		var m policy.MembershipRow
		var roleKeys []byte
		if err := rows.Scan(&m.ResourceType, &m.ResourceID, &m.WorkspaceID, &roleKeys); err != nil {
			return nil, wrapQuery(err, "policy membership row")
		}
		m.RoleKeys = scanStrings(roleKeys)
		out = append(out, m)
	}
	return out, rows.Err()
}

// AncestorIDs returns ancestor node IDs (excluding the node itself) by
// splitting its materialized path (PRD 9.5).
func (r *PolicyRepo) AncestorIDs(ctx context.Context, tenantID, nodeID string) ([]string, error) {
	var path string
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT path FROM hierarchy_nodes WHERE tenant_id=$1 AND id=$2`, tenantID, nodeID).Scan(&path)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return []string{}, nil
		}
		return nil, wrapQuery(err, "hierarchy path lookup")
	}
	ids := splitPathIDs(path)
	// Exclude the node itself (last element).
	if len(ids) > 0 && ids[len(ids)-1] == nodeID {
		ids = ids[:len(ids)-1]
	}
	return ids, nil
}

// Placement resolves where a task, node or board is, in one statement. A
// placed task answers with its own node, board and workspace.
func (r *PolicyRepo) Placement(ctx context.Context, tenantID string, ref policy.PlaceRef) (policy.Placement, error) {
	var at policy.Placement
	var nodePath, boardPath string
	err := r.store.db(ctx).QueryRow(ctx, `
		SELECT COALESCE(n.path, ''), COALESCE(b.id::text, ''), COALESCE(o.path, ''),
			COALESCE(COALESCE(t.workspace_id, n.workspace_id, b.workspace_id)::text, '')
		FROM (SELECT NULLIF($2, '')::uuid AS task_id, NULLIF($3, '')::uuid AS node_id, NULLIF($4, '')::uuid AS board_id) ref
		LEFT JOIN tasks t ON t.tenant_id=$1 AND t.id=ref.task_id
		LEFT JOIN hierarchy_nodes n ON n.tenant_id=$1 AND n.id=COALESCE(ref.node_id, t.node_id)
		LEFT JOIN board_definitions b ON b.tenant_id=$1 AND b.id=COALESCE(ref.board_id, t.board_id)
		LEFT JOIN hierarchy_nodes o ON o.tenant_id=$1 AND o.id=b.owner_node_id`,
		tenantID, ref.TaskID, ref.NodeID, ref.BoardID).Scan(&nodePath, &at.BoardID, &boardPath, &at.WorkspaceID)
	if err != nil {
		return policy.Placement{}, wrapQuery(err, "resource placement")
	}
	at.NodePath, at.BoardNodePath = splitPathIDs(nodePath), splitPathIDs(boardPath)
	return at, nil
}

func (r *PolicyRepo) ProfileCapabilities(ctx context.Context, tenantID, identityID string) ([]string, error) {
	var caps []byte
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT capabilities FROM agent_profiles WHERE tenant_id=$1 AND id=$2`, tenantID, identityID).Scan(&caps)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return []string{}, nil
		}
		return nil, wrapQuery(err, "agent capabilities")
	}
	return scanStrings(caps), nil
}

// splitPathIDs parses "/a/b/" -> ["a","b"].
func splitPathIDs(path string) []string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}
