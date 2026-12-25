// Package postgres implements the infrastructure layer: pgx connection
// pool, context-carried transactions, the transactional outbox publisher,
// and repositories for every application engine.
package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	devent "github.com/kanbanos/platform/internal/domain/event"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// dbtx is the common database interface satisfied by both the pool and a
// transaction; repositories receive whichever is ambient in the context.
type dbtx interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

type txKey struct{}

// Store owns the pgx pool and provides the TxRunner implementation.
type Store struct {
	pool *pgxpool.Pool
}

// Option adjusts the pool configuration before it connects.
type Option func(*pgxpool.Config)

// WithQueryTracer installs a pgx query tracer. Tests use it to count and
// inspect the statements a request issues; production leaves it unset.
func WithQueryTracer(tracer pgx.QueryTracer) Option {
	return func(cfg *pgxpool.Config) { cfg.ConnConfig.Tracer = tracer }
}

// ReadOnly makes PostgreSQL refuse every write on the pool's connections.
func ReadOnly() Option {
	return func(cfg *pgxpool.Config) {
		cfg.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	}
}

// New opens a connection pool.
func New(ctx context.Context, databaseURL string, opts ...Option) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, apperrors.Internal("invalid DATABASE_URL: %v", err)
	}
	cfg.MaxConns = 20
	cfg.MinConns = 2
	cfg.MaxConnLifetime = time.Hour
	for _, opt := range opts {
		opt(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, apperrors.Internal("failed to connect to postgres: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, apperrors.Internal("postgres ping failed: %v", err)
	}
	return &Store{pool: pool}, nil
}

func (s *Store) Close() { s.pool.Close() }

// PoolStat exposes connection-pool counters for the metrics endpoint.
func (s *Store) PoolStat() *pgxpool.Stat { return s.pool.Stat() }

// Ping reports database connectivity for the health endpoint.
func (s *Store) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

// Query exposes pool-level queries for read-only projections.
func (s *Store) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	return s.pool.Query(ctx, sql, args...)
}

// Exec exposes pool-level statements for audit-side writers.
func (s *Store) Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error) {
	return s.pool.Exec(ctx, sql, args...)
}

// InTx executes fn inside a database transaction; the transaction is
// carried in the context so repositories and the outbox publisher join it
// automatically (transaction requirements, PRD 27.6).
func (s *Store) InTx(ctx context.Context, fn func(ctx context.Context) error) error {
	if _, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		// Already inside a transaction: join it.
		return fn(ctx)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return apperrors.Internal("begin transaction: %v", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()
	txCtx := context.WithValue(ctx, txKey{}, tx)
	if err := fn(txCtx); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return apperrors.Internal("commit transaction: %v", err)
	}
	return nil
}

// db returns the ambient transaction or the pool.
func (s *Store) db(ctx context.Context) dbtx {
	if tx, ok := ctx.Value(txKey{}).(pgx.Tx); ok {
		return tx
	}
	return s.pool
}

// OutboxPublisher implements common.EventPublisher via the transactional
// outbox table (PRD 21.3): events are committed atomically with state
// changes and dispatched by the worker.
type OutboxPublisher struct {
	store *Store
}

func NewOutboxPublisher(store *Store) *OutboxPublisher { return &OutboxPublisher{store: store} }

func (p *OutboxPublisher) Publish(ctx context.Context, evt devent.Event) error {
	db := p.store.db(ctx)
	workspaceID := interfaceOrNil(evt.WorkspaceID)
	// The notification is part of the statement, so it is delivered if and
	// only if the event is committed.
	_, err := db.Exec(ctx, `
                WITH inserted AS (
                        INSERT INTO domain_events (id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at)
                        VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
                        RETURNING seq)
                SELECT pg_notify('`+EventsChannel+`', '') FROM inserted`,
		evt.ID, evt.TenantID, workspaceID, evt.Type, evt.AggregateType, evt.AggregateID,
		evt.ActorType, evt.ActorID, jsonOrObject(devent.StampAutomationCause(ctx, evt.Payload)), evt.OccurredAt)
	if err != nil {
		return apperrors.Internal("publish event: %v", err)
	}
	return nil
}

