package integration

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	"github.com/kanbanos/platform/internal/infrastructure/postgres"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

// PostgreSQL reports a malformed id only when the rows are read, which used to
// skip the classification and answer internal_error.
func TestMalformedIDWhileReadingRows(t *testing.T) {
	ctx, store := requireDatabase(t)
	if _, err := postgres.NewCycleRepo(store).ListTasks(ctx, seedTenantID, "not-a-uuid", dpolicy.ReadScope{All: true}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Errorf("err = %v, want validation_failed", err)
	}
}

// A write that failed changed no rows, which used to read as "not found" or a
// conflict. Nothing here reaches the database: its context is cancelled.
func TestFailedWriteIsNotReportedAsMissing(t *testing.T) {
	live, store := requireDatabase(t)
	ctx, cancel := context.WithCancel(live)
	cancel()
	const id = "00000000-0000-4000-8000-000000000292"
	now := time.Now()
	for name, err := range map[string]error{
		"archive task":   postgres.NewTaskRepo(store).Archive(ctx, seedTenantID, id, now),
		"archive entity": postgres.NewEntityRepo(store).ArchiveEntity(ctx, seedTenantID, id, now),
		"archive node":   postgres.NewHierarchyRepo(store).ArchiveNode(ctx, seedTenantID, id, now),
		"revoke":         postgres.NewIdentityRepo(store).RevokeCredential(ctx, seedTenantID, id, now),
		"archive tenant": postgres.NewTenantRepo(store).ArchiveTenant(ctx, id, now),
		"configuration":  postgres.NewConfigRepo(store).UpdateVersionDocument(ctx, seedTenantID, id, json.RawMessage(`{}`)),
		"workflow state": postgres.NewWorkflowRepo(store).UpdateInstanceState(ctx, seedTenantID, id, "done"),
	} {
		if !apperrors.Is(err, apperrors.CodeInternal) {
			t.Errorf("%s: err = %v, want internal_error", name, err)
		}
	}
	if err := postgres.NewTaskRepo(store).Archive(live, seedTenantID, id, now); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("a missing card: err = %v, want not_found", err)
	}
}
