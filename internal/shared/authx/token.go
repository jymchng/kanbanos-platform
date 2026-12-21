// Package authx implements a minimal HS256 JWT issuer/parser plus the token
// claim vocabulary used across REST, WebSocket, and MCP transports.
//
// Only the standard library is used. Claims:
//
//	sub  - identity ID
//	tid  - tenant ID
//	typ  - actor type (human | agent | service)
//	jti  - credential/session ID (allows revocation checks)
//	exp  - expiry (unix seconds)
package authx

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

const (
	ClaimSub    = "sub"
	ClaimTenant = "tid"
	ClaimType   = "typ"
	ClaimCred   = "jti"
	ClaimExpiry = "exp"
	ClaimIssued = "iat"
	ClaimScope  = "scope"
)

type ActorType string

const (
	ActorHuman   ActorType = "human"
	ActorAgent   ActorType = "agent"
	ActorService ActorType = "service"
)

// IssueToken signs the provided claims together with iat/exp using HS256.
func IssueToken(secret []byte, claims map[string]any, ttl time.Duration) (string, error) {
	if len(secret) == 0 {
		return "", apperrors.Internal("auth: empty signing secret")
	}
	now := time.Now().UTC()
	claims[ClaimIssued] = now.Unix()
	claims[ClaimExpiry] = now.Add(ttl).Unix()

	headerJSON, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." +
		base64.RawURLEncoding.EncodeToString(claimsJSON)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	sig := mac.Sum(nil)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// ParseToken verifies signature and expiry and returns the claims.
func ParseToken(secret []byte, token string) (map[string]any, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, apperrors.Unauthorized("malformed token")
	}
	signingInput := parts[0] + "." + parts[1]
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, apperrors.Unauthorized("malformed token signature")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signingInput))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return nil, apperrors.Unauthorized("invalid token signature")
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, apperrors.Unauthorized("malformed token payload")
	}
	var claims map[string]any
	if err := json.Unmarshal(claimsJSON, &claims); err != nil {
		return nil, apperrors.Unauthorized("malformed token payload")
	}
	if exp, ok := claims[ClaimExpiry].(float64); ok {
		if time.Now().UTC().Unix() > int64(exp) {
			return nil, apperrors.Unauthorized("token expired")
		}
	}
	return claims, nil
}

// StringClaim extracts a string claim, returning an error when absent.
func StringClaim(claims map[string]any, key string) (string, error) {
	v, ok := claims[key].(string)
	if !ok || v == "" {
		return "", apperrors.Unauthorized("token missing claim %q", key)
	}
	return v, nil
}

// BearerToken extracts a bearer token from an Authorization header value.
func BearerToken(header string) (string, error) {
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return "", apperrors.Unauthorized("missing bearer token")
	}
	token := strings.TrimSpace(header[len(prefix):])
	if token == "" {
		return "", apperrors.Unauthorized("missing bearer token")
	}
	return token, nil
}

// TokenFingerprint returns a short non-reversible fingerprint used for audit
// logging without leaking the token itself.
func TokenFingerprint(token string) string {
	sum := sha256.Sum256([]byte(token))
	return fmt.Sprintf("%x", sum[:6])
}
