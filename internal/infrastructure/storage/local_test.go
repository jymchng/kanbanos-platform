package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"testing"

	"github.com/kanbanos/platform/internal/infrastructure/storage"
)

func TestLocalPutIsContentAddressedAndRoundTrips(t *testing.T) {
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	ctx := context.Background()
	data := []byte("screenshot bytes")

	key, err := store.Put(ctx, data)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	sum := sha256.Sum256(data)
	if want := hex.EncodeToString(sum[:]); key != want {
		t.Fatalf("key = %q, want sha256 %q", key, want)
	}
	again, err := store.Put(ctx, data)
	if err != nil || again != key {
		t.Fatalf("second Put = %q, %v; want deduplicated key", again, err)
	}

	rc, err := store.Get(ctx, key)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, data) {
		t.Fatalf("round trip = %q, want %q", got, data)
	}

	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, key); err != nil {
		t.Fatalf("Delete must be idempotent: %v", err)
	}
	if _, err := store.Get(ctx, key); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Get after delete = %v, want fs.ErrNotExist", err)
	}
}

func TestLocalRejectsTraversalKeys(t *testing.T) {
	store, err := storage.NewLocal(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocal: %v", err)
	}
	for _, key := range []string{"../../etc/passwd", "abc", ""} {
		if _, err := store.Get(context.Background(), key); err == nil {
			t.Errorf("Get(%q) must be rejected", key)
		}
	}
}
