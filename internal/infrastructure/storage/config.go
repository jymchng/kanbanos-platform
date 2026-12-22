package storage

import (
	"fmt"
	"strings"
)

// Supported STORAGE_DRIVER values.
const (
	DriverLocal = "local"
	DriverS3    = "s3"
)

// Config is the storage section of the process configuration.
type Config struct {
	// Driver is STORAGE_DRIVER: "local" (default) or "s3".
	Driver string
	// LocalDir is STORAGE_LOCAL_DIR, the local driver's root.
	LocalDir string
	// S3 carries the S3-compatible settings (S3_* env vars).
	S3 S3Config
}

// S3Config configures the S3-compatible driver. Field comments name the
// environment variable each value comes from.
type S3Config struct {
	Endpoint  string // S3_ENDPOINT, e.g. https://s3.eu-central-1.amazonaws.com or http://minio:9000
	Bucket    string // S3_BUCKET
	Region    string // S3_REGION (optional, defaults to us-east-1)
	AccessKey string // S3_ACCESS_KEY
	SecretKey string // S3_SECRET_KEY
}

// New builds the configured driver. Misconfiguration is reported with the
// exact environment variable to fix so a bad deployment fails at startup,
// not on the first upload.
func New(cfg Config) (Store, error) {
	switch driver := strings.ToLower(strings.TrimSpace(cfg.Driver)); driver {
	case "", DriverLocal:
		return NewLocal(cfg.LocalDir)
	case DriverS3:
		return NewS3(cfg.S3)
	default:
		return nil, fmt.Errorf("storage: unsupported STORAGE_DRIVER %q: use %q or %q", cfg.Driver, DriverLocal, DriverS3)
	}
}
