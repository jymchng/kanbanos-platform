package storage_test

import (
	"strings"
	"testing"

	"github.com/kanbanos/platform/internal/infrastructure/storage"
)

func TestNewRejectsUnknownDriver(t *testing.T) {
	_, err := storage.New(storage.Config{Driver: "ftp"})
	if err == nil || !strings.Contains(err.Error(), "STORAGE_DRIVER") {
		t.Fatalf("err = %v, want a STORAGE_DRIVER error", err)
	}
}

func TestNewLocalRequiresDirectory(t *testing.T) {
	_, err := storage.New(storage.Config{Driver: storage.DriverLocal})
	if err == nil || !strings.Contains(err.Error(), "STORAGE_LOCAL_DIR") {
		t.Fatalf("err = %v, want a STORAGE_LOCAL_DIR error", err)
	}
}

func TestNewS3RequiresEverySetting(t *testing.T) {
	valid := storage.S3Config{
		Endpoint: "http://localhost:9000", Bucket: "kanbanos", AccessKey: "key", SecretKey: "secret",
	}
	cases := []struct {
		name string
		cfg  storage.S3Config
		want string
	}{
		{"endpoint", storage.S3Config{Bucket: "b", AccessKey: "a", SecretKey: "s"}, "S3_ENDPOINT"},
		{"endpoint scheme", storage.S3Config{Endpoint: "localhost:9000", Bucket: "b", AccessKey: "a", SecretKey: "s"}, "S3_ENDPOINT"},
		{"bucket", storage.S3Config{Endpoint: valid.Endpoint, AccessKey: "a", SecretKey: "s"}, "S3_BUCKET"},
		{"credentials", storage.S3Config{Endpoint: valid.Endpoint, Bucket: "b"}, "S3_ACCESS_KEY"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := storage.NewS3(tc.cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to name %s", err, tc.want)
			}
		})
	}
	if _, err := storage.NewS3(valid); err != nil {
		t.Fatalf("valid config: %v", err)
	}
}

func TestNewSelectsLocalDriver(t *testing.T) {
	store, err := storage.New(storage.Config{Driver: "local", LocalDir: t.TempDir()})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, ok := store.(*storage.Local); !ok {
		t.Fatalf("store = %T, want *storage.Local", store)
	}
}
