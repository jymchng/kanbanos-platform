package pagination

import (
	"encoding/base64"
	"strings"
	"time"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/id"
)

const (
	// DefaultCursorLimit is the page size used when a cursor-paginated
	// request does not ask for one.
	DefaultCursorLimit = 20
)

// Cursor is an opaque keyset position: the sort key of the last row of a
// page. It is encoded into an opaque token so clients cannot depend on the
// ordering internals and the ordering can change without a client release.
type Cursor struct {
	At time.Time
	ID string
}

// Encode renders the cursor as an opaque, URL-safe token.
func (c Cursor) Encode() string {
	if c.ID == "" {
		return ""
	}
	raw := c.At.UTC().Format(time.RFC3339Nano) + "|" + c.ID
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

// DecodeCursor parses an opaque cursor token. An empty token means "start at
// the first page" and returns a nil cursor. A malformed token is a validation
// error so clients get a 400 instead of a silently restarted list.
func DecodeCursor(token string) (*Cursor, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return nil, apperrors.Validation("invalid cursor")
	}
	at, entityID, ok := strings.Cut(string(raw), "|")
	if !ok || entityID == "" || !id.IsUUID(entityID) {
		return nil, apperrors.Validation("invalid cursor")
	}
	parsed, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return nil, apperrors.Validation("invalid cursor")
	}
	return &Cursor{At: parsed, ID: entityID}, nil
}

// CursorRequest describes a single keyset-paginated request.
type CursorRequest struct {
	Limit  int
	Cursor *Cursor
}

// Normalize clamps the request to sane bounds.
func (p CursorRequest) Normalize() CursorRequest {
	p.Limit = normalizeLimit(p.Limit)
	return p
}

// normalizeLimit applies the cursor defaults shared by every keyset request.
func normalizeLimit(limit int) int {
	if limit <= 0 {
		return DefaultCursorLimit
	}
	if limit > MaxLimit {
		return MaxLimit
	}
	return limit
}

// CursorPage is one page of a keyset-paginated result. NextCursor is empty
// when the page is the last one.
type CursorPage[T any] struct {
	Items      []T
	NextCursor string
	HasMore    bool
	Limit      int
}

// NewCursorPage assembles a page. It assumes the caller already trimmed the
// extra look-ahead item used to detect more results.
func NewCursorPage[T any](items []T, hasMore bool, next *Cursor, limit int) CursorPage[T] {
	var token string
	if next != nil {
		token = next.Encode()
	}
	return newCursorPage(items, hasMore, token, limit)
}

// newCursorPage is the shared assembly behind the typed cursor constructors.
func newCursorPage[T any](items []T, hasMore bool, token string, limit int) CursorPage[T] {
	if items == nil {
		items = []T{}
	}
	page := CursorPage[T]{Items: items, HasMore: hasMore, Limit: limit}
	if hasMore && token != "" {
		page.NextCursor = token
	} else {
		page.HasMore = false
	}
	return page
}
