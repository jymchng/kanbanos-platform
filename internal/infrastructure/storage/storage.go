// Package storage implements attachment blob storage behind one small
// interface. Objects are content-addressed: the key is the lowercase sha256
// hex digest of the bytes, so identical uploads share one object and a key can
// never escape the configured root or bucket prefix.
//
// Drivers:
//   - Local: the filesystem under one root directory (STORAGE_LOCAL_DIR).
//   - S3: any S3-compatible object store (S3_ENDPOINT/S3_BUCKET/S3_*).
//
// Both drivers can enumerate their objects so the worker can garbage-collect
// blobs whose attachment metadata is gone (for example after a task was
// cascade-deleted).
package storage

import (
	"context"
	"io"
	"time"
)

// Store is the minimal blob interface the task service depends on.
type Store interface {
	Put(ctx context.Context, data []byte) (key string, err error)
	Get(ctx context.Context, key string) (io.ReadCloser, error)
	Delete(ctx context.Context, key string) error
}

// ObjectInfo describes one stored object.
type ObjectInfo struct {
	Key      string
	Size     int64
	Modified time.Time
}

// Lister enumerates stored objects. Keys must be validated content-addressed
// keys; drivers ignore anything else in their namespace.
type Lister interface {
	List(ctx context.Context) ([]ObjectInfo, error)
}

// ListerDeleter is a Store that can also enumerate its objects, which is what
// garbage collection needs.
type ListerDeleter interface {
	Store
	Lister
}
