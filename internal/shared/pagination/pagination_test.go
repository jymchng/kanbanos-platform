package pagination_test

import (
	"encoding/json"
	"testing"

	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestNormalizeClamping(t *testing.T) {
	cases := []struct {
		name       string
		in         pagination.PageRequest
		wantLimit  int
		wantOffset int
	}{
		{"zero limit gets default", pagination.PageRequest{Limit: 0, Offset: 0}, pagination.DefaultLimit, 0},
		{"negative limit gets default", pagination.PageRequest{Limit: -7, Offset: 3}, pagination.DefaultLimit, 3},
		{"above max gets clamped", pagination.PageRequest{Limit: pagination.MaxLimit + 1, Offset: 0}, pagination.MaxLimit, 0},
		{"negative offset clamped", pagination.PageRequest{Limit: 10, Offset: -1}, 10, 0},
		{"valid request unchanged", pagination.PageRequest{Limit: 25, Offset: 75}, 25, 75},
		{"max limit boundary kept", pagination.PageRequest{Limit: pagination.MaxLimit, Offset: 0}, pagination.MaxLimit, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.in.Normalize()
			if got.Limit != tc.wantLimit {
				t.Errorf("limit = %d, want %d", got.Limit, tc.wantLimit)
			}
			if got.Offset != tc.wantOffset {
				t.Errorf("offset = %d, want %d", got.Offset, tc.wantOffset)
			}
		})
	}
}

func TestNormalizeDoesNotMutateReceiver(t *testing.T) {
	req := pagination.PageRequest{Limit: 5000, Offset: -2}
	_ = req.Normalize()
	if req.Limit != 5000 || req.Offset != -2 {
		t.Fatalf("Normalize must not mutate the original request (value receiver), got %+v", req)
	}
}

func TestNewPageNilItemsBecomesEmptySlice(t *testing.T) {
	page := pagination.NewPage[string](nil, 0, pagination.PageRequest{Limit: 10, Offset: 5})
	if page.Items == nil {
		t.Fatalf("Items must be an empty non-nil slice, got nil")
	}
	if len(page.Items) != 0 {
		t.Fatalf("Items length = %d, want 0", len(page.Items))
	}
	if page.Total != 0 || page.Limit != 10 || page.Offset != 5 {
		t.Fatalf("unexpected page metadata: %+v", page)
	}
	raw, err := json.Marshal(page)
	if err != nil {
		t.Fatalf("marshal page: %v", err)
	}
	if string(raw) == `{"items":null` {
		t.Fatalf("JSON marshalling of a nil-safe page must emit [], got %s", raw)
	}
}

func TestNewPageKeepsItemsAndNormalizesRequest(t *testing.T) {
	items := []int{1, 2, 3}
	page := pagination.NewPage(items, 99, pagination.PageRequest{Limit: 10000, Offset: -3})
	if len(page.Items) != 3 || page.Items[0] != 1 {
		t.Fatalf("items not preserved: %+v", page.Items)
	}
	if page.Total != 99 {
		t.Errorf("total = %d, want 99", page.Total)
	}
	if page.Limit != pagination.MaxLimit {
		t.Errorf("limit = %d, want %d (normalized)", page.Limit, pagination.MaxLimit)
	}
	if page.Offset != 0 {
		t.Errorf("offset = %d, want 0 (normalized)", page.Offset)
	}
}

func TestSortDirectionValidate(t *testing.T) {
	for _, ok := range []pagination.SortDirection{pagination.Asc, pagination.Desc, ""} {
		if err := ok.Validate(); err != nil {
			t.Errorf("Validate(%q) unexpected error: %v", ok, err)
		}
	}
	if err := pagination.SortDirection("sideways").Validate(); err == nil {
		t.Errorf("Validate(\"sideways\") expected error, got nil")
	}
}
