package postgres

import (
	"context"
	"log/slog"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kanbanos/platform/internal/shared/dbwait"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const defaultMaxConns = 20

// retryAfterSeconds is the hint given to callers that found the pool exhausted.
const retryAfterSeconds = 2

// waitingPool is a pgx pool that limits how long a caller waits for a
// connection. The limit covers only the wait, not the query that follows. The
// pgx pool is not embedded, so that nothing can wait without the limit.
type waitingPool struct {
	pool     *pgxpool.Pool
	limit    time.Duration // 0 waits as long as the caller's context allows
	timeouts atomic.Int64
}

// PoolStats adds the waits that hit the limit to pgx's counters.
type PoolStats struct {
	*pgxpool.Stat
	acquireTimeouts int64
}

// AcquireTimeouts is how many callers gave up waiting for a connection.
func (s PoolStats) AcquireTimeouts() int64 { return s.acquireTimeouts }

// OpenFromEnv connects with the pool settings DB_MAX_CONNS and
// DB_ACQUIRE_TIMEOUT. A DB_ACQUIRE_TIMEOUT of 0 removes the limit.
func OpenFromEnv(ctx context.Context, databaseURL string, defaultWait time.Duration, logger *slog.Logger) (*Store, error) {
	maxConns, wait := int32(defaultMaxConns), defaultWait
	if raw := os.Getenv("DB_MAX_CONNS"); raw != "" {
		if n, err := strconv.ParseInt(raw, 10, 32); err == nil && n > 0 {
			maxConns = int32(n)
		} else {
			logger.Warn("invalid DB_MAX_CONNS, using the default", "value", raw, "default", maxConns)
		}
	}
	if raw := os.Getenv("DB_ACQUIRE_TIMEOUT"); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
			wait = d
		} else {
			logger.Warn("invalid DB_ACQUIRE_TIMEOUT, using the default", "value", raw, "default", wait.String())
		}
	}
	store, err := New(ctx, databaseURL, func(cfg *pgxpool.Config) {
		cfg.MaxConns, cfg.MinConns = maxConns, min(cfg.MinConns, maxConns)
	})
	if err != nil {
		return nil, err
	}
	store.LimitWait(wait)
	return store, nil
}

// LimitWait bounds how long a caller waits for a connection. Call it before
// the store is used.
func (s *Store) LimitWait(limit time.Duration) { s.pool.limit = limit }

func (p *waitingPool) Close()                  { p.pool.Close() }
func (p *waitingPool) Stat() *pgxpool.Stat     { return p.pool.Stat() }
func (p *waitingPool) Config() *pgxpool.Config { return p.pool.Config() }

// Acquire returns a connection, or an unavailable error once the limit has
// passed.
func (p *waitingPool) Acquire(ctx context.Context) (*pgxpool.Conn, error) {
	if p.limit <= 0 {
		return p.pool.Acquire(ctx)
	}
	waitCtx, cancel := context.WithTimeout(ctx, p.limit)
	defer cancel()
	conn, err := p.pool.Acquire(waitCtx)
	if err != nil && waitCtx.Err() != nil && ctx.Err() == nil {
		p.timeouts.Add(1)
		dbwait.Report(ctx)
		return nil, apperrors.Unavailable("the database is busy; try again").
			WithDetail("retry_after_seconds", retryAfterSeconds)
	}
	return conn, err
}

func (p *waitingPool) Ping(ctx context.Context) error {
	conn, err := p.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	return conn.Ping(ctx)
}

func (p *waitingPool) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	conn, err := p.Acquire(ctx)
	if err != nil {
		return pgconn.CommandTag{}, err
	}
	defer conn.Release()
	return conn.Exec(ctx, sql, args...)
}

func (p *waitingPool) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	conn, err := p.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		conn.Release()
		return rows, err
	}
	return &pooledRows{Rows: rows, conn: conn}, nil
}

func (p *waitingPool) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	conn, err := p.Acquire(ctx)
	if err != nil {
		return failedRow{err: err}
	}
	return pooledRow{row: conn.QueryRow(ctx, sql, args...), conn: conn}
}

// pooledRows returns its connection to the pool once the rows are closed,
// which reading to the end or a failed scan also does.
type pooledRows struct {
	pgx.Rows
	conn *pgxpool.Conn
}

func (r *pooledRows) Close() {
	r.Rows.Close()
	if r.conn != nil {
		r.conn.Release()
		r.conn = nil
	}
}

func (r *pooledRows) Next() bool {
	if r.Rows.Next() {
		return true
	}
	r.Close()
	return false
}

func (r *pooledRows) Scan(dest ...any) error {
	err := r.Rows.Scan(dest...)
	if err != nil {
		r.Close()
	}
	return err
}

func (r *pooledRows) Values() ([]any, error) {
	values, err := r.Rows.Values()
	if err != nil {
		r.Close()
	}
	return values, err
}

type pooledRow struct {
	row  pgx.Row
	conn *pgxpool.Conn
}

func (r pooledRow) Scan(dest ...any) error {
	defer r.conn.Release()
	return r.row.Scan(dest...)
}

// failedRow is the result of a query that got no connection.
type failedRow struct{ err error }

func (r failedRow) Scan(...any) error { return r.err }
