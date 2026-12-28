package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"

	"github.com/kanbanos/platform/internal/application/policy"
)

// GetLimitReading reads tenants.limit_reading.
func (r *TenantRepo) GetLimitReading(ctx context.Context, tenantID string) (on bool, err error) {
	err = r.store.db(ctx).QueryRow(ctx, `SELECT limit_reading FROM tenants WHERE id=$1`, tenantID).Scan(&on)
	return on, wrapQuery(err, "tenant")
}

// SetLimitReading changes tenants.limit_reading. A trigger tells every process.
// The tenant's version stays: the setting is not part of what a tenant update saves.
func (r *TenantRepo) SetLimitReading(ctx context.Context, tenantID string, on bool) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx,
		`UPDATE tenants SET limit_reading=$2, updated_at=now() WHERE id=$1 AND limit_reading<>$2`, tenantID, on)
	return ct.RowsAffected() > 0, wrapQuery(err, "limit reading")
}

// ReadingSnapshot implements policy.SnapshotSource with seven statements. Cards
// are counted per place, so that people are compared with places, not cards.
func (r *TenantRepo) ReadingSnapshot(ctx context.Context, tenantID string) (*policy.ReadingSnapshot, error) {
	db := r.store.db(ctx)
	out := &policy.ReadingSnapshot{Assigned: map[string][]policy.CountAt{}, NodesBelow: map[string][]string{}, BoardsBelow: map[string][]string{}}
	each := func(sql string, args []any, into []any, fn func()) error {
		rows, err := db.Query(ctx, sql, args...)
		if err != nil {
			return wrapQuery(err, "reading preview")
		}
		_, err = pgx.ForEachRow(rows, into, func() error { fn(); return nil })
		return wrapQuery(err, "reading preview")
	}
	tenant := []any{tenantID}

	var id, name, kind string
	person := map[string]int{}
	err := each(`SELECT id::text, COALESCE(NULLIF(display_name, ''), username), type FROM identities
		WHERE tenant_id=$1 AND status='active'`, tenant, []any{&id, &name, &kind}, func() {
		person[id] = len(out.People)
		out.People = append(out.People, policy.ReadingPerson{ID: id, Name: name, Type: kind})
	})
	if err != nil {
		return nil, err
	}

	var m policy.MembershipRow
	var roleKeys []byte
	held := map[string]bool{}
	err = each(`SELECT identity_id::text, resource_type, COALESCE(resource_id::text, ''), COALESCE(scope_workspace_id::text, ''), role_keys
		FROM (SELECT *, `+membershipWorkspace+` AS scope_workspace_id FROM memberships WHERE tenant_id=$1) m
		WHERE resource_type<>'hierarchy_node' OR scope_workspace_id IS NOT NULL`,
		tenant, []any{&id, &m.ResourceType, &m.ResourceID, &m.WorkspaceID, &roleKeys}, func() {
			if i, ok := person[id]; ok {
				row := m
				row.RoleKeys = scanStrings(roleKeys)
				out.People[i].Memberships = append(out.People[i].Memberships, row)
				if row.ResourceType == "hierarchy_node" {
					held[row.ResourceID] = true
				}
			}
		})
	if err != nil {
		return nil, err
	}

	var at policy.CountAt
	place := []any{&at.Workspace, &at.Node, &at.Board, &at.Count}
	for _, q := range []struct {
		sql  string
		into *[]policy.CountAt
	}{
		{`SELECT workspace_id::text, COALESCE(node_id::text, ''), COALESCE(board_id::text, ''), count(*) FROM tasks
			WHERE tenant_id=$1 AND archived_at IS NULL GROUP BY workspace_id, node_id, board_id`, &out.Cards},
		{`SELECT workspace_id::text, '', id::text, 1 FROM board_definitions WHERE tenant_id=$1 AND archived_at IS NULL`, &out.Boards},
		{`SELECT workspace_id::text, id::text, '', 1 FROM hierarchy_nodes WHERE tenant_id=$1 AND archived_at IS NULL`, &out.Nodes},
	} {
		if err := each(q.sql, tenant, place, func() { *q.into = append(*q.into, at) }); err != nil {
			return nil, err
		}
	}
	err = each(`SELECT a.id, workspace_id::text, COALESCE(node_id::text, ''), COALESCE(board_id::text, ''), count(DISTINCT tasks.id)
		FROM tasks CROSS JOIN LATERAL jsonb_array_elements_text(assignee_ids) a(id)
		WHERE tenant_id=$1 AND archived_at IS NULL GROUP BY a.id, workspace_id, node_id, board_id`,
		tenant, append([]any{&id}, place...), func() { out.Assigned[id] = append(out.Assigned[id], at) })
	if err != nil || len(held) == 0 {
		return out, err
	}

	// As in PolicyRepo.NodesAndBoardsBelow, for all held nodes at once.
	nodes := make([]string, 0, len(held))
	for node := range held {
		nodes = append(nodes, node)
	}
	var below, boards []string
	err = each(`SELECT above.id, array_agg(DISTINCT n.id::text), COALESCE(array_agg(DISTINCT b.id::text) FILTER (WHERE b.id IS NOT NULL), '{}')
		FROM hierarchy_nodes n CROSS JOIN LATERAL unnest(string_to_array(n.path, '/')) above(id)
		LEFT JOIN board_definitions b ON b.tenant_id=$1 AND b.owner_node_id=n.id
		WHERE n.tenant_id=$1 AND above.id = ANY($2) GROUP BY above.id`,
		[]any{tenantID, nodes}, []any{&id, &below, &boards}, func() {
			out.NodesBelow[id], out.BoardsBelow[id] = below, boards
			below, boards = nil, nil
		})
	return out, err
}
