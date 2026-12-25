package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	apppolicy "github.com/kanbanos/platform/internal/application/policy"
	apptask "github.com/kanbanos/platform/internal/application/task"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	"github.com/kanbanos/platform/internal/infrastructure/storage"
	appctx "github.com/kanbanos/platform/internal/shared/ctx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// hookedStore runs a test's step just before bytes are written or removed.
type hookedStore struct {
	*storage.Local
	root         string
	beforePut    func()
	beforeDelete func(key string) error
}

func newHookedStore(t *testing.T) *hookedStore {
	t.Helper()
	root := t.TempDir()
	local, err := storage.NewLocal(root)
	if err != nil {
		t.Fatal(err)
	}
	return &hookedStore{Local: local, root: root}
}

func (s *hookedStore) Put(ctx context.Context, data []byte) (string, error) {
	if s.beforePut != nil {
		s.beforePut()
	}
	return s.Local.Put(ctx, data)
}

func (s *hookedStore) Delete(ctx context.Context, key string) error {
	if s.beforeDelete != nil {
		if err := s.beforeDelete(key); err != nil {
			return err
		}
	}
	return s.Local.Delete(ctx, key)
}

// orphan stores bytes nothing references, older than the grace window.
func (s *hookedStore) orphan(t *testing.T) (key string, data []byte) {
	t.Helper()
	data = uniquePNG()
	key, err := s.Local.Put(context.Background(), data)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(filepath.Join(s.root, key[:2], key[2:4], key), old, old); err != nil {
		t.Fatal(err)
	}
	return key, data
}

func (s *hookedStore) has(key string) bool {
	rc, err := s.Get(context.Background(), key)
	if err != nil {
		return false
	}
	_ = rc.Close()
	return true
}

type collectionRig struct {
	ctx    context.Context
	db     *postgres.Store
	repo   *postgres.TaskRepo
	blobs  *hookedStore
	taskID string
}

func newCollectionRig(t *testing.T, opts ...postgres.Option) *collectionRig {
	t.Helper()
	ctx, db := requireDatabase(t, opts...)
	_, ids := fixtureBoard(t, ctx, db, 1)
	return &collectionRig{
		ctx: appctx.WithIdentity(ctx, appctx.IdentityContext{ID: seedAdminID, TenantID: seedTenantID, Type: appctx.ActorHuman}),
		db:  db, repo: postgres.NewTaskRepo(db), blobs: newHookedStore(t), taskID: ids[0],
	}
}

func (r *collectionRig) upload(events apptask.Events, data []byte) error {
	svc := apptask.NewService(r.repo, nil, nil, apppolicy.NewService(postgres.NewPolicyRepo(r.db)),
		events, r.db, nil, apptask.WithBlobStore(r.blobs), apptask.WithAttachmentStore(r.repo))
	_, err := svc.UploadAttachment(r.ctx, seedTenantID, apptask.UploadAttachmentInput{
		TaskID: r.taskID, FileName: "shot.png", Data: data,
	})
	return err
}

func (r *collectionRig) outbox() apptask.Events { return postgres.NewOutboxPublisher(r.db) }

func (r *collectionRig) collect(ctx context.Context) (storage.GCResult, error) {
	return storage.RunGC(ctx, r.blobs, r.repo, storage.GCConfig{Grace: time.Hour})
}

