package storage

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ReferenceSource reports the storage keys that attachment metadata still
// references. The PostgreSQL task repository implements it with a distinct
// select over task_attachments, which is also how cascade-deleted tasks stop
// referencing their blobs.
type ReferenceSource interface {
	ReferencedStorageKeys(ctx context.Context) ([]string, error)
	// RemoveUnreferenced calls remove for one key unless it is referenced or
	// in use, and keeps uploads of the same bytes out until remove returns.
	RemoveUnreferenced(ctx context.Context, key string, remove func(context.Context) error) (bool, error)
}

const (
	// removeTimeout bounds how long one removal holds its key and connection.
	removeTimeout = 10 * time.Second
	// maxTimeoutsInARow ends a run when storage hangs, because the worker waits
	// for the run. The next run tries again.
	maxTimeoutsInARow = 3
)

// GCConfig tunes garbage collection.
type GCConfig struct {
	// Grace protects objects that were written but whose metadata transaction
	// has not committed yet (or that another process is about to reference).
	// Zero disables the age check.
	Grace time.Duration
	// Now is injectable for tests; defaults to time.Now.
	Now func() time.Time
}

// GCResult summarizes one collection pass.
type GCResult struct {
	Scanned        int
	Deleted        int
	FreedBytes     int64
	KeptReferenced int // referenced, or in use by an upload
	KeptRecent     int
}

// RunGC deletes stored objects that no attachment references and that are
// older than the grace window. The listing only picks candidates: each one is
// checked again and removed under its own lock. It keeps going after individual
// delete failures and joins them into the returned error, but stops after
// maxTimeoutsInARow removals that timed out.
func RunGC(ctx context.Context, store ListerDeleter, refs ReferenceSource, cfg GCConfig) (GCResult, error) {
	var result GCResult
	if store == nil {
		return result, fmt.Errorf("storage: garbage collection needs a storage driver")
	}
	if refs == nil {
		return result, fmt.Errorf("storage: garbage collection needs a reference source")
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	objects, err := store.List(ctx)
	if err != nil {
		return result, err
	}
	keys, err := refs.ReferencedStorageKeys(ctx)
	if err != nil {
		return result, err
	}
	referenced := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		referenced[key] = struct{}{}
	}
	var errs []error
	timeouts := 0
	for _, obj := range objects {
		if err := ctx.Err(); err != nil {
			return result, errors.Join(append(errs, err)...)
		}
		result.Scanned++
		if _, ok := referenced[obj.Key]; ok {
			result.KeptReferenced++
			continue
		}
		if cfg.Grace > 0 && (obj.Modified.IsZero() || now().Sub(obj.Modified) < cfg.Grace) {
			result.KeptRecent++
			continue
		}
		removed, timedOut, err := removeObject(ctx, store, refs, obj.Key)
		if err != nil {
			errs = append(errs, fmt.Errorf("storage: gc delete %s: %w", obj.Key, err))
			if !timedOut {
				timeouts = 0
			} else if timeouts++; timeouts == maxTimeoutsInARow {
				errs = append(errs, fmt.Errorf("storage: gc stopped after %d timeouts in a row", timeouts))
				break
			}
			continue
		}
		if !removed {
			result.KeptReferenced++
			continue
		}
		timeouts = 0
		result.Deleted++
		result.FreedBytes += obj.Size
	}
	return result, errors.Join(errs...)
}

func removeObject(ctx context.Context, store ListerDeleter, refs ReferenceSource, key string) (removed, timedOut bool, err error) {
	run := ctx
	ctx, cancel := context.WithTimeout(run, removeTimeout)
	defer cancel()
	removed, err = refs.RemoveUnreferenced(ctx, key, func(ctx context.Context) error {
		return store.Delete(ctx, key)
	})
	return removed, ctx.Err() != nil && run.Err() == nil, err
}
