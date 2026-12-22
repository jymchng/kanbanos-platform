package postgres

import (
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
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
	where, args := buildTaskWhere("tenant-1", dtask.Filter{Search: "login"})
	where, args = appendTaskCursor(where, args, &pagination.NumberCursor{Number: 42, ID: "abc"})
	want := `tenant_id=$1 AND archived_at IS NULL AND title ILIKE $2 AND (number, id) < ($3, $4::uuid)`
	if where != want {
		t.Fatalf("where = %q, want %q", where, want)
	}
	if len(args) != 4 || args[2] != int64(42) || args[3] != "abc" {
		t.Fatalf("args = %#v", args)
	}
}

func TestAppendTaskCursorNilIsNoop(t *testing.T) {
	where, args := buildTaskWhere("tenant-1", dtask.Filter{})
	gotWhere, gotArgs := appendTaskCursor(where, args, nil)
	if gotWhere != where || len(gotArgs) != len(args) {
		t.Fatalf("nil cursor changed the query: %q %#v", gotWhere, gotArgs)
	}
}
