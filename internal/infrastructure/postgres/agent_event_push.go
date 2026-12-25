package postgres

import (
	"context"
	"encoding/json"
	"time"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	devent "github.com/kanbanos/platform/internal/domain/event"
)

// AgentPushChannel is notified with a subscription id when that subscription
// has something new to push or its settings changed.
const AgentPushChannel = "kanbanos_agent_push"

var _ appagentevents.PushStore = (*AgentEventRepo)(nil)

// pushable is the condition under which a subscription s of identity i may be
// sent to.
const pushable = `s.delivery_type IS NOT NULL AND s.status='active'
                AND (s.expires_at IS NULL OR s.expires_at > now()) AND i.status='active'`

func (r *AgentEventRepo) notifyPush(ctx context.Context, subscriptionID string) error {
	_, err := r.store.db(ctx).Exec(ctx, `SELECT pg_notify('`+AgentPushChannel+`', $1)`, subscriptionID)
	return wrapQuery(err, "notify socket push")
}

// NotifyPushes wakes the pushers of all subscriptions with something to send
// from fromSeq on. The worker calls it once a batch of events starting there is
// marked published: before that PendingPushes holds the deliveries back.
func (r *AgentEventRepo) NotifyPushes(ctx context.Context, fromSeq int64) error {
	_, err := r.store.db(ctx).Exec(ctx, `
                SELECT pg_notify('`+AgentPushChannel+`', s.id::text)
                FROM agent_event_subscriptions s
                WHERE s.delivery_type IS NOT NULL AND EXISTS (
                        SELECT 1 FROM agent_event_deliveries d
                        WHERE d.subscription_id=s.id AND d.acked_at IS NULL AND d.event_seq >= $1)`, fromSeq)
	return wrapQuery(err, "notify socket pushes")
}

// setPushTarget sets or clears the target and starts a new generation, which
// ends any existing connection and invalidates its secret.
func (r *AgentEventRepo) setPushTarget(ctx context.Context, sub *devent.Subscription) error {
	var kind, path any
	target := sub.Delivery
	if target != nil {
		kind, path = target.Type, target.Path
	} else {
		target = &devent.DeliveryTarget{}
	}
	if err := r.store.db(ctx).QueryRow(ctx, `
                UPDATE agent_event_subscriptions SET
                        delivery_type=$3, delivery_path=$4,
                        delivery_generation=delivery_generation+1,
                        delivery_since=CASE WHEN $3::text IS NULL THEN NULL ELSE COALESCE(delivery_since, now()) END,
                        delivery_state=CASE WHEN $3::text IS NULL THEN '' ELSE 'pending' END,
                        delivery_connected_at=NULL, delivery_error='', delivery_failures=0,
                        delivery_next_attempt_at=NULL
                WHERE tenant_id=$1 AND id=$2 RETURNING delivery_generation`,
		sub.TenantID, sub.ID, kind, path).Scan(&target.Generation); err != nil {
		return wrapQuery(err, "set socket target")
	}
	return r.notifyPush(ctx, sub.ID)
}

