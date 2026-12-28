package main

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
)

const defaultDeliveryRetention = 90 * 24 * time.Hour

// deliveryRetention parses DELIVERY_RETENTION; 0 keeps deliveries forever. A
// wrong value is an error rather than the default, because it decides what is
// deleted.
func deliveryRetention(raw string) (time.Duration, error) {
	if raw == "" {
		return defaultDeliveryRetention, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a duration such as 2160h (90 days), or 0 to keep everything", raw)
	}
	return d, nil
}

// pruneDeliveries deletes finished email, webhook and alert deliveries past
// their retention. It is bounded per run so the worker stays responsive; a
// larger backlog continues in the next run.
func pruneDeliveries(ctx context.Context, prune func(ctx context.Context, queue string, before time.Time, limit int) (int64, error), retain time.Duration, logger *slog.Logger) {
	if retain == 0 {
		return
	}
	const batch = 1000
	before := time.Now().UTC().Add(-retain)
	for _, queue := range postgres.DeliveryQueues {
		var deleted int64
		for range 10 {
			n, err := prune(ctx, queue, before, batch)
			if err != nil && ctx.Err() == nil {
				logger.Error("delivery cleanup failed", "table", queue, "error", err)
			}
			deleted += n
			if err != nil || n < batch {
				break
			}
		}
		if deleted > 0 {
			logger.Info("old deliveries deleted", "table", queue, "count", deleted, "finished_before", before)
		}
	}
}
