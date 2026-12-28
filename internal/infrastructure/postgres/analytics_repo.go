package postgres

import (
	"context"
	"time"

	appanalytics "github.com/kanbanos/platform/internal/application/analytics"
	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
)

// AnalyticsRepo reads card_state_changes and card_completions, which a trigger
// on domain_events keeps up to date (migration 000065).
type AnalyticsRepo struct {
	store *Store
}

func NewAnalyticsRepo(store *Store) *AnalyticsRepo { return &AnalyticsRepo{store: store} }

// StateChanges counts the changes of state up to `to` per UTC day. The day is
// written as in card_state_changes_day_stats, which lets the planner hash.
func (r *AnalyticsRepo) StateChanges(ctx context.Context, tenantID string, to time.Time) ([]appanalytics.StateChange, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT (changed_at AT TIME ZONE 'UTC')::date, COALESCE(from_state, ''), to_state, count(*)
		FROM card_state_changes
		WHERE tenant_id = $1 AND changed_at <= $2
		GROUP BY (changed_at AT TIME ZONE 'UTC')::date, from_state, to_state`, tenantID, to)
	if err != nil {
		return nil, wrapQuery(err, "analytics state changes")
	}
	defer rows.Close()

	changes := []appanalytics.StateChange{}
	for rows.Next() {
		var change appanalytics.StateChange
		if err := rows.Scan(&change.Day, &change.From, &change.To, &change.Cards); err != nil {
			return nil, err
		}
		changes = append(changes, change)
	}
	return changes, wrapQuery(rows.Err(), "analytics state changes")
}

// Completions returns the cards whose last completion up to `to` lies in the
// range and was not followed by a reopening, with their current number and title.
func (r *AnalyticsRepo) Completions(ctx context.Context, tenantID string, from, to time.Time) ([]danalytics.CardTiming, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT t.id, t.number, t.title, c.created_at, CASE WHEN c.started_at <= $3 THEN c.started_at END, c.completed_at
		FROM card_completions c
		JOIN tasks t ON t.id = c.task_id
		WHERE c.tenant_id = $1 AND c.completed_at BETWEEN $2 AND $3
		  AND (c.ended_at IS NULL OR c.ended_at > $3)
		ORDER BY c.completed_at DESC, t.number DESC`, tenantID, from, to)
	if err != nil {
		return nil, wrapQuery(err, "analytics completions")
	}
	defer rows.Close()

	cards := []danalytics.CardTiming{}
	for rows.Next() {
		var card danalytics.CardTiming
		if err := rows.Scan(&card.TaskID, &card.Number, &card.Title, &card.CreatedAt, &card.StartedAt, &card.CompletedAt); err != nil {
			return nil, err
		}
		cards = append(cards, card)
	}
	return cards, wrapQuery(rows.Err(), "analytics completions")
}
