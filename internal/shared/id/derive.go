package id

import (
	"crypto/sha256"
	"strings"
)

// Derive returns the same ID for the same parts, in the format of NewID. An
// operation that may be repeated uses it to find what it made the first time.
func Derive(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return format([16]byte(sum[:16]))
}
