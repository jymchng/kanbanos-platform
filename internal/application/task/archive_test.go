package task_test

import (
	"encoding/json"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
)

func archiveFixture() *cancelFixture {
	return newCancelFixture("backlog", &dworkflow.Definition{Key: "software_dev", Version: 1})
}

func TestArchiveRequiresArchivePermission(t *testing.T) {
	f := archiveFixture()
	svc := apptask.NewService(f.repo, f.workflows, nil, &cancelDenyEnforcer{reason: "no role grants archive"},
		f.events, f.tx, nil)
	if err := svc.Archive(identityCtx(), "t1", "task-1"); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("archive = %v, want forbidden", err)
	}
	if f.repo.archived != 0 || len(f.events.published) != 0 {
		t.Errorf("denied archive wrote: archived=%d events=%d", f.repo.archived, len(f.events.published))
	}
}

func TestArchiveWritesEventInTransaction(t *testing.T) {
	f := archiveFixture()
	if err := f.svc.Archive(identityCtx(), "t1", "task-1"); err != nil {
		t.Fatalf("archive: %v", err)
	}
	if len(f.enforcer.seen) != 1 || f.enforcer.seen[0] != "archive" {
		t.Errorf("authorized actions = %v, want [archive]", f.enforcer.seen)
	}
	if f.repo.archived != 1 || f.tx.ran != 1 {
		t.Errorf("archived=%d transactions=%d, want 1 and 1", f.repo.archived, f.tx.ran)
	}
	if len(f.events.published) != 1 {
		t.Fatalf("events = %d, want 1", len(f.events.published))
	}
	evt := f.events.published[0]
	var payload map[string]any
	_ = json.Unmarshal(evt.Payload, &payload)
	if evt.Type != devent.TypeTaskArchived || evt.AggregateID != "task-1" || evt.ActorID != "u1" || payload["state_key"] != "backlog" {
		t.Errorf("event = %+v payload = %v", evt, payload)
	}

	// Archiving again succeeds without a second write or event.
	if err := f.svc.Archive(identityCtx(), "t1", "task-1"); err != nil {
		t.Fatalf("second archive: %v", err)
	}
	if f.repo.archived != 1 || len(f.events.published) != 1 {
		t.Errorf("second archive wrote again: archived=%d events=%d", f.repo.archived, len(f.events.published))
	}
}