// CountPushTargets counts an identity's subscriptions with a push target,
// leaving out exceptID.
func (r *AgentEventRepo) CountPushTargets(ctx context.Context, tenantID, identityID, exceptID string) (int, error) {
	var n int
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT count(*) FROM agent_event_subscriptions
                WHERE tenant_id=$1 AND identity_id=$2 AND id<>$3 AND delivery_type IS NOT NULL
                  AND (expires_at IS NULL OR expires_at > now())`,
		tenantID, identityID, exceptID).Scan(&n)
	return n, wrapQuery(err, "count socket targets")
}

// ClaimPushTargets leases due subscriptions nobody else holds.
func (r *AgentEventRepo) ClaimPushTargets(ctx context.Context, owner string, ttl time.Duration, limit int) ([]appagentevents.PushTarget, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                WITH due AS (
                        SELECT s.id, i.type AS identity_type
                        FROM agent_event_subscriptions s
                        JOIN identities i ON i.id=s.identity_id AND i.tenant_id=s.tenant_id
                        WHERE `+pushable+`
                          AND (s.delivery_next_attempt_at IS NULL OR s.delivery_next_attempt_at <= now())
                          AND (s.delivery_lease_until IS NULL OR s.delivery_lease_until < now())
                        ORDER BY s.delivery_next_attempt_at NULLS FIRST
                        LIMIT $3
                        FOR UPDATE OF s SKIP LOCKED)
                UPDATE agent_event_subscriptions s
                SET delivery_lease_owner=$1, delivery_lease_until=now()+$2::float8*interval '1 second'
                FROM due WHERE s.id=due.id
                RETURNING s.id, s.tenant_id, s.identity_id, due.identity_type, s.delivery_path, s.delivery_generation, s.delivery_failures`,
		owner, ttl.Seconds(), limit)
	if err != nil {
		return nil, wrapQuery(err, "claim socket subscriptions")
	}
	defer rows.Close()
	var out []appagentevents.PushTarget
	for rows.Next() {
		var t appagentevents.PushTarget
		if err := rows.Scan(&t.SubscriptionID, &t.TenantID, &t.IdentityID, &t.IdentityType, &t.Path, &t.Generation, &t.Failures); err != nil {
			return nil, wrapQuery(err, "claim socket subscription")
		}
		out = append(out, t)
	}
	return out, wrapQuery(rows.Err(), "claim socket subscriptions")
}

