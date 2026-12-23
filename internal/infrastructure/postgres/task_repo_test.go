package postgres

import (
	"errors"
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

func TestBuildTaskWhereKeepsArgPositions(t *testing.T) {
	boardID := "board-1"
	where, args := buildTaskWhere("tenant-1", dtask.Filter{BoardID: &boardID, Search: "login"})
	want := `tenant_id=$1 AND archived_at IS NULL AND board_id=$2 AND (title ILIKE $3 OR description ILIKE $3)`
	if where != want {
		t.Fatalf("where = %q, want %q", where, want)
	}
	if len(args) != 3 || args[0] != "tenant-1" || args[1] != boardID || args[2] != "%login%" {
		t.Fatalf("args = %#v", args)
	}
}

func TestAppendTaskCursor(t *testing.T) {
	taskID := "9f8e7d6c-0000-4000-8000-000000000001"
	where, args := buildTaskWhere("tenant-1", dtask.Filter{Search: "login"})
	where, args, err := appendTaskCursor(where, args, &pagination.NumberCursor{Number: 42, ID: taskID}, dtask.ListSort{})
	if err != nil {
		t.Fatalf("append cursor: %v", err)
	}
	want := `tenant_id=$1 AND archived_at IS NULL AND (title ILIKE $2 OR description ILIKE $2) AND (number, id) < ($3::bigint, $4::uuid)`
	if where != want {
		t.Fatalf("where = %q, want %q", where, want)
	}
	if len(args) != 4 || args[2] != "42" || args[3] != taskID {
		t.Fatalf("args = %#v", args)
	}
}

func TestAppendTaskCursorRejectsNonUUID(t *testing.T) {
	where, args := buildTaskWhere("tenant-1", dtask.Filter{})
	gotWhere, gotArgs, err := appendTaskCursor(where, args, &pagination.NumberCursor{Number: 42, ID: "not-a-uuid"}, dtask.ListSort{})
	if err == nil {
		t.Fatal("a decodable cursor with a non-UUID id must be rejected")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperrors.CodeValidation {
		t.Fatalf("err = %v, want a validation error", err)
	}
	if gotWhere != "" || gotArgs != nil {
		t.Fatalf("rejected cursor must not build a query: %q %#v", gotWhere, gotArgs)
	}
}

func TestAppendTaskCursorNilIsNoop(t *testing.T) {
	where, args := buildTaskWhere("tenant-1", dtask.Filter{})
	gotWhere, gotArgs, err := appendTaskCursor(where, args, nil, dtask.ListSort{})
	if err != nil {
		t.Fatalf("nil cursor: %v", err)
	}
	if gotWhere != where || len(gotArgs) != len(args) {
		t.Fatalf("nil cursor changed the query: %q %#v", gotWhere, gotArgs)
	}
}

func TestAppendTaskCursorCreatedAtAscending(t *testing.T) {
	taskID := "9f8e7d6c-0000-4000-8000-000000000001"
	where, args := buildTaskWhere("tenant-1", dtask.Filter{})
	sort := dtask.ListSort{Field: dtask.SortCreatedAt, Order: dtask.SortAscending}
	where, args, err := appendTaskCursor(where, args, &pagination.NumberCursor{
		ID: taskID, Sort: string(sort.Field), Order: string(sort.Order),
		Key: "2026-01-02T03:04:05Z",
	}, sort)
	if err != nil {
		t.Fatalf("append cursor: %v", err)
	}
	want := `tenant_id=$1 AND archived_at IS NULL AND (created_at, id) > ($2::timestamptz, $3::uuid)`
	if where != want {
		t.Fatalf("where = %q, want %q", where, want)
	}
	if len(args) != 3 || args[1] != "2026-01-02T03:04:05Z" || args[2] != taskID {
		t.Fatalf("args = %#v", args)
	}
}

func TestAppendTaskCursorRejectsSortMismatch(t *testing.T) {
	where, args := buildTaskWhere("tenant-1", dtask.Filter{})
	_, _, err := appendTaskCursor(where, args, &pagination.NumberCursor{
		Number: 42, ID: "9f8e7d6c-0000-4000-8000-000000000001",
		Sort: "number", Order: "desc", Key: "42",
	}, dtask.ListSort{Field: dtask.SortPriority, Order: dtask.SortAscending})
	if err == nil {
		t.Fatal("a cursor from another sort must be rejected")
	}
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperrors.CodeValidation {
		t.Fatalf("err = %v, want a validation error", err)
	}
}

func TestHasNarrowingTaskFilters(t *testing.T) {
	board := "e0000000-0000-4000-8000-000000000001"
	cancelled := true
	cases := []struct {
		name string
		f    dtask.Filter
		want bool
	}{
		{"empty", dtask.Filter{}, false},
		{"board and workspace scope only", dtask.Filter{BoardID: &board, WorkspaceID: "w"}, false},
		{"cancelled-archived board view", dtask.Filter{BoardID: &board, IncludeCancelledArchived: true}, false},
		{"approximate hint alone", dtask.Filter{BoardID: &board, ApproximateTotal: true}, false},
		{"state filter", dtask.Filter{StateKeys: []string{"backlog"}}, true},
		{"type filter", dtask.Filter{TypeKeys: []string{"bug"}}, true},
		{"assignee filter", dtask.Filter{AssigneeIDs: []string{"a"}}, true},
		{"unassigned", dtask.Filter{Unassigned: true}, true},
		{"search", dtask.Filter{Search: "auth"}, true},
		{"tag", dtask.Filter{Tags: []string{"go"}}, true},
		{"parent", dtask.Filter{ParentID: &board}, true},
		{"node", dtask.Filter{NodeID: &board}, true},
		{"node set", dtask.Filter{NodeIDs: []string{board}}, true},
		{"cancelled constraint", dtask.Filter{Cancelled: &cancelled}, true},
		{"creator", dtask.Filter{CreatorID: "a1"}, true},
		{"attributes", dtask.Filter{Attributes: []byte(`{"severity":"high"}`)}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasNarrowingTaskFilters(tc.f); got != tc.want {
				t.Errorf("hasNarrowingTaskFilters(%+v) = %v, want %v", tc.f, got, tc.want)
			}
		})
	}
}

func TestParseEstimatedRows(t *testing.T) {
	// Shape of EXPLAIN (FORMAT JSON): one top-level object whose Plan is the
	// root node; child nodes are nested under Plans and must be ignored.
	const plan = `[
          {
            "Plan": {
              "Node Type": "Index Scan",
              "Plan Rows": 12345,
              "Plans": [
                {"Node Type": "Seq Scan", "Plan Rows": 999999}
              ]
            },
            "Planning Time": 0.12,
            "Execution Time": 0.0
          }
        ]`
	got, err := parseEstimatedRows(plan)
	if err != nil {
		t.Fatalf("parseEstimatedRows: %v", err)
	}
	if got != 12345 {
		t.Errorf("rows = %d, want 12345 (the root node's estimate)", got)
	}

	if _, err := parseEstimatedRows(`[]`); err == nil {
		t.Error("empty plan must be an error")
	}
	if _, err := parseEstimatedRows(`not json`); err == nil {
		t.Error("malformed plan must be an error")
	}
}
