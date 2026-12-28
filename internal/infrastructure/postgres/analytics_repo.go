package postgres

import (
	"context"
	"time"

	appanalytics "github.com/kanbanos/platform/internal/application/analytics"
)

// AnalyticsRepo reads the task event stream that the analytics service replays.
type AnalyticsRepo struct {
	store *Store
}

func NewAnalyticsRepo(store *Store) *AnalyticsRepo { return &AnalyticsRepo{store: store} }

// TaskEvents returns the task lifecycle events for a tenant up to `until`. Each
// carries the state it names, and a completion the task's current number and
// title: a report reads the whole history, so it leaves the rest behind. The tenant+occurred_at
// index serves the range; events before the requested window are included
// because they determine each card's state at the window start.
func (r *AnalyticsRepo) TaskEvents(ctx context.Context, tenantID string, until time.Time) ([]appanalytics.TaskEvent, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT de.aggregate_id, de.type, de.occurred_at,
		       COALESCE(de.payload->>(CASE de.type WHEN 'task.transitioned' THEN 'to_state' ELSE 'state_key' END), ''),
		       CASE WHEN de.type = 'task.completed' THEN t.number ELSE 0 END,
		       CASE WHEN de.type = 'task.completed' THEN t.title ELSE '' END
		FROM domain_events de
		JOIN tasks t ON t.id::text = de.aggregate_id
		WHERE de.tenant_id = $1
		  AND de.aggregate_type = 'task'
		  AND de.occurred_at <= $2
		  AND de.type IN ('task.created','task.transitioned','task.claimed','task.completed','task.reopened')
		ORDER BY de.occurred_at ASC, de.seq ASC`, tenantID, until)
	if err != nil {
		return nil, wrapQuery(err, "analytics task events")
	}
	defer rows.Close()

	events := []appanalytics.TaskEvent{}
	for rows.Next() {
		var event appanalytics.TaskEvent
		if err := rows.Scan(&event.TaskID, &event.Type, &event.OccurredAt, &event.State, &event.Number, &event.Title); err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, wrapQuery(rows.Err(), "analytics task events")
}
