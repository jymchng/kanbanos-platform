package postgres

import (
	"errors"
	"os"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestWrapQuery(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		code    apperrors.Code
		message string
	}{
		"no rows":        {pgx.ErrNoRows, apperrors.CodeNotFound, "task not found"},
		"duplicate key":  {&pgconn.PgError{Code: "23505"}, apperrors.CodeConflict, "a record with the same unique values already exists"},
		"malformed uuid": {&pgconn.PgError{Code: "22P02", Routine: "string_to_uuid"}, apperrors.CodeValidation, "an id in the request is not a valid UUID"},
		"anything else":  {&pgconn.PgError{Code: "42P01", Message: `relation "tasks" does not exist`}, apperrors.CodeInternal, "internal server error"},
	} {
		t.Run(name, func(t *testing.T) {
			var appErr *apperrors.AppError
			if err := wrapQuery(tc.err, "task"); !errors.As(err, &appErr) || appErr.Code != tc.code || appErr.Message != tc.message {
				t.Errorf("wrapQuery = %#v, want %s %q", err, tc.code, tc.message)
			}
		})
	}
}

// A malformed id often fails only while rows are read, so a bare rows.Err()
// would answer 500 instead of naming the mistake.
func TestRowErrorsAreClassified(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	bare := regexp.MustCompile(`return ([^\n]*, )?rows\.Err\(\)`)
	for _, entry := range entries {
		source, err := os.ReadFile(entry.Name())
		if err != nil {
			continue // a directory
		}
		if found := bare.FindAll(source, -1); len(found) > 0 && entry.Name() != "wrap_query_test.go" {
			t.Errorf("%s returns rows.Err() without wrapQuery %d times", entry.Name(), len(found))
		}
	}
}
