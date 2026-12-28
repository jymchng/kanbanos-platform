package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// TaskVersionRepo projects a task's version timeline from the transactional
// domain events (the same outbox rows the worker dispatches). Reading events
// instead of a separate audit table keeps the timeline exactly as complete as
// the writes that produced it.
type TaskVersionRepo struct {
	store *Store
}

func NewTaskVersionRepo(store *Store) *TaskVersionRepo { return &TaskVersionRepo{store: store} }

// aggregate_id is text, so the task id is passed as text; tenant_id is a uuid.
const versionEventsWhere = `
        WHERE tenant_id=$1::uuid AND aggregate_type='task' AND aggregate_id=$2`

const versionEventsSelect = `
        SELECT id::text, type, actor_type, actor_id, payload, occurred_at
        FROM domain_events` + versionEventsWhere

// LatestVersion returns the newest event for the task, which is the change
// that won the optimistic-concurrency race.
func (r *TaskVersionRepo) LatestVersion(ctx context.Context, tenantID, taskID string) (*dtask.VersionEntry, error) {
	row := r.store.db(ctx).QueryRow(ctx, versionEventsSelect+`
        ORDER BY occurred_at DESC, seq DESC LIMIT 1`, tenantID, taskID)
	entry, err := scanVersionEntry(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil
		}
		return nil, wrapQuery(err, "latest task version")
	}
	return entry, nil
}

// ListVersions returns one newest-first page of the task's event timeline.
func (r *TaskVersionRepo) ListVersions(ctx context.Context, tenantID, taskID string, page pagination.PageRequest) ([]dtask.VersionEntry, int64, error) {
	db := r.store.db(ctx)
	var total int64
	if err := db.QueryRow(ctx, `SELECT count(*) FROM domain_events`+versionEventsWhere,
		tenantID, taskID).Scan(&total); err != nil {
		return nil, 0, wrapQuery(err, "count task versions")
	}
	rows, err := db.Query(ctx, versionEventsSelect+`
        ORDER BY occurred_at DESC, seq DESC LIMIT $3 OFFSET $4`,
		tenantID, taskID, page.Limit, page.Offset)
	if err != nil {
		return nil, 0, wrapQuery(err, "list task versions")
	}
	defer rows.Close()
	out := []dtask.VersionEntry{}
	for rows.Next() {
		entry, err := scanVersionEntry(rows)
		if err != nil {
			return nil, 0, wrapQuery(err, "task version row")
		}
		out = append(out, *entry)
	}
	return out, total, wrapQuery(rows.Err(), "task version row")
}

// versionPayload is the subset of an event payload the timeline understands.
type versionPayload struct {
	Version       int      `json:"version"`
	ChangedFields []string `json:"changed_fields"`
}

// fallbackFields maps well-known event types to the fields they change when
// the payload predates changed_fields tracking.
var fallbackFields = map[string][]string{
	"task.created":      {"created"},
	"task.updated":      {"version"},
	"task.transitioned": {"state_key"},
	"task.assigned":     {"assignee_ids"},
	"task.claimed":      {"assignee_ids"},
	"task.released":     {"assignee_ids"},
	"task.cancelled":    {"cancelled_at"},
	"task.reopened":     {"state_key"},
	"task.restored":     {"archived_at"},
	"task.archived":     {"archived_at"},
}

func scanVersionEntry(row pgxRow) (*dtask.VersionEntry, error) {
	var entry dtask.VersionEntry
	var payload []byte
	var occurredAt time.Time
	if err := row.Scan(&entry.EventID, &entry.EventType, &entry.ActorType, &entry.ActorID,
		&payload, &occurredAt); err != nil {
		return nil, err
	}
	entry.OccurredAt = occurredAt
	entry.Payload = rawOrNull(payload)
	if len(payload) > 0 {
		var p versionPayload
		if err := json.Unmarshal(payload, &p); err == nil {
			entry.Version = p.Version
			entry.ChangedFields = p.ChangedFields
		}
	}
	if entry.ChangedFields == nil {
		entry.ChangedFields = fallbackFields[entry.EventType]
	}
	if entry.ChangedFields == nil {
		entry.ChangedFields = []string{}
	}
	return &entry, nil
}