func TestCollectionKeepsReuploadedFile(t *testing.T) {
	t.Run("uploaded while its old copy is being removed", func(t *testing.T) {
		r := newCollectionRig(t)
		key, data := r.blobs.orphan(t)
		uploaded := make(chan error, 1)
		r.blobs.beforeDelete = func(string) error {
			go func() { uploaded <- r.upload(r.outbox(), data) }()
			// The upload either finishes now or waits for the removal.
			select {
			case err := <-uploaded:
				uploaded <- err
			case <-time.After(500 * time.Millisecond):
			}
			return nil
		}
		if _, err := r.collect(r.ctx); err != nil {
			t.Fatal(err)
		}
		if err := <-uploaded; err != nil {
			t.Fatalf("upload: %v", err)
		}
		if !r.blobs.has(key) {
			t.Error("the uploaded file is gone")
		}
	})

	// Completing an upload while another file is locked also shows that a run
	// does not hold one lock throughout.
	t.Run("uploaded while another file is being removed", func(t *testing.T) {
		r := newCollectionRig(t)
		files := map[string][]byte{}
		for range 2 {
			key, data := r.blobs.orphan(t)
			files[key] = data
		}
		var kept string
		r.blobs.beforeDelete = func(removing string) error {
			for key, data := range files {
				if key != removing && kept == "" {
					kept = key
					if err := r.upload(r.outbox(), data); err != nil {
						t.Errorf("upload: %v", err)
					}
				}
			}
			return nil
		}
		res, err := r.collect(r.ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !r.blobs.has(kept) {
			t.Error("the uploaded file is gone")
		}
		if res.Deleted != 1 || res.KeptReferenced != 1 {
			t.Errorf("result = %+v, want 1 deleted and 1 kept", res)
		}
	})

	t.Run("upload not committed yet", func(t *testing.T) {
		r := newCollectionRig(t)
		key, data := r.blobs.orphan(t)
		paused := pausingPublisher{next: r.outbox(), reached: make(chan struct{}), resume: make(chan struct{})}
		uploaded := make(chan error, 1)
		go func() { uploaded <- r.upload(paused, data) }()
		<-paused.reached
		// The listing may predate the upload, so the age says nothing.
		_, err := storage.RunGC(r.ctx, r.blobs, r.repo, storage.GCConfig{})
		close(paused.resume)
		if uploadErr := <-uploaded; err != nil || uploadErr != nil {
			t.Fatalf("collect: %v; upload: %v", err, uploadErr)
		}
		if !r.blobs.has(key) {
			t.Error("the uploaded file is gone")
		}
	})
}

func TestCollectionThatStopsHalfway(t *testing.T) {
	for _, tc := range []struct {
		name    string
		deleted int
		stop    func(cancel context.CancelFunc) error
	}{
		{"canceled", 1, func(cancel context.CancelFunc) error { cancel(); return context.Canceled }},
		{"storage error", 2, func(context.CancelFunc) error { return errors.New("storage unavailable") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newCollectionRig(t)
			used := uniquePNG()
			if err := r.upload(r.outbox(), used); err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(used)
			usedKey := hex.EncodeToString(sum[:])
			var orphans []string
			for range 3 {
				key, _ := r.blobs.orphan(t)
				orphans = append(orphans, key)
			}
			ctx, cancel := context.WithCancel(r.ctx)
			defer cancel()
			calls := 0
			r.blobs.beforeDelete = func(string) error {
				if calls++; calls == 2 {
					return tc.stop(cancel)
				}
				return nil
			}
			res, err := storage.RunGC(ctx, r.blobs, r.repo, storage.GCConfig{})
			if err == nil || res.Deleted != tc.deleted {
				t.Errorf("result = %+v, %v; want %d deleted and an error", res, err, tc.deleted)
			}
			if !r.blobs.has(usedKey) {
				t.Error("a referenced file is gone")
			}
			r.blobs.beforeDelete = nil
			if _, err := storage.RunGC(r.ctx, r.blobs, r.repo, storage.GCConfig{}); err != nil {
				t.Fatal(err)
			}
			for _, key := range orphans {
				if r.blobs.has(key) {
					t.Error("the next run left an orphan")
				}
			}
			if !r.blobs.has(usedKey) {
				t.Error("a referenced file is gone after the next run")
			}
		})
	}
}

// As many uploads as the pool has connections wait on slow storage; other
// work must still get a connection.
func TestSlowUploadsLeaveTheDatabaseFree(t *testing.T) {
	const pool = 3
	r := newCollectionRig(t, func(cfg *pgxpool.Config) { cfg.MaxConns, cfg.MinConns = pool, 0 })
	writing, resume := make(chan struct{}, pool), make(chan struct{})
	r.blobs.beforePut = func() { writing <- struct{}{}; <-resume }
	uploaded := make(chan error, pool)
	for range pool {
		go func() { uploaded <- r.upload(r.outbox(), uniquePNG()) }()
	}
	for range pool {
		<-writing
	}
	if held := r.db.PoolStat().AcquiredConns(); held != 0 {
		t.Errorf("%d of %d connections are held while bytes are written, want 0", held, pool)
	}
	ctx, cancel := context.WithTimeout(r.ctx, 2*time.Second)
	defer cancel()
	if err := r.db.Ping(ctx); err != nil {
		t.Errorf("another request got no connection: %v", err)
	}
	close(resume)
	for range pool {
		if err := <-uploaded; err != nil {
			t.Errorf("upload: %v", err)
		}
	}
}

func TestUploadOfAFileThatStaysLockedIsAConflict(t *testing.T) {
	r := newCollectionRig(t)
	_, data := r.blobs.orphan(t)
	var uploadErr error
	r.blobs.beforeDelete = func(string) error {
		uploadErr = r.upload(r.outbox(), data) // gives up while storage is slow
		return nil
	}
	if _, err := r.collect(r.ctx); err != nil {
		t.Errorf("collect: %v", err)
	}
	if !apperrors.Is(uploadErr, apperrors.CodeConcurrencyConflict) {
		t.Errorf("upload = %v, want concurrency_conflict", uploadErr)
	}
}
