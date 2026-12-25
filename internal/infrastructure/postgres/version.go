package postgres

import (
	"errors"

	"github.com/jackc/pgx/v5"

	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// wrapVersioned wraps the error of an UPDATE ... RETURNING version that only
// matches the expected version (0 matches any). No row then means that the
// record changed or is gone; the caller reads it again to tell which.
func wrapVersioned(err error, expected int, what string) error {
	if expected != 0 && errors.Is(err, pgx.ErrNoRows) {
		return apperrors.ConcurrencyConflict("%s was modified concurrently", what)
	}
	return wrapQuery(err, what)
}
