package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/domain/policy"
)

// The reads behind the WebSocket hub (transport/websocket.Source). They never
// touch published_at, which belongs to the worker.

// headWindow is how many sequence numbers below the newest EventHead checks.
const headWindow = 200

// EventHead returns the newest visible sequence number and the numbers just
// below it that are not visible, because their transaction rolled back or has
// not committed yet.
func (s *Store) EventHead(ctx context.Context) (head int64, missing []int64, err error) {
	rows, err := s.pool.Query(ctx, `
                SELECT seq FROM domain_events
                WHERE seq > (SELECT max(seq) FROM domain_events) - $1 ORDER BY seq DESC`, headWindow)
	if err != nil {
		return 0, nil, wrapQuery(err, "event head")
	}
	defer rows.Close()
	visible := map[int64]bool{}
	for rows.Next() {
		var seq int64
		if err := rows.Scan(&seq); err != nil {
			return 0, nil, wrapQuery(err, "event head row")
		}
		head = max(head, seq)
		visible[seq] = true
	}
	for seq := max(head-headWindow, 0) + 1; seq < head; seq++ {
		if !visible[seq] {
			missing = append(missing, seq)
		}
	}
	return head, missing, wrapQuery(rows.Err(), "event head")
}

// EventsAfter returns, in sequence order, up to limit events of all tenants
// above seq, plus those of missing that are visible by now. Payloads are not
// loaded.
func (s *Store) EventsAfter(ctx context.Context, seq int64, missing []int64, limit int) ([]devent.Event, error) {
	const cols = `seq, id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, occurred_at`
	rows, err := s.pool.Query(ctx, `
                SELECT `+cols+` FROM domain_events WHERE seq = ANY($2::bigint[])
                UNION ALL
                (SELECT `+cols+` FROM domain_events WHERE seq > $1 ORDER BY seq LIMIT $3)
                ORDER BY seq`, seq, missing, limit)
	if err != nil {
		return nil, wrapQuery(err, "tail events")
	}
	defer rows.Close()
	var out []devent.Event
	for rows.Next() {
		var evt devent.Event
		if err := rows.Scan(&evt.Seq, &evt.ID, &evt.TenantID, &evt.WorkspaceID, &evt.Type,
			&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.OccurredAt); err != nil {
			return nil, wrapQuery(err, "tail event row")
		}
		out = append(out, evt)
	}
	return out, wrapQuery(rows.Err(), "tail events")
}

// NotificationsFor returns, oldest first, up to limit notifications of the
// recipients created at or after since, without those in exclude.
func (s *Store) NotificationsFor(ctx context.Context, recipients []dnotification.Recipient, since time.Time, exclude []string, limit int) ([]dnotification.Notification, error) {
	tenantIDs := make([]string, len(recipients))
	identityIDs := make([]string, len(recipients))
	for i, r := range recipients {
		tenantIDs[i], identityIDs[i] = r.TenantID, r.IdentityID
	}
	rows, err := s.pool.Query(ctx, `
                SELECT n.id, n.tenant_id, n.recipient_id, n.channel, n.type, n.title, n.body,
                       n.resource_type, n.resource_id, n.read, n.read_at, n.created_at
                FROM unnest($1::uuid[], $2::uuid[]) AS r(tenant_id, recipient_id)
                JOIN notifications n ON n.tenant_id = r.tenant_id AND n.recipient_id = r.recipient_id
                WHERE n.created_at >= $3 AND NOT n.id = ANY($4::uuid[])
                ORDER BY n.created_at LIMIT $5`, tenantIDs, identityIDs, since, exclude, limit)
	if err != nil {
		return nil, wrapQuery(err, "tail notifications")
	}
	defer rows.Close()
	var out []dnotification.Notification
	for rows.Next() {
		var n dnotification.Notification
		if err := rows.Scan(&n.ID, &n.TenantID, &n.RecipientID, &n.Channel, &n.Type, &n.Title, &n.Body,
			&n.ResourceType, &n.ResourceID, &n.Read, &n.ReadAt, &n.CreatedAt); err != nil {
			return nil, wrapQuery(err, "tail notification row")
		}
		out = append(out, n)
	}
	return out, wrapQuery(rows.Err(), "tail notifications")
}

// ReadScopesChannel is notified, by triggers, when what somebody may read may
// have changed while a tenant limits reading.
const ReadScopesChannel = "kanbanos_read_scopes"

// EventPlaces returns, by sequence number, where the records of a tenant's
// events are now and where an event moved them from.
func (s *Store) EventPlaces(ctx context.Context, tenantID string, seqs []int64) (map[int64]policy.EventPlace, error) {
	rows, err := s.pool.Query(ctx, `
                SELECT d.seq,
                       CASE WHEN ref.task_id <> '' THEN 'task' WHEN ref.board_id <> '' THEN 'board'
                            WHEN d.aggregate_type='hierarchy_node' THEN 'hierarchy_node' ELSE '' END,
                       COALESCE(t.id, b.id, n.id) IS NOT NULL,
                       COALESCE(t.workspace_id, b.workspace_id, n.workspace_id)::text,
                       COALESCE(t.node_id, n.id)::text, COALESCE(t.board_id, b.id)::text,
                       d.payload ? 'old_board_id' OR d.payload ? 'old_parent_id',
                       COALESCE(d.payload->>'old_board_id', d.payload->>'old_parent_id')
                FROM domain_events d`+eventRef("d")+`
                LEFT JOIN tasks t ON t.tenant_id=d.tenant_id AND t.id=`+uuidOrNull("ref.task_id")+`
                LEFT JOIN board_definitions b ON ref.task_id='' AND b.tenant_id=d.tenant_id AND b.id=`+uuidOrNull("ref.board_id")+`
                LEFT JOIN hierarchy_nodes n ON d.aggregate_type='hierarchy_node' AND n.tenant_id=d.tenant_id AND n.id=`+uuidOrNull("d.aggregate_id")+`
                WHERE d.tenant_id=$1 AND d.seq = ANY($2::bigint[])`, tenantID, seqs)
	if err != nil {
		return nil, wrapQuery(err, "event places")
	}
	defer rows.Close()
	out := make(map[int64]policy.EventPlace, len(seqs))
	for rows.Next() {
		var seq int64
		var at policy.EventPlace
		var workspace, node, board, from *string
		if err := rows.Scan(&seq, &at.Type, &at.Found, &workspace, &node, &board, &at.Moved, &from); err != nil {
			return nil, wrapQuery(err, "event place row")
		}
		at.WorkspaceID, at.NodeID, at.BoardID, at.From = deref(workspace), deref(node), deref(board), deref(from)
		out[seq] = at
	}
	return out, wrapQuery(rows.Err(), "event places")
}

// ReadableNotifications returns those of a tenant's notifications that are
// about something in the scope.
func (s *Store) ReadableNotifications(ctx context.Context, tenantID string, scope policy.ReadScope, ids []string) ([]string, error) {
	args := []any{tenantID, ids}
	rows, err := s.pool.Query(ctx, `
                SELECT id::text FROM notifications WHERE tenant_id=$1 AND id = ANY($2::uuid[])`+
		readableResource(scope, "notifications", &args), args...)
	if err != nil {
		return nil, wrapQuery(err, "readable notifications")
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return out, wrapQuery(err, "readable notifications")
}
