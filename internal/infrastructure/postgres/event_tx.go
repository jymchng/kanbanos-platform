package postgres

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	devent "github.com/kanbanos/platform/internal/domain/event"
	"github.com/kanbanos/platform/internal/shared/dbwait"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ConsumeNext claims an unpublished event, runs handler and marks the event
// published, all in one transaction. What the handler writes through its context
// therefore exists if and only if the event is published: a worker that stops
// halfway leaves nothing behind, and the next one starts the event afresh.
//
// It returns nil when no event can be claimed. An error with an event means that
// this event was not handled and stays unpublished; skip names events to leave
// alone for now.
//
// Within the handler, statements fail on their own as they would outside a
// transaction: one that fails is undone and the handler may go on. Nested InTx
// calls stay atomic, and InPart undoes several statements together. A deadlock is
// different, because running the event again is likely to succeed: it fails the
// whole event. So does a handler that asked for
// another connection and got none in time (an unavailable error), and one that
// returns an error.
//
// Only the oldest unpublished event of an aggregate can be claimed, so a card's
// events are handled in order. No worker waits for another: while that event is
// locked or skipped, the card's later ones are passed over.
func (s *Store) ConsumeNext(ctx context.Context, skip []int64, handler func(context.Context, devent.Event) error) (*devent.Event, error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, wrapQuery(err, "begin event")
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, wrapQuery(err, "begin event")
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if skip == nil {
		skip = []int64{} // NULL would match nothing
	}
	// OFFSET 0 keeps the inner query a lookup for each candidate. As a join,
	// PostgreSQL reads the whole backlog for every claim when its statistics are
	// old, which is usual for a table whose rows are unpublished only briefly.
	var evt devent.Event
	err = tx.QueryRow(ctx, `
		SELECT seq, id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at
		FROM domain_events e
		WHERE published_at IS NULL AND seq <> ALL($1)
		  AND NOT EXISTS (
			SELECT 1 FROM domain_events p
			WHERE p.published_at IS NULL AND p.seq < e.seq
			  AND p.tenant_id = e.tenant_id AND p.aggregate_type = e.aggregate_type AND p.aggregate_id = e.aggregate_id
			OFFSET 0)
		ORDER BY seq LIMIT 1
		FOR UPDATE OF e SKIP LOCKED`, skip).Scan(&evt.Seq, &evt.ID, &evt.TenantID, &evt.WorkspaceID, &evt.Type,
		&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.Payload, &evt.OccurredAt)
	if err == pgx.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, wrapQuery(err, "claim event")
	}

	if _, err := tx.Exec(ctx, "SAVEPOINT "+eventSavepoint); err != nil {
		return &evt, wrapQuery(err, "begin event handling")
	}
	var deadlock error
	ctx, wait := dbwait.Watch(ctx)
	handleErr := handler(context.WithValue(ctx, txKey{}, &eventTx{tx: tx, deadlock: &deadlock}), evt)
	if deadlock != nil {
		return &evt, wrapQuery(deadlock, "handle event")
	}
	if wait.TimedOut() {
		return &evt, apperrors.Unavailable("no database connection to handle the event")
	}
	if handleErr != nil {
		return &evt, wrapQuery(handleErr, "handle event")
	}
	if _, err := tx.Exec(ctx, `UPDATE domain_events SET published_at=now() WHERE seq=$1`, evt.Seq); err != nil {
		return &evt, wrapQuery(err, "mark event published")
	}
	if err := tx.Commit(ctx); err != nil {
		return &evt, wrapQuery(err, "commit event")
	}
	return &evt, nil
}

const eventSavepoint = "event_statement"

// eventTx is the ambient transaction of an event handler. PostgreSQL refuses
// every statement after a failed one until a rollback, but handlers log errors
// or record them (a failed automation run) and go on. So a savepoint always
// covers the next statement: it is moved forward after each write and rolled
// back to after each failure. Reads leave nothing to protect and cost nothing.
type eventTx struct {
	tx pgx.Tx
	// nested is set inside InTx, which succeeds or fails as a whole and so
	// needs no savepoint for each statement.
	nested bool
	// deadlock is the event's first deadlock. No statement runs after it.
	deadlock *error
	// part is set inside InPart.
	part *partState
}

