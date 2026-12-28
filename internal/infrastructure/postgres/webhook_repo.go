package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Webhook delivery persistence (KOS-IMP-19). Deliveries are an outbox-shaped
// queue: rows are enqueued in the event-outbox transaction and drained by the
// worker outside any transaction.

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// InTx runs fn in one transaction that the repository joins through ctx.
func (r *NotificationRepo) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InTx(ctx, fn)
}

func (r *NotificationRepo) CreateWebhookDeliveries(ctx context.Context, deliveries []dnotification.WebhookDelivery) error {
	db := r.store.db(ctx)
	for _, d := range deliveries {
		_, err := db.Exec(ctx, `
			INSERT INTO webhook_deliveries
				(id, tenant_id, endpoint_id, event_id, event_type, payload, status, attempts,
				 max_attempts, next_attempt_at, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
			ON CONFLICT (id) DO NOTHING`,
			d.ID, d.TenantID, d.EndpointID, d.EventID, d.EventType, jsonOrObject(d.Payload),
			d.Status, d.Attempts, d.MaxAttempts, d.NextAttemptAt, d.CreatedAt, d.UpdatedAt)
		if err != nil {
			return wrapQuery(err, "create webhook delivery")
		}
	}
	return nil
}

// ClaimWebhookDeliveries atomically leases due deliveries (SKIP LOCKED) and
// joins their endpoint so the caller can sign and target the request. A
// lease puts the row back in the queue if the worker dies mid-delivery.
func (r *NotificationRepo) ClaimWebhookDeliveries(ctx context.Context, now time.Time, limit int) ([]dnotification.WebhookDelivery, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		WITH due AS (
			SELECT d.id FROM webhook_deliveries d
			WHERE d.next_attempt_at <= $1
			  AND (d.status IN ('pending','retrying') OR (d.status = 'delivering' AND d.next_attempt_at <= $1))
			ORDER BY d.next_attempt_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE webhook_deliveries d
		SET status='delivering', next_attempt_at = $1 + interval '2 minutes', updated_at = $1
		FROM due, webhook_endpoints e
		WHERE d.id = due.id AND e.id = d.endpoint_id
		RETURNING d.id, d.tenant_id, d.endpoint_id, d.event_id, d.event_type, d.payload,
			d.status, d.attempts, d.max_attempts, d.next_attempt_at, d.last_attempt_at,
			d.response_status, d.response_body, d.last_error, d.delivered_at,
			d.created_at, d.updated_at, e.url, e.secret, e.active`,
		now, limit)
	if err != nil {
		return nil, wrapQuery(err, "claim webhook deliveries")
	}
	defer rows.Close()
	var out []dnotification.WebhookDelivery
	for rows.Next() {
		var d dnotification.WebhookDelivery
		var payload []byte
		if err := rows.Scan(&d.ID, &d.TenantID, &d.EndpointID, &d.EventID, &d.EventType, &payload,
			&d.Status, &d.Attempts, &d.MaxAttempts, &d.NextAttemptAt, &d.LastAttemptAt,
			&d.ResponseStatus, &d.ResponseBody, &d.LastError, &d.DeliveredAt,
			&d.CreatedAt, &d.UpdatedAt, &d.TargetURL, &d.Secret, &d.EndpointActive); err != nil {
			return nil, wrapQuery(err, "webhook delivery row")
		}
		d.Payload = payload
		out = append(out, d)
	}
	return out, wrapQuery(rows.Err(), "webhook delivery row")
}

func (r *NotificationRepo) CompleteWebhookDelivery(ctx context.Context, id string, result appnotification.WebhookAttemptResult) error {
	next := result.NextAttemptAt
	if next.IsZero() {
		next = time.Now().UTC()
	}
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE webhook_deliveries
		SET status=$2, attempts=$3, next_attempt_at=$4, response_status=$5,
		    response_body=$6, last_error=$7, delivered_at=$8,
		    last_attempt_at=now(), updated_at=now()
		WHERE id=$1`,
		id, result.Status, result.Attempts, next, result.ResponseStatus,
		result.ResponseBody, result.LastError, timePtr(result.DeliveredAt))
	if err != nil {
		return wrapQuery(err, "complete webhook delivery")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("webhook delivery")
	}
	return nil
}

const webhookDeliveryColumns = `id, tenant_id, endpoint_id, event_id, event_type, payload,
	status, attempts, max_attempts, next_attempt_at, last_attempt_at,
	response_status, response_body, last_error, delivered_at, created_at, updated_at`

func scanWebhookDelivery(row pgxRow) (*dnotification.WebhookDelivery, error) {
	var d dnotification.WebhookDelivery
	var payload []byte
	if err := row.Scan(&d.ID, &d.TenantID, &d.EndpointID, &d.EventID, &d.EventType, &payload,
		&d.Status, &d.Attempts, &d.MaxAttempts, &d.NextAttemptAt, &d.LastAttemptAt,
		&d.ResponseStatus, &d.ResponseBody, &d.LastError, &d.DeliveredAt,
		&d.CreatedAt, &d.UpdatedAt); err != nil {
		return nil, wrapQuery(err, "webhook delivery")
	}
	d.Payload = payload
	return &d, nil
}

func (r *NotificationRepo) GetWebhookDelivery(ctx context.Context, tenantID, deliveryID string) (*dnotification.WebhookDelivery, error) {
	row := r.store.db(ctx).QueryRow(ctx, `
		SELECT `+webhookDeliveryColumns+`
		FROM webhook_deliveries WHERE tenant_id=$1 AND id=$2`, tenantID, deliveryID)
	return scanWebhookDelivery(row)
}

func (r *NotificationRepo) ListWebhookDeliveries(ctx context.Context, tenantID, endpointID string, page pagination.PageRequest) ([]dnotification.WebhookDelivery, int64, error) {
	db := r.store.db(ctx)
	where := `tenant_id=$1`
	args := []any{tenantID}
	if endpointID != "" {
		args = append(args, endpointID)
		where += ` AND endpoint_id=$` + itoaArg(len(args))
	}
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM webhook_deliveries WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count webhook deliveries")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT `+webhookDeliveryColumns+`
		FROM webhook_deliveries WHERE `+where+`
		ORDER BY created_at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list webhook deliveries")
	}
	defer rows.Close()
	out := []dnotification.WebhookDelivery{}
	for rows.Next() {
		d, err := scanWebhookDelivery(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, wrapQuery(rows.Err(), "list webhook deliveries")
}
