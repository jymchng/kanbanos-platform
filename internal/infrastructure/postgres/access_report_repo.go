package postgres

import (
	"context"
	"encoding/json"

	"github.com/jackc/pgx/v5"

	"github.com/kanbanos/platform/internal/application/policy"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

var _ policy.AccessSource = (*PolicyRepo)(nil)

// ScopedIdentities lists the identities of every tenant that hold a membership
// narrower than the tenant.
func (r *PolicyRepo) ScopedIdentities(ctx context.Context) ([]policy.ReportIdentity, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT i.id::text, i.tenant_id::text, i.type, COALESCE(NULLIF(i.username, ''), i.display_name), i.status
		FROM identities i
		WHERE EXISTS (SELECT 1 FROM memberships m
			WHERE m.identity_id=i.id AND m.tenant_id=i.tenant_id AND m.resource_type NOT IN ('tenant', ''))
		ORDER BY i.tenant_id, 4, i.id`)
	if err != nil {
		return nil, wrapQuery(err, "scoped identities")
	}
	return collect(rows, "scoped identity", func(row pgx.CollectableRow) (i policy.ReportIdentity, err error) {
		return i, row.Scan(&i.ID, &i.TenantID, &i.Type, &i.Name, &i.Status)
	})
}

// StaleMemberships lists memberships on nodes that no longer exist.
func (r *PolicyRepo) StaleMemberships(ctx context.Context) ([]policy.StaleMembership, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT i.id::text, i.tenant_id::text, i.type, COALESCE(NULLIF(i.username, ''), i.display_name), i.status,
			COALESCE(m.resource_id::text, ''), m.role_keys
		FROM memberships m JOIN identities i ON i.id=m.identity_id AND i.tenant_id=m.tenant_id
		WHERE m.resource_type='hierarchy_node'
			AND NOT EXISTS (SELECT 1 FROM hierarchy_nodes n WHERE n.tenant_id=m.tenant_id AND n.id=m.resource_id)
		ORDER BY i.tenant_id, 4, i.id, 6`)
	if err != nil {
		return nil, wrapQuery(err, "stale memberships")
	}
	return collect(rows, "stale membership", func(row pgx.CollectableRow) (m policy.StaleMembership, err error) {
		var roles []byte
		i := &m.Identity
		err = row.Scan(&i.ID, &i.TenantID, &i.Type, &i.Name, &i.Status, &m.NodeID, &roles)
		m.RoleKeys = scanStrings(roles)
		return m, err
	})
}

// RoleActions lists every permission the tenant's roles carry.
func (r *PolicyRepo) RoleActions(ctx context.Context, tenantID string) ([]string, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT DISTINCT jsonb_array_elements_text(permissions) FROM roles WHERE tenant_id=$1`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "role actions")
	}
	return collect(rows, "role action", pgx.RowTo[string])
}

// ReportResources lists the workspaces, nodes, boards, tasks and entities of a
// tenant with the placement and attributes their services pass to the policy
// engine.
func (r *PolicyRepo) ReportResources(ctx context.Context, tenantID string) ([]policy.ReportResource, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT * FROM (
		SELECT 'workspace' AS kind, name AS label, '' AS id, NULL::text, NULL::text, jsonb_build_object('workspace_id', id)
		FROM workspaces WHERE tenant_id=$1
		UNION ALL
		SELECT 'node', name, id::text, id::text, NULL,
			jsonb_build_object('workspace_id', workspace_id, 'creator_id', created_by, 'node_type_key', node_type_key)
		FROM hierarchy_nodes WHERE tenant_id=$1
		UNION ALL
		SELECT 'board', name, id::text, owner_node_id::text, id::text, jsonb_build_object('workspace_id', workspace_id)
		FROM board_definitions WHERE tenant_id=$1
		UNION ALL
		SELECT 'task', '#' || number, id::text, node_id::text, board_id::text,
			jsonb_build_object('workspace_id', workspace_id, 'creator_id', creator_id, 'assignee_ids', assignee_ids,
				'state_key', state_key, 'type_key', type_key)
		FROM tasks WHERE tenant_id=$1
		UNION ALL
		SELECT 'entity', id::text, id::text, hierarchy_node_id::text, NULL,
			jsonb_build_object('workspace_id', workspace_id, 'creator_id', created_by, 'type_key', type_key)
		FROM entities WHERE tenant_id=$1
		) resources ORDER BY kind, length(label), label, id`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "report resources")
	}
	return collect(rows, "report resource", func(row pgx.CollectableRow) (policy.ReportResource, error) {
		out := policy.ReportResource{Res: dpolicy.Resource{TenantID: tenantID, AnyMembership: true}}
		var attributes []byte
		if err := row.Scan(&out.Kind, &out.Label, &out.Res.ID, &out.Res.NodeID, &out.Res.BoardID, &attributes); err != nil {
			return out, err
		}
		out.Res.Type = out.Kind
		if out.Kind == "node" {
			out.Res.Type = "hierarchy_node"
		}
		return out, json.Unmarshal(attributes, &out.Res.Attributes)
	})
}

func collect[T any](rows pgx.Rows, what string, scan pgx.RowToFunc[T]) ([]T, error) {
	out, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, wrapQuery(err, what)
	}
	return out, nil
}
