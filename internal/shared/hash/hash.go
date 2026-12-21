// Package hash implements password/secret hashing using PBKDF2-HMAC-SHA256.
// The implementation uses only the Go standard library; the encoded form is
//
//	pbkdf2_sha256$<iterations>$<salt-base64>$<derived-key-base64>
//
// Secrets are never stored or logged in plaintext (security requirement 29.2).
package hash

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const (
	algorithm  = "pbkdf2_sha256"
	iterations = 120000
	saltLength = 16
	keyLength  = 32
)

// pbkdf2Key derives a key per RFC 2898 with HMAC-SHA256.
func pbkdf2Key(password, salt []byte, iter, keyLen int) []byte {
	prf := hmac.New(sha256.New, password)
	hashLen := prf.Size()
	numBlocks := (keyLen + hashLen - 1) / hashLen

	var block [4]byte
	dk := make([]byte, 0, numBlocks*hashLen)
	U := make([]byte, hashLen)
	for blockIndex := 1; blockIndex <= numBlocks; blockIndex++ {
		prf.Reset()
		prf.Write(salt)
		block[0] = byte(blockIndex >> 24)
		block[1] = byte(blockIndex >> 16)
		block[2] = byte(blockIndex >> 8)
		block[3] = byte(blockIndex)
		prf.Write(block[:4])
		T := prf.Sum(nil)
		copy(U, T)
		for n := 2; n <= iter; n++ {
			prf.Reset()
			prf.Write(U)
			U = U[:0]
			U = prf.Sum(U)
			for x := range U {
				T[x] ^= U[x]
			}
		}
		dk = append(dk, T...)
	}
	return dk[:keyLen]
}

// HashSecret hashes a plaintext secret and returns the encoded representation.
func HashSecret(secret string) (string, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", apperrors.Internal("failed to generate salt: %v", err)
	}
	dk := pbkdf2Key([]byte(secret), salt, iterations, keyLength)
	return fmt.Sprintf("%s$%d$%s$%s",
		algorithm, iterations,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(dk)), nil
}

// VerifySecret checks a plaintext secret against an encoded hash.
func VerifySecret(secret, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 || parts[0] != algorithm {
		return false
	}
	iter, err := strconv.Atoi(parts[1])
	if err != nil || iter <= 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		return false
	}
	// The derived key must be exactly keyLength bytes: a truncated key
	// would otherwise still verify the first block of PBKDF2 output.
	if len(want) != keyLength {
		return false
	}
	got := pbkdf2Key([]byte(secret), salt, iter, len(want))
	return hmac.Equal(got, want)
}
