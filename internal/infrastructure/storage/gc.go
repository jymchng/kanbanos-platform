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
}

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
	KeptReferenced int
	KeptRecent     int
}

// RunGC deletes stored objects that no attachment references and that are
// older than the grace window. It keeps going after individual delete
// failures and joins them into the returned error.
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
		if err := store.Delete(ctx, obj.Key); err != nil {
			errs = append(errs, fmt.Errorf("storage: gc delete %s: %w", obj.Key, err))
			continue
		}
		result.Deleted++
		result.FreedBytes += obj.Size
	}
	return result, errors.Join(errs...)
}
