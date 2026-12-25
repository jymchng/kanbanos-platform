package storage_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/kanbanos/platform/internal/infrastructure/storage"
)

type fakeGCStore struct {
	objects   []storage.ObjectInfo
	deleted   []string
	deleteErr map[string]error
}

func (f *fakeGCStore) Put(context.Context, []byte) (string, error) { return "", errors.New("not used") }
func (f *fakeGCStore) Get(context.Context, string) (io.ReadCloser, error) {
	return nil, errors.New("not used")
}
func (f *fakeGCStore) Delete(_ context.Context, key string) error {
	if err := f.deleteErr[key]; err != nil {
		return err
	}
	f.deleted = append(f.deleted, key)
	return nil
}
func (f *fakeGCStore) List(context.Context) ([]storage.ObjectInfo, error) { return f.objects, nil }

type fakeRefs struct {
	keys   []string
	reused string // referenced only after the listing
	err    error
}

func (f fakeRefs) ReferencedStorageKeys(context.Context) ([]string, error) {
	return f.keys, f.err
}

func (f fakeRefs) RemoveUnreferenced(ctx context.Context, key string, remove func(context.Context) error) (bool, error) {
	if key == f.reused {
		return false, nil
	}
	if err := remove(ctx); err != nil {
		return false, err
	}
	return true, nil
}

func TestRunGCKeepsObjectReferencedAfterListing(t *testing.T) {
	old := time.Now().Add(-time.Hour)
	store := &fakeGCStore{objects: []storage.ObjectInfo{{Key: "orphan", Modified: old}, {Key: "reused", Modified: old}}}
	res, err := storage.RunGC(context.Background(), store, fakeRefs{reused: "reused"}, storage.GCConfig{})
	if err != nil {
		t.Fatalf("RunGC: %v", err)
	}
	if res.Deleted != 1 || res.KeptReferenced != 1 || len(store.deleted) != 1 || store.deleted[0] != "orphan" {
		t.Fatalf("result = %+v deleted = %v, want only orphan deleted", res, store.deleted)
	}
}

func TestRunGCDeletesOnlyOldUnreferencedObjects(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	old := now.Add(-2 * time.Hour)
	store := &fakeGCStore{objects: []storage.ObjectInfo{
		{Key: "referenced", Size: 10, Modified: old},
		{Key: "orphan", Size: 20, Modified: old},
		{Key: "fresh", Size: 30, Modified: now.Add(-time.Minute)},
	}}
	res, err := storage.RunGC(context.Background(), store, fakeRefs{keys: []string{"referenced"}},
		storage.GCConfig{Grace: time.Hour, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatalf("RunGC: %v", err)
	}
	if res.Scanned != 3 || res.Deleted != 1 || res.FreedBytes != 20 || res.KeptReferenced != 1 || res.KeptRecent != 1 {
		t.Fatalf("result = %+v", res)
	}
	if len(store.deleted) != 1 || store.deleted[0] != "orphan" {
		t.Fatalf("deleted = %v, want [orphan]", store.deleted)
	}
}

func TestRunGCKeepsGoingAfterDeleteErrors(t *testing.T) {
	now := time.Now()
	boom := errors.New("boom")
	store := &fakeGCStore{
		objects: []storage.ObjectInfo{
			{Key: "a", Size: 1, Modified: now.Add(-time.Hour)},
			{Key: "b", Size: 2, Modified: now.Add(-time.Hour)},
		},
		deleteErr: map[string]error{"a": boom},
	}
	res, err := storage.RunGC(context.Background(), store, fakeRefs{}, storage.GCConfig{})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want the delete error joined", err)
	}
	if res.Deleted != 1 || len(store.deleted) != 1 || store.deleted[0] != "b" {
		t.Fatalf("res = %+v deleted = %v, want b collected despite a failing", res, store.deleted)
	}
}

func TestRunGCPropagatesReferenceErrors(t *testing.T) {
	boom := errors.New("db down")
	_, err := storage.RunGC(context.Background(), &fakeGCStore{}, fakeRefs{err: boom}, storage.GCConfig{})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
}

// hangingStore hangs on the named keys until the caller gives up.
type hangingStore struct {
	fakeGCStore
	hangs map[string]bool
	tried int
}

func (h *hangingStore) Delete(ctx context.Context, key string) error {
	h.tried++
	if h.hangs[key] {
		<-ctx.Done()
		return ctx.Err()
	}
	return h.fakeGCStore.Delete(ctx, key)
}

func TestRunGCStopsWhenStorageHangs(t *testing.T) {
	for _, tc := range []struct {
		name, hangs    string
		tried, deleted int
		took           time.Duration
	}{
		{"every removal hangs", "abcdefgh", 3, 0, 30 * time.Second},
		{"some removals hang", "abde", 8, 4, 40 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := &hangingStore{hangs: map[string]bool{}}
				for _, key := range "abcdefgh" {
					store.objects = append(store.objects, storage.ObjectInfo{Key: string(key), Modified: time.Now().Add(-time.Hour)})
				}
				for _, key := range tc.hangs {
					store.hangs[string(key)] = true
				}
				start := time.Now()
				res, err := storage.RunGC(t.Context(), store, fakeRefs{}, storage.GCConfig{})
				if !errors.Is(err, context.DeadlineExceeded) {
					t.Errorf("err = %v, want the timeouts", err)
				}
				if store.tried != tc.tried || res.Deleted != tc.deleted || time.Since(start) != tc.took {
					t.Errorf("tried %d, deleted %d in %s; want %d, %d in %s",
						store.tried, res.Deleted, time.Since(start), tc.tried, tc.deleted, tc.took)
				}
			})
		})
	}
}
