package postgres

import (
	"context"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	dnotification "github.com/kanbanos/platform/internal/domain/notification"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Email delivery persistence (KOS-IMP-35). Like webhooks, deliveries are an
// outbox-shaped queue: rows are enqueued in the event-outbox transaction and
// drained by the worker outside any transaction.

func (r *NotificationRepo) CreateEmailDeliveries(ctx context.Context, deliveries []dnotification.EmailDelivery) error {
	db := r.store.db(ctx)
	for _, d := range deliveries {
		_, err := db.Exec(ctx, `
			INSERT INTO email_deliveries
				(id, tenant_id, recipient_id, to_address, event_type, subject, text_body, html_body,
				 status, attempts, max_attempts, next_attempt_at, created_at, updated_at,
				 resource_type, resource_id)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
			ON CONFLICT (id) DO NOTHING`,
			d.ID, d.TenantID, d.RecipientID, d.ToAddress, d.EventType, d.Subject, d.TextBody, d.HTMLBody,
			d.Status, d.Attempts, d.MaxAttempts, d.NextAttemptAt, d.CreatedAt, d.UpdatedAt,
			d.ResourceType, d.ResourceID)
		if err != nil {
			return wrapQuery(err, "create email delivery")
		}
	}
	return nil
}

// ClaimEmailDeliveries atomically leases due deliveries (SKIP LOCKED). The
// lease moves next_attempt_at forward so a crashed worker's rows return to the
// queue on their own.
func (r *NotificationRepo) ClaimEmailDeliveries(ctx context.Context, now time.Time, limit int) ([]dnotification.EmailDelivery, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		WITH due AS (
			SELECT id FROM email_deliveries
			WHERE next_attempt_at <= $1
			  AND (status IN ('pending','retrying') OR (status = 'delivering' AND next_attempt_at <= $1))
			ORDER BY next_attempt_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE email_deliveries d
		SET status='delivering', next_attempt_at = $1 + interval '2 minutes', updated_at = $1
		FROM due
		WHERE d.id = due.id
		RETURNING d.id, d.tenant_id, d.recipient_id, d.to_address, d.event_type, d.subject,
			d.text_body, d.html_body, d.status, d.attempts, d.max_attempts, d.next_attempt_at,
			d.last_attempt_at, d.last_error, d.delivered_at, d.created_at, d.updated_at,
			d.resource_type, d.resource_id`,
		now, limit)
	if err != nil {
		return nil, wrapQuery(err, "claim email deliveries")
	}
	defer rows.Close()
	var out []dnotification.EmailDelivery
	for rows.Next() {
		var d dnotification.EmailDelivery
		if err := rows.Scan(&d.ID, &d.TenantID, &d.RecipientID, &d.ToAddress, &d.EventType, &d.Subject,
			&d.TextBody, &d.HTMLBody, &d.Status, &d.Attempts, &d.MaxAttempts, &d.NextAttemptAt,
			&d.LastAttemptAt, &d.LastError, &d.DeliveredAt, &d.CreatedAt, &d.UpdatedAt,
			&d.ResourceType, &d.ResourceID); err != nil {
			return nil, wrapQuery(err, "email delivery row")
		}
		out = append(out, d)
	}
	return out, wrapQuery(rows.Err(), "email delivery row")
}

func (r *NotificationRepo) CompleteEmailDelivery(ctx context.Context, id string, result appnotification.EmailAttemptResult) error {
	next := result.NextAttemptAt
	if next.IsZero() {
		next = time.Now().UTC()
	}
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE email_deliveries
		SET status=$2, attempts=$3, next_attempt_at=$4, last_error=$5, delivered_at=$6,
		    last_attempt_at=now(), updated_at=now()
		WHERE id=$1`,
		id, result.Status, result.Attempts, next, result.LastError, timePtr(result.DeliveredAt))
	if err != nil {
		return wrapQuery(err, "complete email delivery")
	}
	if ct.RowsAffected() == 0 {
		return errNotFound("email delivery")
	}
	return nil
}

const emailDeliveryColumns = `id, tenant_id, recipient_id, to_address, event_type, subject,
	text_body, html_body, status, attempts, max_attempts, next_attempt_at, last_attempt_at,
	last_error, delivered_at, created_at, updated_at, resource_type, resource_id`

func scanEmailDelivery(row pgxRow) (*dnotification.EmailDelivery, error) {
	var d dnotification.EmailDelivery
	if err := row.Scan(&d.ID, &d.TenantID, &d.RecipientID, &d.ToAddress, &d.EventType, &d.Subject,
		&d.TextBody, &d.HTMLBody, &d.Status, &d.Attempts, &d.MaxAttempts, &d.NextAttemptAt,
		&d.LastAttemptAt, &d.LastError, &d.DeliveredAt, &d.CreatedAt, &d.UpdatedAt,
		&d.ResourceType, &d.ResourceID); err != nil {
		return nil, wrapQuery(err, "email delivery")
	}
	return &d, nil
}

func (r *NotificationRepo) GetEmailDelivery(ctx context.Context, tenantID, deliveryID string, scope dpolicy.ReadScope) (*dnotification.EmailDelivery, error) {
	args := []any{tenantID, deliveryID}
	return scanEmailDelivery(r.store.db(ctx).QueryRow(ctx, `
		SELECT `+emailDeliveryColumns+`
		FROM email_deliveries WHERE tenant_id=$1 AND id=$2`+readableResource(scope, "email_deliveries", &args), args...))
}

func (r *NotificationRepo) ListEmailDeliveries(ctx context.Context, tenantID, recipientID string, scope dpolicy.ReadScope, page pagination.PageRequest) ([]dnotification.EmailDelivery, int64, error) {
	db := r.store.db(ctx)
	args := []any{tenantID, recipientID}
	where := `tenant_id=$1 AND recipient_id=$2` + readableResource(scope, "email_deliveries", &args)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM email_deliveries WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count email deliveries")
	}
	args = append(args, page.Limit, page.Offset)
	rows, err := db.Query(ctx, `
		SELECT `+emailDeliveryColumns+`
		FROM email_deliveries WHERE `+where+`
		ORDER BY created_at DESC LIMIT $`+itoaArg(len(args)-1)+` OFFSET $`+itoaArg(len(args)), args...)
	if err != nil {
		return nil, 0, wrapQuery(err, "list email deliveries")
	}
	defer rows.Close()
	out := []dnotification.EmailDelivery{}
	for rows.Next() {
		d, err := scanEmailDelivery(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, wrapQuery(rows.Err(), "list email deliveries")
}
