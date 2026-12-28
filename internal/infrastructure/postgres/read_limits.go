package postgres

import (
	"context"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/kanbanos/platform/internal/application/policy"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// ReadLimitsChannel is notified, by a trigger, when tenants.limit_reading
// changes.
const ReadLimitsChannel = "kanbanos_read_limits"

const (
	// readLimitsPoll bounds how long a change stays unnoticed when its
	// notification is lost. docs/architecture/policy-engine.md states it.
	readLimitsPoll    = 5 * time.Second
	readLimitsTimeout = 5 * time.Second
)

// ReadLimits keeps the tenants with limit_reading in memory, so that requests
// of the others need no query. When a refresh fails it keeps the last known
// state; before the first successful one it answers with an error.
type ReadLimits struct {
	load   func(context.Context) ([]string, error)
	logger *slog.Logger

	mu      sync.RWMutex
	known   bool
	tenants []string
}

// NewReadLimits reads the setting once and fails when that is not possible or
// when a tenant has it on although read paths are still pending. Run keeps it
// up to date.
func (s *Store) NewReadLimits(ctx context.Context, logger *slog.Logger) (*ReadLimits, error) {
	l := &ReadLimits{load: s.limitedTenants, logger: logger}
	if err := l.refresh(ctx); err != nil {
		return nil, err
	}
	if err := policy.CheckReadPaths(l.tenants); err != nil {
		return nil, err
	}
	return l, nil
}

func (s *Store) limitedTenants(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT id::text FROM tenants WHERE limit_reading ORDER BY id`)
	if err != nil {
		return nil, wrapQuery(err, "read limits")
	}
	tenants, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return tenants, wrapQuery(err, "read limits")
}

// Limited implements policy.ReadLimits.
func (l *ReadLimits) Limited(tenantID string) (bool, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if !l.known {
		return false, apperrors.Unavailable("it is not known whether the tenant limits reading")
	}
	return slices.Contains(l.tenants, tenantID), nil
}

func (l *ReadLimits) refresh(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readLimitsTimeout)
	defer cancel()
	tenants, err := l.load(ctx)
	if err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.known, l.tenants = true, tenants
	return nil
}

// Run refreshes on every wake-up and at least every readLimitsPoll, until ctx
// is done. wake may be nil.
func (l *ReadLimits) Run(ctx context.Context, wake <-chan struct{}) {
	ticker := time.NewTicker(readLimitsPoll)
	defer ticker.Stop()
	var failing bool
	var reported time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-ticker.C:
		}
		err := l.refresh(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil && !failing {
			l.logger.Error("read limits could not be refreshed, keeping the last known ones", "error", err)
		}
		failing = err != nil
		l.mu.RLock()
		err = policy.CheckReadPaths(l.tenants)
		l.mu.RUnlock()
		if err == nil {
			reported = time.Time{}
		} else if time.Since(reported) >= time.Minute {
			reported = time.Now()
			l.logger.Error("reading is limited before every read path applies it", "error", err)
		}
	}
}
