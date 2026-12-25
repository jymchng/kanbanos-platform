package configuration_test

import (
	"context"
	"encoding/json"
	"testing"

	appconfig "github.com/kanbanos/platform/internal/application/configuration"
	"github.com/kanbanos/platform/internal/application/policy/policytest"
	dconfig "github.com/kanbanos/platform/internal/domain/configuration"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// versionTakenRepo fails like the database when someone else saved the version.
type versionTakenRepo struct{ *fakeConfigRepo }

func (versionTakenRepo) CreateVersion(context.Context, *dconfig.Version) error {
	return apperrors.Conflict("a record with the same unique values already exists")
}

// An import skips a key that is taken, not a definition it failed to write.
func TestImportReportsATakenVersion(t *testing.T) {
	repo := newFakeConfigRepo()
	svc := appconfig.NewService(versionTakenRepo{repo}, policytest.AllowAll{})
	doc := &dconfig.ImportDocument{Format: "kanbanos.config/v1", Definitions: []dconfig.ExportedDefinition{{
		Domain: dconfig.DomainTemplate, Key: "tpl", Name: "Template",
		Versions: []dconfig.ExportedVersion{{Version: 1, Document: json.RawMessage(`{"name":"n"}`)}},
	}}}
	created, skipped, err := svc.Import(context.Background(), "t1", "u", doc)
	if !apperrors.Is(err, apperrors.CodeConcurrencyConflict) || created != 0 || skipped != 0 {
		t.Errorf("import = %d created, %d skipped, %v; want a concurrency conflict", created, skipped, err)
	}
	svc = appconfig.NewService(repo, policytest.AllowAll{})
	for i, want := range []int{0, 1} {
		if _, skipped, err := svc.Import(context.Background(), "t1", "u", doc); err != nil || skipped != want {
			t.Errorf("import %d = %d skipped, %v; want %d", i+1, skipped, err, want)
		}
	}
}
