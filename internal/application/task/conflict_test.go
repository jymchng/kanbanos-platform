package task_test

import (
	"context"
	"errors"
	"testing"
	"time"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// fakeVersions is an in-memory VersionStore that records the page it was asked
// for and returns canned timeline rows.
type fakeVersions struct {
	latest  *dtask.VersionEntry
	items   []dtask.VersionEntry
	total   int64
	err     error
	gotPage pagination.PageRequest
}

func (f *fakeVersions) LatestVersion(context.Context, string, string) (*dtask.VersionEntry, error) {
	return f.latest, f.err
}

func (f *fakeVersions) ListVersions(_ context.Context, _, _ string, page pagination.PageRequest) ([]dtask.VersionEntry, int64, error) {
	f.gotPage = page
	return f.items, f.total, f.err
}

func (f *versionFixture) withVersions(v apptask.VersionStore) {
	f.svc = apptask.NewService(f.repo, &fakeWorkflows{def: workflowDefinition()}, f.types, &allowEnforcer{}, f.events, f.tx, nil,
		apptask.WithVersionStore(v))
}

func conflictDetails(t *testing.T, err error) map[string]any {
	t.Helper()
	var appErr *apperrors.AppError
	if !errors.As(err, &appErr) {
		t.Fatalf("error %v is not an AppError", err)
	}
	if appErr.Code != apperrors.CodeConcurrencyConflict {
		t.Fatalf("code = %s, want concurrency_conflict", appErr.Code)
	}
	return appErr.Details
}

// A stale update must explain the conflict: current version, winning actor and
// time, and the per-field diff of what the caller submitted.
func TestUpdateConflictCarriesDiffAndWinningActor(t *testing.T) {
	f := newVersionFixture(t)
	stored := f.repo.tasks[taskA]
	stored.Title = "Server title"
	f.repo.tasks[taskA] = stored
	won := time.Date(2026, 12, 21, 10, 11, 12, 0, time.UTC)
	versions := &fakeVersions{latest: &dtask.VersionEntry{
		Version: seedVers + 2, EventType: "task.updated", ActorID: "u2", ActorType: "human",
		ChangedFields: []string{"title"}, OccurredAt: won,
	}}
	f.withVersions(versions)

	_, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Mine", seedVers-1))
	details := conflictDetails(t, err)

	if got := details["expected_version"]; got != seedVers-1 {
		t.Errorf("expected_version = %v, want %d", got, seedVers-1)
	}
	if got := details["current_version"]; got != seedVers {
		t.Errorf("current_version = %v, want %d", got, seedVers)
	}
	actor, ok := details["actor"].(map[string]any)
	if !ok || actor["id"] != "u2" || actor["type"] != "human" {
		t.Errorf("actor = %v, want the winning writer", details["actor"])
	}
	if got, ok := details["timestamp"].(time.Time); !ok || !got.Equal(won) {
		t.Errorf("timestamp = %v, want the winning event time %v", details["timestamp"], won)
	}
	diff, ok := details["field_diff"].(map[string]dtask.FieldConflict)
	if !ok || diff["title"].Submitted != "Mine" || diff["title"].Current != "Server title" {
		t.Errorf("field_diff = %#v, want title submitted/current", details["field_diff"])
	}
}

// Without a version store the 409 still carries the version and the diff; only
// the actor is unknown.
func TestUpdateConflictWithoutVersionStoreKeepsDiff(t *testing.T) {
	f := newVersionFixture(t)
	_, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Mine", seedVers-1))
	details := conflictDetails(t, err)
	if _, ok := details["field_diff"]; !ok {
		t.Errorf("details = %v, want a field_diff", details)
	}
	if _, ok := details["actor"]; ok {
		t.Errorf("details = %v, an actor must not be invented", details)
	}
}

// The retry path: after a conflict the caller reloads, uses the reported
// current version, and the same edit succeeds.
func TestUpdateRetriesAfterConflict(t *testing.T) {
	f := newVersionFixture(t)
	if _, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("First", seedVers)); err != nil {
		t.Fatalf("first update: %v", err)
	}
	_, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Mine", seedVers))
	details := conflictDetails(t, err)
	current := details["current_version"].(int)

	retried, err := f.svc.Update(identityCtx(), "t1", taskA, titleUpdate("Mine", current))
	if err != nil {
		t.Fatalf("retry with the reported version: %v", err)
	}
	if retried.Title != "Mine" || retried.Version != current+1 {
		t.Errorf("retry = %q v%d, want %q v%d", retried.Title, retried.Version, "Mine", current+1)
	}
}

func TestListVersionsAuthorizesAndPaginates(t *testing.T) {
	f := newVersionFixture(t)
	versions := &fakeVersions{
		items: []dtask.VersionEntry{{Version: seedVers, EventType: "task.updated"}},
		total: 7,
	}
	f.withVersions(versions)

	page, err := f.svc.ListVersions(identityCtx(), "t1", taskA, pagination.PageRequest{Limit: 2, Offset: 1})
	if err != nil {
		t.Fatalf("list versions: %v", err)
	}
	if len(page.Items) != 1 || page.Total != 7 || page.Limit != 2 || page.Offset != 1 {
		t.Errorf("page = %+v, want 1 item of 7 at limit 2 offset 1", page)
	}
	if versions.gotPage != (pagination.PageRequest{Limit: 2, Offset: 1}) {
		t.Errorf("store page = %+v, want the request passed through", versions.gotPage)
	}
}

func TestListVersionsIsAuthorizedLikeTheTask(t *testing.T) {
	f := newVersionFixture(t)
	versions := &fakeVersions{}
	f.withVersions(versions)

	if _, err := f.svc.ListVersions(context.Background(), "t1", taskA, pagination.PageRequest{}); !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Errorf("no identity: got %v, want unauthorized", err)
	}
	denied := apptask.NewService(f.repo, &fakeWorkflows{}, f.types, &denyEnforcer{}, f.events, f.tx, nil,
		apptask.WithVersionStore(versions))
	if _, err := denied.ListVersions(identityCtx(), "t1", taskA, pagination.PageRequest{}); !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Errorf("denied: got %v, want forbidden", err)
	}
	if _, err := f.svc.ListVersions(identityCtx(), "t1", noTask, pagination.PageRequest{}); !apperrors.Is(err, apperrors.CodeNotFound) {
		t.Errorf("missing task: got %v, want not found", err)
	}
	if versions.gotPage != (pagination.PageRequest{}) {
		t.Error("the version store was queried despite the refusal")
	}
}
