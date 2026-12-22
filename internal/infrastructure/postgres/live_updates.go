package postgres

import (
	"context"
	"time"

	devent "github.com/kanbanos/platform/internal/domain/event"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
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
