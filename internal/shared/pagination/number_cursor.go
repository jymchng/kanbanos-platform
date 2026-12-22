package pagination

import (
	"encoding/base64"
	"strconv"
	"strings"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// NumberCursor is an opaque keyset position for listings ordered by a numeric
// key with an ID tiebreaker -- the task list orders by number DESC, id DESC.
// It mirrors Cursor, which carries a timestamp key instead.
type NumberCursor struct {
	Number int64
	ID     string
}

// Encode renders the cursor as an opaque, URL-safe token.
func (c NumberCursor) Encode() string {
	if c.ID == "" {
		return ""
	}
	raw := strconv.FormatInt(c.Number, 10) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeNumberCursor parses an opaque cursor token. An empty token means
// "start at the first page" and returns a nil cursor. A malformed token is a
// validation error so clients get a 400 instead of a silently restarted list.
func DecodeNumberCursor(token string) (*NumberCursor, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, apperrors.Validation("invalid cursor")
	}
	num, id, ok := strings.Cut(string(raw), "|")
	if !ok || !isUUID(id) {
		return nil, apperrors.Validation("invalid cursor")
	}
	number, err := strconv.ParseInt(num, 10, 64)
	if err != nil {
		return nil, apperrors.Validation("invalid cursor")
	}
	return &NumberCursor{Number: number, ID: id}, nil
}

// isUUID reports whether s is a canonical 8-4-4-4-12 hexadecimal UUID. Task ids
// are UUIDs, so a cursor carrying anything else can never match a row; reject
// it here so the request fails before any query (or count) runs.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

// NumberCursorRequest describes a single keyset-paginated request over a
// numeric key.
type NumberCursorRequest struct {
	Limit  int
	Cursor *NumberCursor
}

// Normalize clamps the request to sane bounds.
func (p NumberCursorRequest) Normalize() NumberCursorRequest {
	p.Limit = normalizeLimit(p.Limit)
	return p
}

// NewNumberCursorPage assembles a numeric-key page. It assumes the caller
// already trimmed the extra look-ahead item used to detect more results.
func NewNumberCursorPage[T any](items []T, hasMore bool, next *NumberCursor, limit int) CursorPage[T] {
	var token string
	if next != nil {
		token = next.Encode()
	}
	return newCursorPage(items, hasMore, token, limit)
}