// PushAllowed reports whether owner may still send to the target.
func (r *AgentEventRepo) PushAllowed(ctx context.Context, t appagentevents.PushTarget, owner string) (bool, error) {
	var ok bool
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT EXISTS (
                        SELECT 1 FROM agent_event_subscriptions s
                        JOIN identities i ON i.id=s.identity_id AND i.tenant_id=s.tenant_id
                        WHERE s.id=$1 AND s.tenant_id=$4 AND s.delivery_generation=$2
                          AND s.delivery_lease_owner=$3 AND s.delivery_lease_until > now()
                          AND `+pushable+`)`,
		t.SubscriptionID, t.Generation, owner, t.TenantID).Scan(&ok)
	return ok, wrapQuery(err, "check socket subscription")
}

// RenewPushLease extends the lease if owner still has it.
func (r *AgentEventRepo) RenewPushLease(ctx context.Context, t appagentevents.PushTarget, owner string, ttl time.Duration) error {
	_, err := r.store.db(ctx).Exec(ctx, `
                UPDATE agent_event_subscriptions SET delivery_lease_until=now()+$3::float8*interval '1 second'
                WHERE id=$1 AND delivery_lease_owner=$2 AND tenant_id=$4`, t.SubscriptionID, owner, ttl.Seconds(), t.TenantID)
	return wrapQuery(err, "renew socket lease")
}

// MarkPushConnected records a completed handshake.
func (r *AgentEventRepo) MarkPushConnected(ctx context.Context, t appagentevents.PushTarget, owner string) error {
	_, err := r.store.db(ctx).Exec(ctx, `
                UPDATE agent_event_subscriptions
                SET delivery_state='connected', delivery_connected_at=now(), delivery_error=''
                WHERE id=$1 AND delivery_lease_owner=$2 AND delivery_generation=$3 AND tenant_id=$4`,
		t.SubscriptionID, owner, t.Generation, t.TenantID)
	return wrapQuery(err, "mark socket connected")
}

// ReleasePushLease gives the lease up and, unless the target changed in the
// meantime, records how the connection ended.
func (r *AgentEventRepo) ReleasePushLease(ctx context.Context, t appagentevents.PushTarget, owner string, end appagentevents.PushRelease) error {
	db := r.store.db(ctx)
	if _, err := db.Exec(ctx, `
                UPDATE agent_event_subscriptions
                SET delivery_state=$4, delivery_error=$5, delivery_failures=$6,
                    delivery_next_attempt_at=CASE WHEN $7::float8 > 0 THEN now()+$7::float8*interval '1 second' END
                WHERE id=$1 AND delivery_lease_owner=$2 AND delivery_generation=$3 AND tenant_id=$8`,
		t.SubscriptionID, owner, t.Generation, end.State, end.LastError, end.Failures, end.RetryAfter.Seconds(), t.TenantID); err != nil {
		return wrapQuery(err, "record socket state")
	}
	_, err := db.Exec(ctx, `
                UPDATE agent_event_subscriptions SET delivery_lease_owner=NULL, delivery_lease_until=NULL
                WHERE id=$1 AND delivery_lease_owner=$2 AND tenant_id=$3`, t.SubscriptionID, owner, t.TenantID)
	return wrapQuery(err, "release socket lease")
}

// uuidOrNull converts text that may not be a UUID.
func uuidOrNull(expr string) string {
	return `CASE WHEN ` + expr + ` ~* '^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$' THEN (` + expr + `)::uuid END`
}

// PendingPushes returns the unacknowledged deliveries in sequence order with
// the task or board each event concerns.
//
// With several workers a later batch of events can commit before an earlier
// one; deliveries behind an event that is still being consumed are held back
// so that the order stays right.
func (r *AgentEventRepo) PendingPushes(ctx context.Context, t appagentevents.PushTarget, exclude []string, limit int) ([]appagentevents.PendingPush, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
                SELECT `+deliveryColsD+`,
                       ref.task_id, ref.board_id,
                       t.id IS NOT NULL, t.node_id::text, t.board_id::text, t.assignee_ids,
                       COALESCE(t.creator_id,''), COALESCE(t.state_key,''), COALESCE(t.type_key,''), COALESCE(t.workspace_id::text,''),
                       b.workspace_id::text
                FROM agent_event_subscriptions s
                JOIN agent_event_deliveries d ON d.subscription_id=s.id
                LEFT JOIN agent_executions e ON d.aggregate_type='agent_execution' AND e.tenant_id=d.tenant_id
                        AND e.id=`+uuidOrNull("d.aggregate_id")+`
                CROSS JOIN LATERAL (SELECT
                        CASE d.aggregate_type WHEN 'task' THEN d.aggregate_id
                             ELSE COALESCE(e.task_id::text, d.payload->>'task_id', '') END AS task_id,
                        CASE d.aggregate_type WHEN 'board' THEN d.aggregate_id
                             ELSE COALESCE(d.payload->>'board_id', '') END AS board_id) ref
                LEFT JOIN tasks t ON t.tenant_id=d.tenant_id AND t.id=`+uuidOrNull("ref.task_id")+`
                LEFT JOIN board_definitions b ON b.tenant_id=d.tenant_id AND b.id=`+uuidOrNull("ref.board_id")+`
                WHERE s.id=$1 AND s.tenant_id=$4 AND d.acked_at IS NULL
                  AND (d.event_seq > s.cursor OR d.delivered_at >= s.delivery_since)
                  AND d.id <> ALL(COALESCE($2::text[], '{}')::uuid[])
                  AND d.event_seq < COALESCE((SELECT min(seq) FROM domain_events
                        WHERE published_at IS NULL AND tenant_id=s.tenant_id), 9223372036854775807)
                ORDER BY d.event_seq LIMIT $3`, t.SubscriptionID, exclude, limit, t.TenantID)
	if err != nil {
		return nil, wrapQuery(err, "pending socket deliveries")
	}
	defer rows.Close()
	var out []appagentevents.PendingPush
	for rows.Next() {
		var p appagentevents.PendingPush
		var task appagentevents.PushTask
		var hasTask bool
		var assignees []byte
		d := &p.Delivery
		if err := rows.Scan(&d.ID, &d.SubscriptionID, &d.TenantID, &d.EventSeq, &d.EventID,
			&d.EventType, &d.AggregateType, &d.AggregateID, &d.ActorType, &d.ActorID,
			&d.Payload, &d.OccurredAt, &d.DeliveredAt, &d.AckedAt,
			&p.TaskID, &p.BoardID, &hasTask, &task.NodeID, &task.BoardID, &assignees,
			&task.CreatorID, &task.StateKey, &task.TypeKey, &task.WorkspaceID, &p.BoardWorkspace); err != nil {
			return nil, wrapQuery(err, "pending socket delivery")
		}
		if hasTask {
			_ = json.Unmarshal(assignees, &task.AssigneeIDs)
			p.Task = &task
		}
		out = append(out, p)
	}
	return out, wrapQuery(rows.Err(), "pending socket deliveries")
}
