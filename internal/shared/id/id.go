// Package id generates and validates identifiers.
//
// Identifiers are UUIDv4 strings produced with crypto/rand. No external
// dependency is required for identity generation.
package id

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
)

// UUIDPattern is the canonical UUIDv4 format accepted by IsValid. Exported so
// JSON schemas and clients validate exactly what the server accepts.
const UUIDPattern = `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`

// UUIDShapePattern accepts any canonical UUID version/variant.
const UUIDShapePattern = `^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`

var uuidPattern = regexp.MustCompile(UUIDPattern)

// uuidShape accepts any canonical UUID, regardless of version or variant, so
// ids produced by seeds or external systems can be validated too.
var uuidShape = regexp.MustCompile(UUIDShapePattern)

// NewID returns a new random UUIDv4 string.
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("id: crypto/rand unavailable: " + err.Error())
	}
	return format(b)
}

func format(b [16]byte) string {
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	buf := make([]byte, 36)
	hex.Encode(buf[0:8], b[0:4])
	buf[8] = '-'
	hex.Encode(buf[9:13], b[4:6])
	buf[13] = '-'
	hex.Encode(buf[14:18], b[6:8])
	buf[18] = '-'
	hex.Encode(buf[19:23], b[8:10])
	buf[23] = '-'
	hex.Encode(buf[24:36], b[10:16])
	return string(buf)
}

// IsValid reports whether s is a valid UUIDv4 string.
func IsValid(s string) bool {
	return uuidPattern.MatchString(s)
}

// IsUUID reports whether s has the canonical UUID shape. Unlike IsValid it
// accepts any version and variant.
func IsUUID(s string) bool {
	return uuidShape.MatchString(s)
}
