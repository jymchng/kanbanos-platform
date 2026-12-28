package postgres

import (
	"context"
	"fmt"
	"time"

	appagentevents "github.com/kanbanos/platform/internal/application/agentevents"
	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/clock"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// AgentEventRepo implements agent event subscription persistence: filters,
// cursors, replayable deliveries, acknowledgement and bounded retention.
type AgentEventRepo struct {
	store *Store
}

// NewAgentEventRepo constructs the repository.
func NewAgentEventRepo(store *Store) *AgentEventRepo { return &AgentEventRepo{store: store} }

const subscriptionCols = `id, tenant_id, identity_id, name, event_types, board_id::text, task_id::text, cursor, status, created_at, updated_at, expires_at,
                delivery_type, delivery_path, delivery_generation, delivery_connected_at, delivery_error,
                CASE WHEN delivery_state='connected' AND (delivery_lease_until IS NULL OR delivery_lease_until < now())
                     THEN 'retrying' ELSE delivery_state END`

// deliveryColsD qualifies every column with the alias d of the delivery table.
const deliveryColsD = `d.id, d.subscription_id, d.tenant_id, d.event_seq, d.event_id, d.event_type, d.aggregate_type, d.aggregate_id, d.actor_type, d.actor_id, d.payload, d.occurred_at, d.delivered_at, d.acked_at`

func scanSubscription(row pgxRow) (*devent.Subscription, error) {
	var sub devent.Subscription
	var types []byte
	var status string
	var deliveryType, deliveryPath *string
	var target devent.DeliveryTarget
	if err := row.Scan(&sub.ID, &sub.TenantID, &sub.IdentityID, &sub.Name, &types,
		&sub.BoardID, &sub.TaskID, &sub.Cursor, &status, &sub.CreatedAt, &sub.UpdatedAt, &sub.ExpiresAt,
		&deliveryType, &deliveryPath, &target.Generation, &target.ConnectedAt, &target.LastError, &target.State); err != nil {
		return nil, wrapQuery(err, "agent event subscription")
	}
	sub.EventTypes = scanStrings(types)
	sub.Status = devent.SubscriptionStatus(status)
	if deliveryType != nil && deliveryPath != nil {
		target.Type, target.Path = *deliveryType, *deliveryPath
		sub.Delivery = &target
	}
	return &sub, nil
}

func scanDelivery(row pgxRow) (*devent.Delivery, error) {
	var d devent.Delivery
	if err := row.Scan(&d.ID, &d.SubscriptionID, &d.TenantID, &d.EventSeq, &d.EventID,
		&d.EventType, &d.AggregateType, &d.AggregateID, &d.ActorType, &d.ActorID,
		&d.Payload, &d.OccurredAt, &d.DeliveredAt, &d.AckedAt); err != nil {
		return nil, wrapQuery(err, "agent event delivery")
	}
	return &d, nil
}

func (r *AgentEventRepo) CreateSubscription(ctx context.Context, sub *devent.Subscription, scope policy.ReadScope) error {
	return r.store.InTx(ctx, func(ctx context.Context) error {
		if err := r.insertSubscription(ctx, sub, scope); err != nil || sub.Delivery == nil {
			return err
		}
		return r.setPushTarget(ctx, sub)
	})
}

func (r *AgentEventRepo) insertSubscription(ctx context.Context, sub *devent.Subscription, scope policy.ReadScope) error {
	if err := r.store.requireReadable(ctx, sub.TenantID, scope,
		reference{aBoard, "board_id", sub.BoardID}, reference{aTask, "task_id", sub.TaskID}); err != nil {
		return err
	}
	_, err := r.store.db(ctx).Exec(ctx, `
                INSERT INTO agent_event_subscriptions
                        (id, tenant_id, identity_id, name, event_types, board_id, task_id, cursor, status, created_at, updated_at, expires_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		sub.ID, sub.TenantID, sub.IdentityID, sub.Name, jsonArray(mustJSON(sub.EventTypes)),
		interfaceOrNil(sub.BoardID), interfaceOrNil(sub.TaskID), sub.Cursor, sub.Status,
		sub.CreatedAt, sub.UpdatedAt, timePtr(sub.ExpiresAt))
	return wrapQuery(err, "create agent event subscription")
}

func (r *AgentEventRepo) GetSubscription(ctx context.Context, tenantID, subscriptionID string) (*devent.Subscription, error) {
	return scanSubscription(r.store.db(ctx).QueryRow(ctx,
		`SELECT `+subscriptionCols+` FROM agent_event_subscriptions WHERE tenant_id=$1 AND id=$2`,
		tenantID, subscriptionID))
}

func (r *AgentEventRepo) ListSubscriptions(ctx context.Context, tenantID, identityID string, page pagination.PageRequest) ([]devent.Subscription, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx,
		`SELECT count(*) FROM agent_event_subscriptions WHERE tenant_id=$1 AND identity_id=$2`,
		tenantID, identityID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count agent event subscriptions")
	}
	rows, err := db.Query(ctx, `SELECT `+subscriptionCols+`
                FROM agent_event_subscriptions WHERE tenant_id=$1 AND identity_id=$2
                ORDER BY created_at DESC LIMIT $3 OFFSET $4`,
		tenantID, identityID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list agent event subscriptions")
	}
	defer rows.Close()
	var out []devent.Subscription
	for rows.Next() {
		sub, err := scanSubscription(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *sub)
	}
	return out, total, wrapQuery(rows.Err(), "list agent event subscriptions")
}

func (r *AgentEventRepo) UpdateSubscription(ctx context.Context, sub *devent.Subscription, change appagentevents.SubscriptionChange, scope policy.ReadScope) error {
	return r.store.InTx(ctx, func(ctx context.Context) error {
		// A filter that stays may name a board or task that is gone.
		var refs []reference
		if change.Board {
			refs = append(refs, reference{aBoard, "board_id", sub.BoardID})
		}
		if change.Task {
			refs = append(refs, reference{aTask, "task_id", sub.TaskID})
		}
		if err := r.store.requireReadable(ctx, sub.TenantID, scope, refs...); err != nil {
			return err
		}
		if err := r.updateSubscription(ctx, sub, change.Cursor); err != nil {
			return err
		}
		if change.Delivery {
			return r.setPushTarget(ctx, sub)
		}
		return r.notifyPush(ctx, sub.ID)
	})
}

func (r *AgentEventRepo) updateSubscription(ctx context.Context, sub *devent.Subscription, setCursor bool) error {
	ct, err := r.store.db(ctx).Exec(ctx, `
                UPDATE agent_event_subscriptions SET
                        name=$3, event_types=$4, board_id=$5, task_id=$6,
                        cursor=CASE WHEN $11 THEN $7 ELSE cursor END,
                        delivery_since=CASE WHEN $11 AND delivery_since IS NOT NULL THEN now() ELSE delivery_since END,
                        status=$8, updated_at=$9, expires_at=$10
                WHERE tenant_id=$1 AND id=$2`,
		sub.TenantID, sub.ID, sub.Name, jsonArray(mustJSON(sub.EventTypes)),
		interfaceOrNil(sub.BoardID), interfaceOrNil(sub.TaskID), sub.Cursor, sub.Status,
		sub.UpdatedAt, timePtr(sub.ExpiresAt), setCursor)
	if err != nil {
		return wrapQuery(err, "update agent event subscription")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("subscription")
	}
	return nil
}

func (r *AgentEventRepo) DeleteSubscription(ctx context.Context, tenantID, subscriptionID, identityID string) error {
	ct, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM agent_event_subscriptions WHERE tenant_id=$1 AND id=$2 AND identity_id=$3`,
		tenantID, subscriptionID, identityID)
	if err != nil {
		return wrapQuery(err, "delete agent event subscription")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("subscription")
	}
	return r.notifyPush(ctx, subscriptionID)
}

// LatestEventSeq is the tenant's newest outbox sequence; a new subscription
// starts here so lag counts only events after registration.
func (r *AgentEventRepo) LatestEventSeq(ctx context.Context, tenantID string) (int64, error) {
	var seq int64
	err := r.store.db(ctx).QueryRow(ctx,
		`SELECT COALESCE(MAX(seq),0) FROM domain_events WHERE tenant_id=$1`, tenantID).Scan(&seq)
	return seq, wrapQuery(err, "latest event seq")
}

func (r *AgentEventRepo) ListDeliveries(ctx context.Context, tenantID, subscriptionID string, cursor int64, scope policy.ReadScope, limit int) ([]devent.Delivery, error) {
	args := []any{tenantID, subscriptionID, cursor, limit}
	rows, err := r.store.db(ctx).Query(ctx, `SELECT `+readableDeliveryCols(scope, &args)+`
                FROM agent_event_deliveries d
                WHERE d.tenant_id=$1 AND d.subscription_id=$2 AND d.event_seq > $3`+readableDeliveries(scope, &args)+`
                ORDER BY d.event_seq ASC LIMIT $4`, args...)
	if err != nil {
		return nil, wrapQuery(err, "list agent event deliveries")
	}
	defer rows.Close()
	out := []devent.Delivery{}
	for rows.Next() {
		d, err := scanDelivery(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, wrapQuery(rows.Err(), "list agent event deliveries")
}

// AckDelivery acknowledges a delivery owned by identityID and advances the
// subscription cursor. Acking twice is idempotent.
func (r *AgentEventRepo) AckDelivery(ctx context.Context, tenantID, identityID, deliveryID string, scope policy.ReadScope) (*devent.Delivery, error) {
	args := []any{deliveryID, tenantID, identityID}
	cols, readable := readableDeliveryCols(scope, &args), readableDeliveries(scope, &args)
	var out *devent.Delivery
	err := r.store.InTx(ctx, func(txCtx context.Context) error {
		db := r.store.db(txCtx)
		d, err := scanDelivery(db.QueryRow(txCtx, `
                        UPDATE agent_event_deliveries d SET acked_at=now()
                        FROM agent_event_subscriptions s
                        WHERE d.id=$1 AND d.tenant_id=$2 AND s.id=d.subscription_id
                          AND s.identity_id=$3 AND d.acked_at IS NULL`+readable+`
                        RETURNING `+cols, args...))
		if err != nil {
			if !isNotFound(err) {
				return err
			}
			// Already acknowledged (or raced): return it if the caller owns it.
			d, err = scanDelivery(db.QueryRow(txCtx, `SELECT `+cols+`
                                FROM agent_event_deliveries d
                                JOIN agent_event_subscriptions s ON s.id=d.subscription_id
                                WHERE d.id=$1 AND d.tenant_id=$2 AND s.identity_id=$3`+readable, args...))
			if err != nil {
				return err
			}
		}
		if _, err := db.Exec(txCtx, `
                        UPDATE agent_event_subscriptions
                        SET cursor=GREATEST(cursor,$3), updated_at=now()
                        WHERE tenant_id=$1 AND id=$2`, tenantID, d.SubscriptionID, d.EventSeq); err != nil {
			return wrapQuery(err, "advance subscription cursor")
		}
		out = d
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SubscriptionStats returns unacked deliveries and lag (newest delivery
// sequence minus the acknowledged cursor).
func (r *AgentEventRepo) SubscriptionStats(ctx context.Context, tenantID, subscriptionID string, scope policy.ReadScope) (int64, int64, error) {
	args := []any{tenantID, subscriptionID}
	var cursor, newest, pending int64
	err := r.store.db(ctx).QueryRow(ctx, `
                SELECT s.cursor, COALESCE(MAX(d.event_seq),0),
                       COUNT(d.id) FILTER (WHERE d.acked_at IS NULL)
                FROM agent_event_subscriptions s
                LEFT JOIN agent_event_deliveries d ON d.subscription_id=s.id`+readableDeliveries(scope, &args)+`
                WHERE s.tenant_id=$1 AND s.id=$2
                GROUP BY s.cursor`, args...).Scan(&cursor, &newest, &pending)
	if err != nil {
		return 0, 0, wrapQuery(err, "subscription stats")
	}
	lag := newest - cursor
	if lag < 0 {
		lag = 0
	}
	return pending, lag, nil
}

// FanOut inserts one delivery per matching active subscription. In the worker
// it joins the event's transaction; repeating it keeps existing deliveries.
func (r *AgentEventRepo) FanOut(ctx context.Context, evt devent.Event) (int, error) {
	db := r.store.db(ctx)
	boardID := ""
	if evt.AggregateType == "task" {
		_ = db.QueryRow(ctx, `SELECT COALESCE(board_id::text,'') FROM tasks WHERE tenant_id=$1 AND id=$2`,
			evt.TenantID, evt.AggregateID).Scan(&boardID)
	}
	rows, err := db.Query(ctx, `SELECT `+subscriptionCols+`
                FROM agent_event_subscriptions
                WHERE tenant_id=$1 AND status='active'
                  AND (expires_at IS NULL OR expires_at > now())`, evt.TenantID)
	if err != nil {
		return 0, wrapQuery(err, "fan out agent events")
	}
	var candidates []devent.Subscription
	for rows.Next() {
		sub, err := scanSubscription(rows)
		if err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, *sub)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, wrapQuery(err, "agent event rows")
	}

	now := clock.Now()
	delivered := 0
	for _, sub := range candidates {
		if !sub.Matches(evt, boardID, now) {
			continue
		}
		ct, err := db.Exec(ctx, `
                        INSERT INTO agent_event_deliveries
                                (id, subscription_id, tenant_id, event_seq, event_id, event_type,
                                 aggregate_type, aggregate_id, actor_type, actor_id, payload,
                                 occurred_at, delivered_at)
                        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
                        ON CONFLICT (subscription_id, event_seq) DO NOTHING`,
			id.NewID(), sub.ID, evt.TenantID, evt.Seq, evt.ID, evt.Type,
			evt.AggregateType, evt.AggregateID, evt.ActorType, evt.ActorID,
			jsonOrObject(evt.Payload), evt.OccurredAt, now)
		if err != nil {
			return delivered, wrapQuery(err, "insert agent event delivery")
		}
		if ct.RowsAffected() == 0 {
			continue
		}
		delivered++
		if !evt.Late {
			continue
		}
		// An agent that has acknowledged later events would never see this one.
		// It gets those again too: delivery is at least once.
		if _, err := db.Exec(ctx, `UPDATE agent_event_subscriptions SET cursor=$2
			WHERE id=$1 AND cursor >= $3 AND created_at <= $4`, sub.ID, evt.Seq-1, evt.Seq, evt.OccurredAt); err != nil {
			return delivered, wrapQuery(err, "rewind subscription cursor")
		}
	}
	if evt.Late && delivered > 0 {
		return delivered, r.NotifyPushes(ctx, evt.Seq)
	}
	return delivered, nil
}

// PruneExpiredSubscriptions drops subscriptions past expires_at; deliveries
// cascade with them.
func (r *AgentEventRepo) PruneExpiredSubscriptions(ctx context.Context) (int64, error) {
	ct, err := r.store.db(ctx).Exec(ctx,
		`DELETE FROM agent_event_subscriptions WHERE expires_at IS NOT NULL AND expires_at <= now()`)
	if err != nil {
		return 0, wrapQuery(err, "prune expired subscriptions")
	}
	return ct.RowsAffected(), nil
}

// PruneDeliveries bounds storage by age and per-subscription count.
func (r *AgentEventRepo) PruneDeliveries(ctx context.Context, retain time.Duration, maxPerSubscription int) (int64, error) {
	db := r.store.db(ctx)
	var removed int64
	if retain > 0 {
		ct, err := db.Exec(ctx,
			`DELETE FROM agent_event_deliveries WHERE delivered_at < now() - $1::interval`,
			fmt.Sprintf("%d seconds", int(retain.Seconds())))
		if err != nil {
			return 0, wrapQuery(err, "prune agent deliveries by age")
		}
		removed += ct.RowsAffected()
	}
	if maxPerSubscription > 0 {
		ct, err := db.Exec(ctx, `
                        DELETE FROM agent_event_deliveries d
                        USING (
                                SELECT id FROM (
                                        SELECT id, row_number() OVER (
                                                PARTITION BY subscription_id ORDER BY event_seq DESC
                                        ) AS rn
                                        FROM agent_event_deliveries
                                ) ranked WHERE ranked.rn > $1
                        ) old
                        WHERE d.id = old.id`, maxPerSubscription)
		if err != nil {
			return removed, wrapQuery(err, "prune agent deliveries by count")
		}
		removed += ct.RowsAffected()
	}
	return removed, nil
}

// isNotFound reports whether err is an application not-found error.
func isNotFound(err error) bool {
	return err != nil && apperrors.Is(err, apperrors.CodeNotFound)
}
