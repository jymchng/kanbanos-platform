package postgres

import (
	"context"

	"github.com/kanbanos/platform/internal/shared/dbwait"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// InSteps runs fn in one transaction. Unlike in InTx, a statement or nested InTx
// that fails is undone on its own and fn may go on, as an event handler can (see
// ConsumeNext). Everything is undone when fn returns an error, and after a
// deadlock or when no further connection was available, since a new attempt is
// likely to succeed then.
func (s *Store) InSteps(ctx context.Context, fn func(ctx context.Context) error) error {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return wrapQuery(err, "begin steps")
	}
	defer conn.Release()
	tx, err := conn.Begin(ctx)
	if err != nil {
		return wrapQuery(err, "begin steps")
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SAVEPOINT "+eventSavepoint); err != nil {
		return wrapQuery(err, "begin steps")
	}
	var deadlock error
	ctx, wait := dbwait.Watch(ctx)
	if err := fn(context.WithValue(ctx, txKey{}, &eventTx{tx: tx, deadlock: &deadlock})); err != nil {
		return err
	}
	if deadlock != nil {
		return wrapQuery(deadlock, "steps")
	}
	if wait.TimedOut() {
		return apperrors.Unavailable("no database connection for the steps")
	}
	return wrapQuery(tx.Commit(ctx), "commit steps")
}
