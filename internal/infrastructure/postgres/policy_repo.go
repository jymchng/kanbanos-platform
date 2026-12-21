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

func (r *PolicyRepo) MembershipsForIdentity(ctx context.Context, tenantID, identityID string) ([]policy.MembershipRow, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT resource_type, COALESCE(resource_id::text, ''), COALESCE(workspace_id::text, ''), role_keys
		FROM memberships WHERE tenant_id=$1 AND identity_id=$2`, tenantID, identityID)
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

// SubtreeIDs returns the node and all descendant IDs via path prefix.
func (r *PolicyRepo) SubtreeIDs(ctx context.Context, tenantID, rootID string, limit int) ([]string, error) {
	var path string
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT path FROM hierarchy_nodes WHERE tenant_id=$1 AND id=$2`, tenantID, rootID).Scan(&path)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return []string{}, nil
		}
		return nil, wrapQuery(err, "hierarchy path lookup")
	}
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT id FROM hierarchy_nodes
		WHERE tenant_id=$1 AND (path LIKE $2 OR id=$3)
		LIMIT $4`, tenantID, path+"%", rootID, limit)
	if err != nil {
		return nil, wrapQuery(err, "hierarchy subtree ids")
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, wrapQuery(err, "hierarchy subtree id row")
		}
		out = append(out, id)
	}
	return out, rows.Err()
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
