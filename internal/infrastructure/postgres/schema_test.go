package postgres

import (
	"errors"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func TestMissingSchema(t *testing.T) {
	needed := []string{"a id", "a name", "b id", "b name"}
	for name, c := range map[string]struct{ found, want []string }{
		"equal":          {needed, nil},
		"more is fine":   {append(slices.Clone(needed), "a new", "c id"), nil},
		"missing column": {[]string{"a id", "b id", "b name"}, []string{"column a.name"}},
		"missing table":  {[]string{"a id", "a name"}, []string{"table b"}},
		"empty":          {nil, []string{"table a", "table b"}},
	} {
		if got := missingSchema(needed, c.found); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestShownErrorLeavesValuesOut(t *testing.T) {
	db := func(code, message string) error {
		return wrapQuery(&pgconn.PgError{Code: code, Message: message, Detail: "Key (title)=(secret) exists"}, "select secret")
	}
	for _, c := range []struct {
		err  error
		want string
	}{
		{db("42P01", `relation "notification_mutes" does not exist`), `database: relation "notification_mutes" does not exist`},
		{db("22007", `invalid input syntax for type date: "secret"`), "database: invalid input syntax for type date … (22007)"},
		{db("23505", `duplicate key "x"`), "a record with the same unique values already exists"},
		{apperrors.Validation(`card "secret" is closed`), "card …"},
		{apperrors.Internal("postgres://user:secret@host"), "internal error, see the log of the worker"},
		{errors.New("secret"), "internal error, see the log of the worker"},
	} {
		if got := shownError(c.err); got != c.want {
			t.Errorf("shownError(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}
