package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

// EventStepRepo keeps the parts of events that the worker could not handle
// (application/eventsteps).
type EventStepRepo struct{ store *Store }

func NewEventStepRepo(store *Store) *EventStepRepo { return &EventStepRepo{store: store} }

func (r *EventStepRepo) InPart(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InPart(ctx, fn)
}

func (r *EventStepRepo) InSteps(ctx context.Context, fn func(ctx context.Context) error) error {
	return r.store.InSteps(ctx, fn)
}

func (r *EventStepRepo) MissingSchema(ctx context.Context) ([]string, error) {
	return r.store.MissingSchema(ctx)
}

func (r *EventStepRepo) KeepStepFailure(ctx context.Context, f devent.StepFailure, next time.Time, cause error) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		INSERT INTO event_step_failures (id, tenant_id, event_seq, event_type, step, part, attempts, next_attempt_at, last_error)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)
		ON CONFLICT (event_seq, step, part) DO NOTHING`,
		id.NewID(), f.Event.TenantID, f.Event.Seq, f.Event.Type, f.Step, f.Part, f.Attempts, next, shownError(cause))
	return wrapQuery(err, "keep a failed event step")
}

// ClaimStepFailure locks the row by writing it: after a plain SELECT ... FOR
// UPDATE, the next statement that fails would undo the lock (see isPlainSelect).
func (r *EventStepRepo) ClaimStepFailure(ctx context.Context, now time.Time) (*devent.StepFailure, error) {
	var f devent.StepFailure
	evt := &f.Event
	evt.Late = true
	err := r.store.db(ctx).QueryRow(ctx, `
		UPDATE event_step_failures f SET updated_at=$1
		FROM domain_events e
		WHERE e.seq = f.event_seq AND f.id = (
			SELECT id FROM event_step_failures
			WHERE status='retrying' AND next_attempt_at <= $1
			ORDER BY next_attempt_at, id LIMIT 1
			FOR UPDATE SKIP LOCKED)
		RETURNING f.id, f.step, f.part, f.attempts, e.seq, e.id, e.tenant_id, e.workspace_id, e.type,
			e.aggregate_type, e.aggregate_id, e.actor_type, e.actor_id, e.payload, e.occurred_at`, now).
		Scan(&f.ID, &f.Step, &f.Part, &f.Attempts, &evt.Seq, &evt.ID, &evt.TenantID, &evt.WorkspaceID, &evt.Type,
			&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.Payload, &evt.OccurredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapQuery(err, "claim a failed event step")
	}
	return &f, nil
}

// PostponeStepFailure changes nothing when another worker has tried the part
// since it was claimed.
func (r *EventStepRepo) PostponeStepFailure(ctx context.Context, f devent.StepFailure, next time.Time, givenUp bool, cause error) error {
	_, err := r.store.db(ctx).Exec(ctx, `
		UPDATE event_step_failures
		SET attempts=$2, next_attempt_at=$3, status=CASE WHEN $4 THEN 'given_up' ELSE 'retrying' END, last_error=$5, updated_at=now()
		WHERE id=$1 AND attempts=$2-1`, f.ID, f.Attempts, next, givenUp, shownError(cause))
	return wrapQuery(err, "postpone a failed event step")
}

func (r *EventStepRepo) DeleteStepFailure(ctx context.Context, failureID string) error {
	_, err := r.store.db(ctx).Exec(ctx, `DELETE FROM event_step_failures WHERE id=$1`, failureID)
	return wrapQuery(err, "finish a failed event step")
}

func (r *EventStepRepo) SumStepFailures(ctx context.Context, tenantID string) ([]devent.StepFailures, error) {
	rows, err := r.store.db(ctx).Query(ctx, `
		SELECT step, event_type, count(*) FILTER (WHERE status='given_up'), count(*) FILTER (WHERE status<>'given_up'),
			(array_agg(last_error ORDER BY updated_at DESC))[1], min(created_at), max(updated_at)
		FROM event_step_failures WHERE tenant_id=$1
		GROUP BY step, event_type ORDER BY 3 DESC, step, event_type`, tenantID)
	if err != nil {
		return nil, wrapQuery(err, "failed event steps")
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[devent.StepFailures])
	return out, wrapQuery(err, "failed event steps")
}

func (r *EventStepRepo) RestartStepFailures(ctx context.Context, tenantID, step, eventType string, now time.Time) (int64, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		UPDATE event_step_failures SET status='retrying', attempts=1, next_attempt_at=$4
		WHERE tenant_id=$1 AND status='given_up' AND ($2='' OR step=$2) AND ($3='' OR event_type=$3)`, tenantID, step, eventType, now)
	return ct.RowsAffected(), wrapQuery(err, "restart failed event steps")
}

func (r *EventStepRepo) DismissStepFailures(ctx context.Context, tenantID, step, eventType string) (int64, error) {
	ct, err := r.store.db(ctx).Exec(ctx, `
		DELETE FROM event_step_failures
		WHERE tenant_id=$1 AND status='given_up' AND ($2='' OR step=$2) AND ($3='' OR event_type=$3)`, tenantID, step, eventType)
	return ct.RowsAffected(), wrapQuery(err, "dismiss failed event steps")
}

// CountGivenUpSteps counts the parts of all tenants that wait for a person.
func (r *EventStepRepo) CountGivenUpSteps(ctx context.Context) (int64, error) {
	var n int64
	err := r.store.db(ctx).QueryRow(ctx, `SELECT count(*) FROM event_step_failures WHERE status='given_up'`).Scan(&n)
	return n, wrapQuery(err, "count failed event steps")
}

// shownError is what administrators read about a failure. A message can hold a
// title or somebody's data, usually quoted or after a colon, so it ends there.
// Only what PostgreSQL says about a missing table or column is shown in full.
// The complete error is in the worker's log.
func shownError(err error) string {
	text := "internal error, see the log of the worker"
	var pgErr *pgconn.PgError
	var appErr *apperrors.AppError
	switch {
	case errors.As(err, &pgErr) && (pgErr.Code == "42P01" || pgErr.Code == "42703"):
		text = "database: " + pgErr.Message
	case errors.As(err, &pgErr):
		text = "database: " + withoutValues(pgErr.Message) + " (" + pgErr.Code + ")"
	case errors.As(err, &appErr) && appErr.Code != apperrors.CodeInternal:
		text = withoutValues(appErr.Message)
	}
	text = strings.ToValidUTF8(text, "")
	if r := []rune(text); len(r) > 300 {
		text = string(r[:300]) + "…"
	}
	return text
}

func withoutValues(message string) string {
	if i := strings.IndexAny(message, "\"':"); i >= 0 {
		return strings.TrimSpace(message[:i]) + " …"
	}
	return message
}
