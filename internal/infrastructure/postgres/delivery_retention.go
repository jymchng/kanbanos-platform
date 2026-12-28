package postgres

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// DeliveryQueues are the tables that PruneDeliveries cleans.
var DeliveryQueues = []string{"email_deliveries", "webhook_deliveries", "automation_alert_deliveries"}

// PruneDeliveries deletes up to limit deliveries of one of the DeliveryQueues
// that were delivered, given up or cancelled before the given time. For such a
// row next_attempt_at is when it finished. Several workers can run it at once:
// each skips the rows that another one is deleting.
func (r *NotificationRepo) PruneDeliveries(ctx context.Context, queue string, before time.Time, limit int) (int64, error) {
	if !slices.Contains(DeliveryQueues, queue) {
		return 0, fmt.Errorf("%q is not a delivery queue", queue)
	}
	// One ordered index range per status: a plain IN makes PostgreSQL read the
	// whole table when nothing or only a small part of it is old.
	ct, err := r.store.db(ctx).Exec(ctx, `
		DELETE FROM `+queue+` WHERE id = ANY(ARRAY(
			SELECT old.id FROM unnest(ARRAY['delivered','dead_letter','cancelled']) finished,
			LATERAL (
				SELECT id FROM `+queue+`
				WHERE status = finished AND next_attempt_at < $1
				ORDER BY next_attempt_at LIMIT $2 FOR UPDATE SKIP LOCKED
			) old LIMIT $2))`, before, limit)
	if err != nil {
		return 0, wrapQuery(err, "prune "+queue)
	}
	return ct.RowsAffected(), nil
}
