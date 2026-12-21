package authx_test

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/authx"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

var testSecret = []byte("test-secret")

func baseClaims() map[string]any {
	return map[string]any{
		authx.ClaimSub:    "a2000000-0000-4000-8000-000000000001",
		authx.ClaimTenant: "a0000000-0000-4000-8000-000000000001",
		authx.ClaimType:   "agent",
		authx.ClaimCred:   "c1000000-0000-4000-8000-000000000011",
	}
}

func TestIssueParseTokenRoundtrip(t *testing.T) {
	token, err := authx.IssueToken(testSecret, baseClaims(), time.Hour)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if strings.Count(token, ".") != 2 {
		t.Fatalf("expected 3 JWT segments, got %q", token)
	}
	claims, err := authx.ParseToken(testSecret, token)
	if err != nil {
		t.Fatalf("ParseToken failed: %v", err)
	}
	for key, want := range map[string]string{
		authx.ClaimSub:    "a2000000-0000-4000-8000-000000000001",
		authx.ClaimTenant: "a0000000-0000-4000-8000-000000000001",
		authx.ClaimType:   "agent",
		authx.ClaimCred:   "c1000000-0000-4000-8000-000000000011",
	} {
		got, ok := claims[key].(string)
		if !ok || got != want {
			t.Errorf("claim %s = %v, want %q", key, claims[key], want)
		}
	}
	exp, ok := claims[authx.ClaimExpiry].(float64)
	if !ok || exp <= float64(time.Now().UTC().Unix()) {
		t.Errorf("exp claim missing or not in the future: %v", claims[authx.ClaimExpiry])
	}
	if _, ok := claims[authx.ClaimIssued]; !ok {
		t.Errorf("iat claim missing")
	}
}

func TestIssueTokenEmptySecret(t *testing.T) {
	_, err := authx.IssueToken(nil, baseClaims(), time.Hour)
	if !apperrors.Is(err, apperrors.CodeInternal) {
		t.Fatalf("expected internal error for empty secret, got %v", err)
	}
}

func TestParseTokenExpired(t *testing.T) {
	token, err := authx.IssueToken(testSecret, baseClaims(), -time.Minute)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	_, err = authx.ParseToken(testSecret, token)
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized for expired token, got %v", err)
	}
	if err.Error() != "token expired (unauthorized)" && !strings.Contains(err.Error(), "expired") {
		t.Fatalf("unexpected error message: %v", err)
	}
}

func TestParseTokenTampered(t *testing.T) {
	token, err := authx.IssueToken(testSecret, baseClaims(), time.Hour)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	parts := strings.Split(token, ".")

	// 1. Payload tampering keeps the original signature.
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatalf("unmarshal payload: %v", err)
	}
	claims[authx.ClaimSub] = "a2000000-0000-4000-8000-000000000099"
	tampered, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	forged := parts[0] + "." + base64.RawURLEncoding.EncodeToString(tampered) + "." + parts[2]
	if _, err := authx.ParseToken(testSecret, forged); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized for tampered payload, got %v", err)
	}

	// 2. Flipped signature byte.
	sig := []byte(parts[2])
	if sig[0] == 'A' {
		sig[0] = 'B'
	} else {
		sig[0] = 'A'
	}
	brokenSig := parts[0] + "." + parts[1] + "." + string(sig)
	if _, err := authx.ParseToken(testSecret, brokenSig); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized for broken signature, got %v", err)
	}

	// 3. Wrong secret (signed with a different key).
	other, err := authx.IssueToken([]byte("other-secret"), baseClaims(), time.Hour)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	if _, err := authx.ParseToken(testSecret, other); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized for wrong secret, got %v", err)
	}
}

func TestParseTokenMalformed(t *testing.T) {
	cases := []struct {
		name  string
		token string
	}{
		{"empty", ""},
		{"no dots", "not-a-token"},
		{"one dot", "abc.def"},
		{"bad base64 signature", "a.b.!invalid!"},
		{"bad base64 payload", "a.!invalid!.c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := authx.ParseToken(testSecret, tc.token)
			if !apperrors.Is(err, apperrors.CodeUnauthorized) {
				t.Fatalf("expected unauthorized for %q, got %v", tc.token, err)
			}
		})
	}
}

func TestStringClaim(t *testing.T) {
	claims := map[string]any{"sub": "u1", "empty": ""}
	if got, err := authx.StringClaim(claims, "sub"); err != nil || got != "u1" {
		t.Fatalf("StringClaim(sub) = %q, %v; want u1, nil", got, err)
	}
	if _, err := authx.StringClaim(claims, "missing"); err == nil {
		t.Fatalf("expected error for missing claim")
	}
	if _, err := authx.StringClaim(claims, "empty"); err == nil {
		t.Fatalf("expected error for empty claim")
	}
}

func TestBearerToken(t *testing.T) {
	cases := []struct {
		name    string
		header  string
		want    string
		wantErr bool
	}{
		{"valid", "Bearer abc.def.ghi", "abc.def.ghi", false},
		{"trims spaces", "Bearer   tok  ", "tok", false},
		{"empty header", "", "", true},
		{"missing prefix", "abc.def.ghi", "", true},
		{"wrong scheme", "Basic abc", "", true},
		{"lowercase scheme rejected", "bearer abc", "", true},
		{"empty token", "Bearer ", "", true},
		{"only spaces after prefix", "Bearer    ", "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := authx.BearerToken(tc.header)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("BearerToken(%q) expected error, got %q", tc.header, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("BearerToken(%q) unexpected error: %v", tc.header, err)
			}
			if got != tc.want {
				t.Fatalf("BearerToken(%q) = %q, want %q", tc.header, got, tc.want)
			}
		})
	}
}

func TestTokenFingerprint(t *testing.T) {
	a := "some-token-value"
	b := "some-token-value"
	c := "another-token-value"

	fa, fb, fc := authx.TokenFingerprint(a), authx.TokenFingerprint(b), authx.TokenFingerprint(c)
	if fa != fb {
		t.Fatalf("fingerprint not stable for identical tokens: %q vs %q", fa, fb)
	}
	if fa == fc {
		t.Fatalf("fingerprint collision between different tokens: %q", fa)
	}
	if len(fa) != 12 {
		t.Fatalf("fingerprint %q should be 12 hex chars (6 bytes), got %d", fa, len(fa))
	}
	for _, r := range fa {
		isHex := (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f')
		if !isHex {
			t.Fatalf("fingerprint %q contains non-hex character %q", fa, r)
		}
	}
	// Must not leak the token itself.
	if strings.Contains(fa, a) {
		t.Fatalf("fingerprint leaks the token")
	}
}
