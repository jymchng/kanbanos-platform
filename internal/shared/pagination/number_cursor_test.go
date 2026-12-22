package pagination_test

import (
	"testing"

	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestNumberCursorRoundTrip(t *testing.T) {
	in := pagination.NumberCursor{Number: 12345, ID: "9f8e7d6c-0000-4000-8000-000000000001"}
	token := in.Encode()
	if token == "" {
		t.Fatal("expected a non-empty token")
	}
	out, err := pagination.DecodeNumberCursor(token)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if out == nil || out.Number != in.Number || out.ID != in.ID {
		t.Fatalf("round trip = %+v, want %+v", out, in)
	}
}

func TestNumberCursorZeroNumberRoundTrips(t *testing.T) {
	in := pagination.NumberCursor{Number: 0, ID: "9f8e7d6c-0000-4000-8000-000000000001"}
	out, err := pagination.DecodeNumberCursor(in.Encode())
	if err != nil || out == nil || out.Number != 0 || out.ID != in.ID {
		t.Fatalf("round trip = %+v, %v; want %+v", out, err, in)
	}
}

func TestDecodeNumberCursorEmptyMeansFirstPage(t *testing.T) {
	cursor, err := pagination.DecodeNumberCursor("  ")
	if err != nil {
		t.Fatalf("empty cursor must not error: %v", err)
	}
	if cursor != nil {
		t.Fatalf("empty cursor = %+v, want nil", cursor)
	}
}

func TestDecodeNumberCursorRejectsMalformedTokens(t *testing.T) {
	for _, token := range []string{
		"not-base64!!",
		"aGVsbG8",            // valid base64, no separator
		"InwxMjM",            // empty number
		"YWJjfDEyMw",         // number is not numeric
		"MTIzfA",             // empty id
		"NDJ8bm90LWEtdXVpZA", // id is not a UUID
	} {
		if _, err := pagination.DecodeNumberCursor(token); err == nil {
			t.Errorf("DecodeNumberCursor(%q) = nil error, want validation error", token)
		}
	}
}

func TestNumberCursorRequestNormalize(t *testing.T) {
	cases := []struct {
		name string
		in   pagination.NumberCursorRequest
		want int
	}{
		{"zero gets default", pagination.NumberCursorRequest{}, pagination.DefaultCursorLimit},
		{"negative gets default", pagination.NumberCursorRequest{Limit: -1}, pagination.DefaultCursorLimit},
		{"above max clamps", pagination.NumberCursorRequest{Limit: pagination.MaxLimit + 1}, pagination.MaxLimit},
		{"valid kept", pagination.NumberCursorRequest{Limit: 7}, 7},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.Normalize().Limit; got != tc.want {
				t.Errorf("limit = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestNewNumberCursorPage(t *testing.T) {
	next := &pagination.NumberCursor{Number: 9, ID: "9f8e7d6c-0000-4000-8000-000000000009"}
	page := pagination.NewNumberCursorPage([]string{"a"}, true, next, 1)
	if !page.HasMore || page.NextCursor != next.Encode() || page.Limit != 1 {
		t.Fatalf("unexpected page: %+v", page)
	}

	last := pagination.NewNumberCursorPage[string](nil, false, next, 5)
	if last.HasMore || last.NextCursor != "" {
		t.Fatalf("a page without more results must not advertise a cursor: %+v", last)
	}
	if last.Items == nil {
		t.Fatal("nil items must become an empty slice")
	}

	missing := pagination.NewNumberCursorPage([]string{"a"}, true, nil, 5)
	if missing.HasMore {
		t.Fatal("hasMore without a cursor cannot be followed and must be cleared")
	}
}
