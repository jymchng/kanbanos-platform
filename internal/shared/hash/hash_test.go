package hash_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/kanbanos/platform/internal/shared/hash"
)

func TestHashVerifyRoundtrip(t *testing.T) {
	secrets := []string{"password123", "", "p@$$w0rd with spaces", "älpha-€-secret"}
	for _, s := range secrets {
		encoded, err := hash.HashSecret(s)
		if err != nil {
			t.Fatalf("HashSecret(%q) failed: %v", s, err)
		}
		if !hash.VerifySecret(s, encoded) {
			t.Errorf("VerifySecret failed for correct secret %q", s)
		}
		if hash.VerifySecret(s+"x", encoded) {
			t.Errorf("VerifySecret unexpectedly succeeded for wrong secret %qx", s)
		}
	}
}

func TestWrongSecretFails(t *testing.T) {
	encoded, err := hash.HashSecret("correct horse battery staple")
	if err != nil {
		t.Fatalf("HashSecret failed: %v", err)
	}
	wrong := []string{"", "Correct horse battery staple", "correct horse battery stapl", "password123"}
	for _, w := range wrong {
		if hash.VerifySecret(w, encoded) {
			t.Errorf("VerifySecret(%q) should fail", w)
		}
	}
}

func TestSaltsAreUnique(t *testing.T) {
	const secret = "same-secret"
	first, err := hash.HashSecret(secret)
	if err != nil {
		t.Fatalf("HashSecret failed: %v", err)
	}
	second, err := hash.HashSecret(secret)
	if err != nil {
		t.Fatalf("HashSecret failed: %v", err)
	}
	if first == second {
		t.Fatalf("two hashes of the same secret are identical; salt not random:\n%s\n%s", first, second)
	}
	saltOf := func(encoded string) string {
		parts := strings.Split(encoded, "$")
		if len(parts) != 4 {
			t.Fatalf("bad encoded form %q", encoded)
		}
		return parts[2]
	}
	if saltOf(first) == saltOf(second) {
		t.Fatalf("salts identical between two hashes of the same secret")
	}
	// Both must still verify.
	if !hash.VerifySecret(secret, first) || !hash.VerifySecret(secret, second) {
		t.Fatalf("both hashes must verify against the same secret")
	}
}

func TestEncodedFormatFields(t *testing.T) {
	encoded, err := hash.HashSecret("format-check")
	if err != nil {
		t.Fatalf("HashSecret failed: %v", err)
	}
	parts := strings.Split(encoded, "$")
	if len(parts) != 4 {
		t.Fatalf("encoded form must have 4 $-separated fields, got %d in %q", len(parts), encoded)
	}
	if parts[0] != "pbkdf2_sha256" {
		t.Errorf("algorithm field = %q, want pbkdf2_sha256", parts[0])
	}
	if parts[1] != "120000" {
		t.Errorf("iterations field = %q, want 120000", parts[1])
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("salt is not raw-base64: %v", err)
	}
	if len(salt) != 16 {
		t.Errorf("salt length = %d, want 16", len(salt))
	}
	key, err := base64.RawStdEncoding.DecodeString(parts[3])
	if err != nil {
		t.Fatalf("derived key is not raw-base64: %v", err)
	}
	if len(key) != 32 {
		t.Errorf("derived key length = %d, want 32", len(key))
	}
}

func TestVerifySecretMalformedEncoded(t *testing.T) {
	encoded, err := hash.HashSecret("live-one")
	if err != nil {
		t.Fatalf("HashSecret failed: %v", err)
	}
	parts := strings.Split(encoded, "$")
	cases := []struct {
		name    string
		encoded string
	}{
		{"empty", ""},
		{"too few fields", "pbkdf2_sha256$120000$salt"},
		{"too many fields", encoded + "$extra"},
		{"unknown algorithm", "bcrypt$120000$" + parts[2] + "$" + parts[3]},
		{"bad iterations", "pbkdf2_sha256$abc$" + parts[2] + "$" + parts[3]},
		{"zero iterations", "pbkdf2_sha256$0$" + parts[2] + "$" + parts[3]},
		{"negative iterations", "pbkdf2_sha256$-5$" + parts[2] + "$" + parts[3]},
		{"bad salt base64", "pbkdf2_sha256$120000$!!!$" + parts[3]},
		{"bad key base64", "pbkdf2_sha256$120000$" + parts[2] + "$!!!"},
		{"corrupted key", "pbkdf2_sha256$120000$" + parts[2] + "$" + corruptedBase64(t, parts[3])},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if hash.VerifySecret("live-one", tc.encoded) {
				t.Fatalf("VerifySecret unexpectedly succeeded for malformed encoding %q", tc.encoded)
			}
		})
	}
}

// corruptedBase64 decodes a raw-base64 value, flips its first byte, and
// re-encodes, guaranteeing valid base64 that decodes to different bytes.
func corruptedBase64(t *testing.T, in string) string {
	t.Helper()
	raw, err := base64.RawStdEncoding.DecodeString(in)
	if err != nil {
		t.Fatalf("decode %q: %v", in, err)
	}
	raw[0] ^= 0xFF
	return base64.RawStdEncoding.EncodeToString(raw)
}
