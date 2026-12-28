package postgres

import (
	"context"
	"encoding/json"
	"time"

	appnotification "github.com/kanbanos/platform/internal/application/notification"
	dautomation "github.com/kanbanos/platform/internal/domain/automation"
)

// Automation alert persistence: a queue like those of email and webhooks.

func (r *NotificationRepo) CreateAlertDeliveries(ctx context.Context, deliveries []dautomation.AlertDelivery) error {
	db := r.store.db(ctx)
	for _, d := range deliveries {
		_, err := db.Exec(ctx, `
			INSERT INTO automation_alert_deliveries
				(id, tenant_id, automation_id, run_id, channel, recipient, alert, max_attempts, next_attempt_at, created_at, updated_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$9,$9)`,
			d.ID, d.Alert.TenantID, d.Alert.AutomationID, interfaceOrNilRun(d.Alert.RunID), d.Channel, d.Recipient,
			mustJSON(d.Alert), d.MaxAttempts, d.NextAttemptAt)
		if err != nil {
			return wrapQuery(err, "queue automation alert")
		}
	}
	return nil
}

// ClaimAlertDeliveries atomically leases due alerts (SKIP LOCKED) and joins
// what decides whether their rule sends now.
func (r *NotificationRepo) ClaimAlertDeliveries(ctx context.Context, now time.Time, limit int) ([]dautomation.AlertDelivery, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		WITH due AS (
			SELECT id FROM automation_alert_deliveries
			WHERE next_attempt_at <= $1 AND status IN ('pending','retrying','delivering')
			ORDER BY next_attempt_at
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE automation_alert_deliveries d
		SET status='delivering', next_attempt_at = $1 + interval '2 minutes', updated_at = $1
		FROM due, automation_definitions a
		LEFT JOIN automation_alert_state s ON s.automation_id = a.id
		WHERE d.id = due.id AND a.id = d.automation_id
		RETURNING d.id, d.channel, d.recipient, d.alert, d.attempts, d.max_attempts, d.next_attempt_at,
			a.execution_policy->'quiet_hours', s.muted_until`, now, limit)
	if err != nil {
		return nil, wrapQuery(err, "claim automation alerts")
	}
	defer rows.Close()
	var out []dautomation.AlertDelivery
	for rows.Next() {
		var d dautomation.AlertDelivery
		var alert, quiet []byte
		if err := rows.Scan(&d.ID, &d.Channel, &d.Recipient, &alert, &d.Attempts, &d.MaxAttempts, &d.NextAttemptAt,
			&quiet, &d.MutedUntil); err != nil {
			return nil, wrapQuery(err, "automation alert row")
		}
		if err := json.Unmarshal(alert, &d.Alert); err != nil {
			return nil, wrapQuery(err, "automation alert row")
		}
		if quiet != nil {
			_ = json.Unmarshal(quiet, &d.Quiet) // invalid ones are not quiet, see QuietHours.Contains
		}
		out = append(out, d)
	}
	return out, wrapQuery(rows.Err(), "automation alert row")
}

func (r *NotificationRepo) CompleteAlertDelivery(ctx context.Context, d *dautomation.AlertDelivery, result appnotification.AlertResult) (bool, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE automation_alert_deliveries
		SET status=$3, attempts=$4, next_attempt_at=$5, last_error=$6, updated_at=now()
		WHERE id=$1 AND status='delivering' AND next_attempt_at=$2`,
		d.ID, d.NextAttemptAt, result.Status, result.Attempts, result.NextAttemptAt, result.LastError)
	if err != nil {
		return false, wrapQuery(err, "complete automation alert")
	}
	return ct.RowsAffected() > 0, nil
}
