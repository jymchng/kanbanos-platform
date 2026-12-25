package postgres

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	devent "github.com/kanbanos/platform/internal/domain/event"
)

// ConsumeNext claims the oldest unpublished event that no other worker holds,
// runs handler and marks the event published, all in one transaction. What the
// handler writes through its context therefore exists if and only if the event
// is published: a worker that stops halfway leaves nothing behind, and the
// next one starts the event afresh. It reports false when no event is waiting.
//
// Within the handler, statements fail on their own as they would outside a
// transaction: one that fails is undone and the handler may go on. Nested InTx
// calls stay atomic.
//
// Events of one aggregate are handled in sequence order: a worker that claims
// a later one waits for the worker that has the earlier one.
func (s *Store) ConsumeNext(ctx context.Context, handler func(context.Context, devent.Event)) (seq int64, ok bool, err error) {
	for {
		seq, ok, retry, err := s.consumeNext(ctx, handler)
		if err != nil || !retry {
			return seq, ok, err
		}
	}
}

func (s *Store) consumeNext(ctx context.Context, handler func(context.Context, devent.Event)) (seq int64, ok, retry bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, false, false, wrapQuery(err, "begin event")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var evt devent.Event
	err = tx.QueryRow(ctx, `
		SELECT seq, id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at
		FROM domain_events WHERE published_at IS NULL
		ORDER BY seq ASC LIMIT 1
		FOR UPDATE SKIP LOCKED`).Scan(&evt.Seq, &evt.ID, &evt.TenantID, &evt.WorkspaceID, &evt.Type,
		&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.Payload, &evt.OccurredAt)
	if err == pgx.ErrNoRows {
		return 0, false, false, nil
	}
	if err != nil {
		return 0, false, false, wrapQuery(err, "claim event")
	}
	// This waits only for workers holding a lower number, so it cannot
	// deadlock. A row is left when such a worker stopped: start over with it.
	tag, err := tx.Exec(ctx, `
		SELECT seq FROM domain_events
		WHERE published_at IS NULL AND seq < $1 AND tenant_id = $2 AND aggregate_type = $3 AND aggregate_id = $4
		ORDER BY seq FOR UPDATE`, evt.Seq, evt.TenantID, evt.AggregateType, evt.AggregateID)
	if err != nil {
		return 0, false, false, wrapQuery(err, "wait for earlier events")
	}
	if tag.RowsAffected() > 0 {
		return 0, false, true, nil
	}

	etx := &eventTx{tx: tx}
	if _, err := tx.Exec(ctx, "SAVEPOINT "+eventSavepoint); err != nil {
		return 0, false, false, wrapQuery(err, "begin event handling")
	}
	handler(context.WithValue(ctx, txKey{}, etx), evt)
	if _, err := tx.Exec(ctx, `UPDATE domain_events SET published_at=now() WHERE seq=$1`, evt.Seq); err != nil {
		return 0, false, false, wrapQuery(err, "mark event published")
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, false, false, wrapQuery(err, "commit event")
	}
	return evt.Seq, true, false, nil
}

const eventSavepoint = "event_statement"

// eventTx is the ambient transaction of an event handler. PostgreSQL refuses
// every statement after a failed one until a rollback, but handlers log errors
// or record them (a failed automation run) and go on. So a savepoint always
// covers the next statement: it is moved forward after each write and rolled
// back to after each failure. Reads leave nothing to protect and cost nothing.
type eventTx struct{ tx pgx.Tx }

func (t *eventTx) settle(ctx context.Context, sql string, err error) error {
	if err != nil {
		// If this fails too the connection is lost, and so is the event's
		// transaction: committing it reports the error.
		_, _ = t.tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+eventSavepoint)
		return err
	}
	if isPlainSelect(sql) {
		return nil
	}
	return t.keep(ctx)
}

// keep makes everything done so far survive a later failure.
func (t *eventTx) keep(ctx context.Context) error {
	_, err := t.tx.Exec(ctx, "RELEASE SAVEPOINT "+eventSavepoint+"; SAVEPOINT "+eventSavepoint)
	return err
}

// isPlainSelect is false for WITH, which may write.
func isPlainSelect(sql string) bool {
	sql = strings.TrimSpace(sql)
	return len(sql) > 6 && strings.EqualFold(sql[:6], "select")
}

func (t *eventTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	tag, err := t.tx.Exec(ctx, sql, args...)
	return tag, t.settle(ctx, sql, err)
}

func (t *eventTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	rows, err := t.tx.Query(ctx, sql, args...)
	if err != nil {
		return rows, t.settle(ctx, sql, err)
	}
	return &eventRows{Rows: rows, settle: func(err error) error { return t.settle(ctx, sql, err) }}, nil
}

func (t *eventTx) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	rows, err := t.Query(ctx, sql, args...)
	return eventRow{rows, err}
}

// inTx runs fn as one atomic step of the event.
func (t *eventTx) inTx(ctx context.Context, fn func(ctx context.Context) error) error {
	nested, err := t.tx.Begin(ctx)
	if err != nil {
		return wrapQuery(err, "begin nested transaction")
	}
	defer func() { _ = nested.Rollback(ctx) }()
	if err := fn(context.WithValue(ctx, txKey{}, nested)); err != nil {
		return err
	}
	if err := nested.Commit(ctx); err != nil {
		return wrapQuery(err, "commit nested transaction")
	}
	return wrapQuery(t.keep(ctx), "commit nested transaction")
}

// eventRows settles its statement once the rows are read or closed.
type eventRows struct {
	pgx.Rows
	settle  func(error) error
	settled bool
	err     error
}

func (r *eventRows) finish() {
	if !r.settled {
		r.settled = true
		r.err = r.settle(r.Rows.Err())
	}
}

func (r *eventRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.finish()
	return false
}

func (r *eventRows) Close() {
	r.Rows.Close()
	r.finish()
}

func (r *eventRows) Err() error {
	if r.settled {
		return r.err
	}
	return r.Rows.Err()
}

type eventRow struct {
	rows pgx.Rows
	err  error
}

func (r eventRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	defer r.rows.Close()
	if !r.rows.Next() {
		if err := r.rows.Err(); err != nil {
			return err
		}
		return pgx.ErrNoRows
	}
	if err := r.rows.Scan(dest...); err != nil {
		return err
	}
	r.rows.Close()
	return r.rows.Err()
}
