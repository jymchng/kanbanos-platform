package pagination_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestCursorRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 21, 10, 11, 12, 123456789, time.UTC)
	in := pagination.Cursor{At: at, ID: "9f8e7d6c-1111-4222-8333-444455556666"}
	token := in.Encode()
	if token == "" {
		t.Fatal("expected a non-empty token")
	}
	out, err := pagination.DecodeCursor(token)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out == nil || !out.At.Equal(at) || out.ID != in.ID {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
}

func TestDecodeCursorEmptyMeansFirstPage(t *testing.T) {
	cursor, err := pagination.DecodeCursor("  ")
	if err != nil {
		t.Fatalf("empty cursor must not error: %v", err)
	}
	if cursor != nil {
		t.Fatalf("empty cursor = %+v, want nil", cursor)
	}
}

func TestDecodeCursorRejectsMalformedTokens(t *testing.T) {
	for _, token := range []string{
		"not-base64!!",
		"aGVsbG8",                      // valid base64, no separator
		"fGVlbQ",                       // empty timestamp
		"bm90LWEtdGltZXwxMjM",          // valid shape, bad timestamp
		"MjAyNi0xMi0yMVQxMDoxMToxMlp8", // empty id
		// Decodable shape but the id is not a UUID; the keyset query casts it.
		base64.RawURLEncoding.EncodeToString([]byte("2026-12-21T10:11:12Z|not-a-uuid")),
	} {
		if _, err := pagination.DecodeCursor(token); err == nil {
			t.Errorf("DecodeCursor(%q) = nil error, want validation error", token)
		}
	}
}

func TestCursorRequestNormalize(t *testing.T) {
	cases := []struct {
		name string
		in   pagination.CursorRequest
		want int
	}{
		{"zero gets default", pagination.CursorRequest{}, pagination.DefaultCursorLimit},
		{"negative gets default", pagination.CursorRequest{Limit: -1}, pagination.DefaultCursorLimit},
		{"above max clamps", pagination.CursorRequest{Limit: pagination.MaxLimit + 1}, pagination.MaxLimit},
		{"valid kept", pagination.CursorRequest{Limit: 7}, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Normalize().Limit; got != tc.want {
				t.Errorf("limit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNewCursorPage(t *testing.T) {
	next := &pagination.Cursor{At: time.Unix(1, 0).UTC(), ID: "b"}
	page := pagination.NewCursorPage([]string{"a"}, true, next, 1)
	if !page.HasMore || page.NextCursor != next.Encode() || page.Limit != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}

	last := pagination.NewCursorPage[string](nil, false, next, 5)
	if last.HasMore || last.NextCursor != "" {
		t.Fatalf("a page without more results must not advertise a cursor: %+v", last)
	}
	if last.Items == nil {
		t.Fatal("nil items must become an empty slice")
	}

	missing := pagination.NewCursorPage([]string{"a"}, true, nil, 5)
	if missing.HasMore {
		t.Fatal("hasMore without a cursor cannot be followed and must be cleared")
	}
}
