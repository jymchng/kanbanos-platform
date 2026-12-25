package integration

import (
	"testing"

	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// PostgreSQL reports a malformed id only when the rows are read, which used to
// skip the classification and answer internal_error.
func TestMalformedIDWhileReadingRows(t *testing.T) {
	ctx, store := requireDatabase(t)
	if _, err := postgres.NewCycleRepo(store).ListTasks(ctx, seedTenantID, "not-a-uuid"); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("err = %v, want validation_failed", err)
	}
}