// partState tells what InPart has to undo.
type partState struct {
	// wrote is set once the savepoint at the start of the part is covered by a
	// later one of the same name.
	wrote bool
}

// InPart runs fn within the transaction of ctx. When fn fails, everything it
// wrote is undone and the transaction can go on. Unlike in a nested InTx, a
// statement that fails within fn is undone on its own, so fn may go on too.
//
// It costs no statement unless fn fails: the savepoint that covers the next
// statement is where the part starts. The first write leaves it in place and
// sets another one on top instead of moving it forward.
func (s *Store) InPart(ctx context.Context, fn func(ctx context.Context) error) error {
	event, ok := ctx.Value(txKey{}).(*eventTx)
	if !ok || event.nested || event.part != nil {
		return s.InTx(ctx, fn)
	}
	part := *event
	part.part = &partState{}
	err := fn(context.WithValue(ctx, txKey{}, &part))
	if err == nil {
		return nil
	}
	undo := "ROLLBACK TO SAVEPOINT " + eventSavepoint
	if part.part.wrote {
		undo = "RELEASE SAVEPOINT " + eventSavepoint + "; " + undo
	}
	// If this fails the connection is lost, and the next statement reports it.
	_, _ = event.tx.Exec(ctx, undo)
	return err
}

func (t *eventTx) settle(ctx context.Context, sql string, err error) error {
	if err != nil {
		var pgErr *pgconn.PgError
		if asPgError(err, &pgErr) && pgErr.Code == deadlockDetected && *t.deadlock == nil {
			*t.deadlock = err
		}
		if !t.nested {
			// If this fails too the connection is lost, and so is the event's
			// transaction: marking it published reports the error.
			_, _ = t.tx.Exec(ctx, "ROLLBACK TO SAVEPOINT "+eventSavepoint)
		}
		return err
	}
	if t.nested || isPlainSelect(sql) {
		return nil
	}
	return t.keep(ctx)
}

const deadlockDetected = "40P01"

// keep makes everything done so far survive a later failure.
func (t *eventTx) keep(ctx context.Context) error {
	if t.part != nil && !t.part.wrote {
		_, err := t.tx.Exec(ctx, "SAVEPOINT "+eventSavepoint)
		t.part.wrote = err == nil
		return err
	}
	_, err := t.tx.Exec(ctx, "RELEASE SAVEPOINT "+eventSavepoint+"; SAVEPOINT "+eventSavepoint)
	return err
}

// isPlainSelect is false for WITH, which may write. A SELECT that has an effect
// (FOR UPDATE, pg_advisory_xact_lock, pg_notify) counts as plain, and a later
// failing statement undoes that effect. Handlers must put one inside InTx, where
// it holds until the end of that step, as it would without an event.
func isPlainSelect(sql string) bool {
	sql = strings.TrimSpace(sql)
	return len(sql) > 6 && strings.EqualFold(sql[:6], "select")
}

func (t *eventTx) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	if *t.deadlock != nil {
		return pgconn.CommandTag{}, *t.deadlock
	}
	tag, err := t.tx.Exec(ctx, sql, args...)
	return tag, t.settle(ctx, sql, err)
}

func (t *eventTx) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if *t.deadlock != nil {
		return nil, *t.deadlock
	}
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
	if t.nested {
		return fn(ctx)
	}
	if *t.deadlock != nil {
		return *t.deadlock
	}
	step, err := t.tx.Begin(ctx)
	if err != nil {
		return wrapQuery(err, "begin nested transaction")
	}
	defer func() { _ = step.Rollback(ctx) }()
	if err := fn(context.WithValue(ctx, txKey{}, &eventTx{tx: step, nested: true, deadlock: t.deadlock})); err != nil {
		return err
	}
	if err := step.Commit(ctx); err != nil {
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
