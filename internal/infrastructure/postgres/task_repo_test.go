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
	want := `tenant_id=$1 AND archived_at IS NULL AND board_id=$2 AND title ILIKE $3`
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
	where, args, err := appendTaskCursor(where, args, &pagination.NumberCursor{Number: 42, ID: taskID})
	if err != nil {
		t.Fatalf("append cursor: %v", err)
	}
	want := `tenant_id=$1 AND archived_at IS NULL AND title ILIKE $2 AND (number, id) < ($3, $4::uuid)`
	if where != want {
		t.Fatalf("where = %q, want %q", where, want)
	}
	if len(args) != 4 || args[2] != int64(42) || args[3] != taskID {
		t.Fatalf("args = %#v", args)
	}
}

func TestAppendTaskCursorRejectsNonUUID(t *testing.T) {
	where, args := buildTaskWhere("tenant-1", dtask.Filter{})
	gotWhere, gotArgs, err := appendTaskCursor(where, args, &pagination.NumberCursor{Number: 42, ID: "not-a-uuid"})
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
	gotWhere, gotArgs, err := appendTaskCursor(where, args, nil)
	if err != nil {
		t.Fatalf("nil cursor: %v", err)
	}
	if gotWhere != where || len(gotArgs) != len(args) {
		t.Fatalf("nil cursor changed the query: %q %#v", gotWhere, gotArgs)
	}
}