// OutboxBacklog counts events not yet dispatched to consumers.
func (s *Store) OutboxBacklog(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM domain_events WHERE published_at IS NULL`).Scan(&n)
	return n, err
}

// FetchBatch returns unpublished events (worker side).
func (s *Store) FetchBatch(ctx context.Context, limit int) ([]devent.Event, error) {
	rows, err := s.pool.Query(ctx, `
                SELECT seq, id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at
                FROM domain_events WHERE published_at IS NULL ORDER BY seq ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []devent.Event
	for rows.Next() {
		var evt devent.Event
		var workspaceID *string
		if err := rows.Scan(&evt.Seq, &evt.ID, &evt.TenantID, &workspaceID, &evt.Type,
			&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.Payload, &evt.OccurredAt); err != nil {
			return nil, err
		}
		evt.WorkspaceID = workspaceID
		out = append(out, evt)
	}
	return out, wrapQuery(rows.Err(), "fetch events")
}

// MarkPublished marks a batch as dispatched.
func (s *Store) MarkPublished(ctx context.Context, seqs []int64) error {
	if len(seqs) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx,
		`UPDATE domain_events SET published_at = now() WHERE seq = ANY($1)`, seqs)
	return err
}

// ConsumeBatch atomically fetches unpublished events with SKIP LOCKED so
// multiple application instances can share the transport without
// double-processing, invokes handler, then marks them published.
func (s *Store) ConsumeBatch(ctx context.Context, limit int, handler func([]devent.Event) error) error {
	return s.InTx(ctx, func(txCtx context.Context) error {
		rows, err := s.db(txCtx).Query(txCtx, `
                        SELECT seq, id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at
                        FROM domain_events WHERE published_at IS NULL
                        ORDER BY seq ASC LIMIT $1
                        FOR UPDATE SKIP LOCKED`, limit)
		if err != nil {
			return wrapQuery(err, "consume batch")
		}
		var events []devent.Event
		var seqs []int64
		for rows.Next() {
			var evt devent.Event
			var workspaceID *string
			if err := rows.Scan(&evt.Seq, &evt.ID, &evt.TenantID, &workspaceID, &evt.Type,
				&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.Payload, &evt.OccurredAt); err != nil {
				rows.Close()
				return wrapQuery(err, "consume row")
			}
			evt.WorkspaceID = workspaceID
			events = append(events, evt)
			seqs = append(seqs, evt.Seq)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return wrapQuery(err, "claim outbox events")
		}
		if len(events) == 0 {
			return nil
		}
		if err := handler(events); err != nil {
			return err
		}
		_, err = s.db(txCtx).Exec(txCtx, `UPDATE domain_events SET published_at=now() WHERE seq = ANY($1)`, seqs)
		return wrapQuery(err, "mark consumed")
	})
}

// ReplaySince returns persisted events after a sequence number (event
// replay for websocket reconnects, PRD 21.3).
func (s *Store) ReplaySince(ctx context.Context, tenantID string, sinceSeq int64, limit int) ([]devent.Event, error) {
	rows, err := s.pool.Query(ctx, `
                SELECT seq, id, tenant_id, workspace_id, type, aggregate_type, aggregate_id, actor_type, actor_id, payload, occurred_at
                FROM domain_events WHERE tenant_id=$1 AND seq > $2 ORDER BY seq ASC LIMIT $3`, tenantID, sinceSeq, limit)
	if err != nil {
		return nil, wrapQuery(err, "replay events")
	}
	defer rows.Close()
	var out []devent.Event
	for rows.Next() {
		var evt devent.Event
		var workspaceID *string
		if err := rows.Scan(&evt.Seq, &evt.ID, &evt.TenantID, &workspaceID, &evt.Type,
			&evt.AggregateType, &evt.AggregateID, &evt.ActorType, &evt.ActorID, &evt.Payload, &evt.OccurredAt); err != nil {
			return nil, wrapQuery(err, "replay event row")
		}
		evt.WorkspaceID = workspaceID
		out = append(out, evt)
	}
	return out, wrapQuery(rows.Err(), "replay event row")
}

