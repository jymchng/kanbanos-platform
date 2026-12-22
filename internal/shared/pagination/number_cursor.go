package pagination

import (
	"encoding/base64"
	"strconv"
	"strings"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// NumberCursor is an opaque keyset position for a sorted listing with an ID
// tiebreaker. Sort and Order identify the order the cursor belongs to, Key is
// the primary sort value (a number, a timestamp or a priority rank) and Number
// keeps the numeric key for the historical number-ordered task list. It
// mirrors Cursor, which carries a timestamp key instead.
type NumberCursor struct {
	Number int64
	ID     string
	Sort   string
	Order  string
	Key    string
}

// Encode renders the cursor as an opaque, URL-safe token. The four-part form
// carries the order so a cursor from one sort cannot silently page another.
// Two-part number|id tokens from older clients still decode.
func (c NumberCursor) Encode() string {
	if c.ID == "" {
		return ""
	}
	sort := c.Sort
	if sort == "" {
		sort = "number"
	}
	order := c.Order
	if order == "" {
		order = "desc"
	}
	key := c.Key
	if key == "" {
		key = strconv.FormatInt(c.Number, 10)
	}
	raw := sort + "|" + order + "|" + key + "|" + c.ID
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
	parts := strings.Split(string(raw), "|")
	switch len(parts) {
	case 2: // legacy number|id, implicitly number DESC
		number, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil || !isUUID(parts[1]) {
			return nil, apperrors.Validation("invalid cursor")
		}
		return &NumberCursor{Number: number, ID: parts[1], Sort: "number", Order: "desc", Key: parts[0]}, nil
	case 4:
		sort, order, key, id := parts[0], parts[1], parts[2], parts[3]
		if sort == "" || (order != "asc" && order != "desc") || key == "" || !isUUID(id) {
			return nil, apperrors.Validation("invalid cursor")
		}
		c := &NumberCursor{ID: id, Sort: sort, Order: order, Key: key}
		if sort == "number" {
			number, err := strconv.ParseInt(key, 10, 64)
			if err != nil {
				return nil, apperrors.Validation("invalid cursor")
			}
			c.Number = number
		}
		return c, nil
	default:
		return nil, apperrors.Validation("invalid cursor")
	}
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
