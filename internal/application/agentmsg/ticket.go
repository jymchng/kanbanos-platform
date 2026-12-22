package agentmsg

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"strings"
	"time"
)

const (
	ticketPrefix = "kbt1_"
	// ticketKeyLabel separates the ticket key from every other use of
	// AUTH_SECRET. Login tokens are signed with the secret itself.
	ticketKeyLabel = "kanbanos/agent-endpoint-ticket/v1"
)

// ticketClaims binds a ticket to its sender, the target endpoint and that
// endpoint's owner, the tenant and an expiry.
type ticketClaims struct {
	ID         string `json:"id"`
	TenantID   string `json:"tenant"`
	SenderID   string `json:"sender"`
	SenderType string `json:"sender_type"`
	EndpointID string `json:"endpoint"`
	OwnerID    string `json:"owner"`
	IssuedAt   int64  `json:"iat"`
	ExpiresAt  int64  `json:"exp"`
}

// ticketSigner issues and checks tickets. A ticket is not a login token in
// either direction: the format has two parts where a JWT has three, and the
// signing key is derived.
type ticketSigner struct{ key []byte }

func newTicketSigner(authSecret string) ticketSigner {
	mac := hmac.New(sha256.New, []byte(authSecret))
	mac.Write([]byte(ticketKeyLabel))
	return ticketSigner{key: mac.Sum(nil)}
}

func (t ticketSigner) sign(claims ticketClaims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signed := ticketPrefix + base64.RawURLEncoding.EncodeToString(payload)
	return signed + "." + base64.RawURLEncoding.EncodeToString(t.mac(signed)), nil
}

func (t ticketSigner) mac(signed string) []byte {
	mac := hmac.New(sha256.New, t.key)
	mac.Write([]byte(signed))
	return mac.Sum(nil)
}

// parse returns the claims of an authentic, unexpired ticket.
func (t ticketSigner) parse(ticket string, now time.Time) (ticketClaims, bool) {
	var claims ticketClaims
	signed, sig, ok := strings.Cut(ticket, ".")
	if !ok || !strings.HasPrefix(signed, ticketPrefix) {
		return claims, false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, t.mac(signed)) {
		return claims, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(signed, ticketPrefix))
	if err != nil || json.Unmarshal(payload, &claims) != nil {
		return ticketClaims{}, false
	}
	return claims, now.Unix() < claims.ExpiresAt
}