// Helpers shared by repositories.

// pgxRow and pgxRows are minimal scan interfaces satisfied by pgx.Row and
// pgx.Rows, keeping repository helpers testable.
type pgxRow interface {
	Scan(dest ...any) error
}

type pgxRows interface {
	Next() bool
	Scan(dest ...any) error
	Err() error
	Close()
}

func jsonUnmarshal(b []byte, v any) error {
	return json.Unmarshal(b, v)
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

func jsonOrObject(v json.RawMessage) []byte {
	if len(v) == 0 {
		return []byte("{}")
	}
	return []byte(v)
}

func jsonArray(v json.RawMessage) []byte {
	if len(v) == 0 {
		return []byte("[]")
	}
	return []byte(v)
}

func rawOrNull(b []byte) json.RawMessage {
	if b == nil {
		return nil
	}
	return json.RawMessage(b)
}

func scanStrings(b []byte) []string {
	var out []string
	if len(b) == 0 {
		return []string{}
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return []string{}
	}
	return out
}

func scanMap(b []byte) map[string]any {
	var out map[string]any
	if len(b) == 0 {
		return map[string]any{}
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return map[string]any{}
	}
	return out
}

func interfaceOrNil(s *string) any {
	if s == nil {
		return nil
	}
	return *s
}

func ptrFromString(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func timePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return *t
}

func errNotFound(what string) error {
	return apperrors.NotFound("%s not found", what)
}

// wrapQuery turns a database error into an application error. A duplicate key
// and an id that is not a UUID are the caller's mistake; what a foreign key
// violation means depends on the statement, so repositories check that.
func wrapQuery(err error, what string) error {
	if err == nil {
		return nil
	}
	if err == pgx.ErrNoRows {
		return errNotFound(what)
	}
	if uniqueViolation(err) {
		return apperrors.Conflict("a record with the same unique values already exists")
	}
	if invalidUUID(err) {
		return apperrors.Validation("an id in the request is not a valid UUID")
	}
	return apperrors.Internal("%s: %v", what, err)
}

// uniqueViolation detects constraint conflicts for Conflict mapping.
func uniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	var pgErr *pgconn.PgError
	if ok := asPgError(err, &pgErr); ok {
		return pgErr.Code == "23505"
	}
	return false
}

// foreignKeyViolation detects a reference to a row that does not exist.
func foreignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return asPgError(err, &pgErr) && pgErr.Code == "23503"
}

// invalidUUID detects text that PostgreSQL could not read as a UUID. Other
// unreadable values share the SQLSTATE but can be our own mistake.
func invalidUUID(err error) bool {
	var pgErr *pgconn.PgError
	return asPgError(err, &pgErr) && pgErr.Code == "22P02" && pgErr.Routine == "string_to_uuid"
}

// requireWorkspace rejects a workspace that the tenant does not have.
func (s *Store) requireWorkspace(ctx context.Context, tenantID, workspaceID string) error {
	var ok bool
	if err := s.db(ctx).QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM workspaces WHERE tenant_id=$1 AND id=$2)`, tenantID, workspaceID).Scan(&ok); err != nil {
		return wrapQuery(err, "check workspace")
	}
	if !ok {
		return apperrors.Validation("workspace_id does not reference a workspace in this tenant")
	}
	return nil
}

func asPgError(err error, target **pgconn.PgError) bool {
	for err != nil {
		if e, ok := err.(*pgconn.PgError); ok {
			*target = e
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

var _ = fmt.Sprintf // keep fmt for repos that use it conditionally
