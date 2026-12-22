package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/kanbanos/platform/internal/infrastructure/storage"
)

// fakeS3 is a minimal path-style S3 server: enough to exercise signing,
// object CRUD and paginated listing without a real bucket.
type fakeS3 struct {
	mu      sync.Mutex
	objects map[string][]byte
	puts    int
	listing int
	auths   []string
	hashes  []string
}

func newFakeS3() *fakeS3 { return &fakeS3{objects: map[string][]byte{}} }

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.auths = append(f.auths, r.Header.Get("Authorization"))

	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.hashes = append(f.hashes, r.Header.Get("x-amz-content-sha256"))
		f.objects[r.URL.Path] = body
		f.puts++
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		if r.URL.Query().Get("list-type") == "2" {
			f.listing++
			f.writeList(w, r)
			return
		}
		data, ok := f.objects[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write(data)
	case http.MethodDelete:
		if _, ok := f.objects[r.URL.Path]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.objects, r.URL.Path)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// writeList returns two of our objects across two pages, plus a foreign key
// that garbage collection must ignore.
func (f *fakeS3) writeList(w http.ResponseWriter, r *http.Request) {
	keys := make([]string, 0, len(f.objects))
	for path := range f.objects {
		keys = append(keys, path)
	}
	sort.Strings(keys)
	type object struct {
		key  string
		size int
	}
	objects := []object{{"not-a-key.txt", 3}}
	for _, path := range keys {
		objects = append(objects, object{strings.TrimPrefix(path, "/kanbanos/"), len(f.objects[path])})
	}
	page := 0
	if r.URL.Query().Get("continuation-token") == "page-2" {
		page = 1
	}
	var b strings.Builder
	b.WriteString("<ListBucketResult>")
	start := page * 2
	end := start + 2
	if end > len(objects) {
		end = len(objects)
	}
	for _, obj := range objects[start:end] {
		fmt.Fprintf(&b, "<Contents><Key>%s</Key><Size>%d</Size><LastModified>2026-01-02T03:04:05Z</LastModified></Contents>", obj.key, obj.size)
	}
	if end < len(objects) {
		b.WriteString("<IsTruncated>true</IsTruncated><NextContinuationToken>page-2</NextContinuationToken>")
	} else {
		b.WriteString("<IsTruncated>false</IsTruncated>")
	}
	b.WriteString("</ListBucketResult>")
	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, b.String())
}

func newS3Fixture(t *testing.T) (*storage.S3, *fakeS3) {
	t.Helper()
	fake := newFakeS3()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	store, err := storage.NewS3(storage.S3Config{
		Endpoint: srv.URL, Bucket: "kanbanos", Region: "us-east-1", AccessKey: "AKIDEXAMPLE", SecretKey: "secret",
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	return store, fake
}

func TestS3PutGetDeleteRoundTrip(t *testing.T) {
	store, fake := newS3Fixture(t)
	ctx := context.Background()
	data := []byte("screenshot bytes")

	key, err := store.Put(ctx, data)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	sum := sha256.Sum256(data)
	if want := hex.EncodeToString(sum[:]); key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
	if fake.hashes[0] != key {
		t.Errorf("x-amz-content-sha256 = %q, want payload hash %q", fake.hashes[0], key)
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

func TestS3SignsRequests(t *testing.T) {
	store, fake := newS3Fixture(t)
	if _, err := store.Put(context.Background(), []byte("x")); err != nil {
		t.Fatalf("Put: %v", err)
	}
	auth := fake.auths[0]
	for _, want := range []string{
		"AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/",
		"/us-east-1/s3/aws4_request",
		"SignedHeaders=host;x-amz-content-sha256;x-amz-date",
		"Signature=",
	} {
		if !strings.Contains(auth, want) {
			t.Errorf("Authorization %q missing %q", auth, want)
		}
	}
}

func TestS3ListPaginatesAndFiltersForeignObjects(t *testing.T) {
	store, _ := newS3Fixture(t)
	ctx := context.Background()
	first, err := store.Put(ctx, []byte("first"))
	if err != nil {
		t.Fatalf("Put first: %v", err)
	}
	second, err := store.Put(ctx, []byte("second"))
	if err != nil {
		t.Fatalf("Put second: %v", err)
	}
	objects, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(objects) != 2 {
		t.Fatalf("List returned %d objects, want 2: %+v", len(objects), objects)
	}
	got := map[string]bool{objects[0].Key: true, objects[1].Key: true}
	if !got[first] || !got[second] {
		t.Fatalf("List keys = %+v, want %s and %s", got, first, second)
	}
	for _, obj := range objects {
		if obj.Size == 0 || obj.Modified.IsZero() {
			t.Errorf("metadata incomplete: %+v", obj)
		}
	}
}

func TestS3RejectsTraversalKeys(t *testing.T) {
	store, _ := newS3Fixture(t)
	for _, key := range []string{"../../etc/passwd", "abc", ""} {
		if _, err := store.Get(context.Background(), key); err == nil {
			t.Errorf("Get(%q) must be rejected", key)
		}
		if err := store.Delete(context.Background(), key); err == nil {
			t.Errorf("Delete(%q) must be rejected", key)
		}
	}
}

func TestS3SurfacesServerErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "denied by policy", http.StatusForbidden)
	}))
	defer srv.Close()
	store, err := storage.NewS3(storage.S3Config{
		Endpoint: srv.URL, Bucket: "kanbanos", AccessKey: "a", SecretKey: "s",
	})
	if err != nil {
		t.Fatalf("NewS3: %v", err)
	}
	_, err = store.Put(context.Background(), []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "403") || !strings.Contains(err.Error(), "denied by policy") {
		t.Fatalf("err = %v, want a 403 with the response detail", err)
	}
}
