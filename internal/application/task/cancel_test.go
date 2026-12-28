package task_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	apptask "github.com/kanbanos/platform/internal/application/task"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"

	devent "github.com/kanbanos/platform/internal/domain/event"
)

// ---- cancellation fakes ----

// cancelRepo is a stateful in-memory task repository for cancellation tests:
// it returns one task and records every write the service performs.
type cancelRepo struct {
	task      *dtask.Task
	updates   []*dtask.Task
	archived  int
	restored  int
	comments  []*dtask.Comment
	updateErr error
}

func (r *cancelRepo) Create(context.Context, *dtask.Task) error { return nil }
func (r *cancelRepo) Engagement(context.Context, string, string, string) (dtask.Engagement, error) {
	return dtask.Engagement{}, nil
}
func (r *cancelRepo) Watch(context.Context, string, string, string) error   { return nil }
func (r *cancelRepo) Unwatch(context.Context, string, string, string) error { return nil }
func (r *cancelRepo) Vote(context.Context, string, string, string) error    { return nil }
func (r *cancelRepo) Unvote(context.Context, string, string, string) error  { return nil }
func (r *cancelRepo) ListWorklogs(context.Context, string, string, dtask.WorklogFilter) ([]dtask.Worklog, error) {
	return nil, nil
}
func (r *cancelRepo) GetWorklog(context.Context, string, string, string) (*dtask.Worklog, error) {
	return nil, nil
}
func (r *cancelRepo) CreateWorklog(context.Context, *dtask.Worklog) error         { return nil }
func (r *cancelRepo) UpdateWorklog(context.Context, *dtask.Worklog) error         { return nil }
func (r *cancelRepo) DeleteWorklog(context.Context, string, string, string) error { return nil }
func (r *cancelRepo) WorklogRollup(context.Context, string, string, string, *time.Time, *time.Time) (dtask.WorklogRollup, error) {
	return dtask.WorklogRollup{}, nil
}

func (r *cancelRepo) ListComponents(context.Context, string, string) ([]dtask.Component, error) {
	return nil, nil
}
func (r *cancelRepo) GetComponent(context.Context, string, string) (*dtask.Component, error) {
	return nil, nil
}
func (r *cancelRepo) CreateComponent(context.Context, *dtask.Component) error { return nil }
func (r *cancelRepo) UpdateComponent(context.Context, *dtask.Component) error { return nil }
func (r *cancelRepo) DeleteComponent(context.Context, string, string) error   { return nil }
func (r *cancelRepo) ListReleaseVersions(context.Context, string, string) ([]dtask.Version, error) {
	return nil, nil
}
func (r *cancelRepo) GetReleaseVersion(context.Context, string, string) (*dtask.Version, error) {
	return nil, nil
}
func (r *cancelRepo) CreateReleaseVersion(context.Context, *dtask.Version) error { return nil }
func (r *cancelRepo) UpdateReleaseVersion(context.Context, *dtask.Version) error { return nil }
func (r *cancelRepo) DeleteReleaseVersion(context.Context, string, string) error { return nil }
func (r *cancelRepo) SetClassification(context.Context, string, string, dtask.Classification) error {
	return nil
}

func (r *cancelRepo) Get(_ context.Context, _, _ string) (*dtask.Task, error) {
	if r.task == nil {
		return nil, apperrors.NotFound("task not found")
	}
	cp := *r.task
	return &cp, nil
}
func (r *cancelRepo) Update(_ context.Context, t *dtask.Task, expected int) error {
	if r.updateErr != nil {
		return r.updateErr
	}
	cp := *t
	r.updates = append(r.updates, &cp)
	r.task = &cp
	return nil
}
func (r *cancelRepo) Archive(_ context.Context, _, _ string, at time.Time) error {
	r.archived++
	if r.task != nil {
		r.task.ArchivedAt = &at
	}
	return nil
}
func (r *cancelRepo) Restore(context.Context, string, string) error {
	r.restored++
	if r.task != nil {
		r.task.ArchivedAt = nil
	}
	return nil
}
func (r *cancelRepo) List(context.Context, string, dtask.Filter, pagination.PageRequest) ([]dtask.Task, int64, error) {
	return []dtask.Task{}, 0, nil
}
func (r *cancelRepo) ListCursor(context.Context, string, dtask.Filter, pagination.NumberCursorRequest) (pagination.CursorPage[dtask.Task], int64, error) {
	return pagination.CursorPage[dtask.Task]{}, 0, nil
}
func (r *cancelRepo) Count(context.Context, string, dtask.Filter) (int64, error) {
	return 0, nil
}
func (r *cancelRepo) CountByStates(context.Context, string, string, []string) (int, error) {
	return 0, nil
}
func (r *cancelRepo) StateEnteredAt(context.Context, string, []string) (map[string]time.Time, error) {
	return map[string]time.Time{}, nil
}
func (r *cancelRepo) SubtaskStates(context.Context, string, string) (map[string]int, error) {
	return map[string]int{}, nil
}
func (r *cancelRepo) CreateRelationship(context.Context, *dtask.TaskRelationship) error { return nil }
func (r *cancelRepo) ListRelationships(context.Context, string, string) ([]dtask.TaskRelationship, error) {
	return []dtask.TaskRelationship{}, nil
}
func (r *cancelRepo) GetRelationship(context.Context, string, string) (*dtask.TaskRelationship, error) {
	return nil, apperrors.NotFound("task relationship not found")
}
func (r *cancelRepo) LockTaskTree(context.Context, string) error               { return nil }
func (r *cancelRepo) DeleteRelationship(context.Context, string, string) error { return nil }
func (r *cancelRepo) ListForBoard(context.Context, string, dtask.Filter, int) ([]dtask.Task, error) {
	return nil, nil
}
func (r *cancelRepo) CountPerState(context.Context, string, dtask.Filter) (map[string]dtask.StateCount, error) {
	return nil, nil
}
func (r *cancelRepo) ListBoardDependencies(context.Context, string, string, []string) ([]dtask.TaskRelationship, error) {
	return []dtask.TaskRelationship{}, nil
}
func (r *cancelRepo) AddComment(_ context.Context, c *dtask.Comment) error {
	r.comments = append(r.comments, c)
	return nil
}
func (r *cancelRepo) ListComments(context.Context, string, string) ([]dtask.Comment, error) {
	out := make([]dtask.Comment, 0, len(r.comments))
	for _, c := range r.comments {
		out = append(out, *c)
	}
	return out, nil
}
func (r *cancelRepo) ListCommentPage(context.Context, string, string, pagination.CursorRequest) (pagination.CursorPage[dtask.Comment], error) {
	return pagination.NewCursorPage([]dtask.Comment{}, false, nil, 0), nil
}
func (r *cancelRepo) GetComment(_ context.Context, _, _, commentID string) (*dtask.Comment, error) {
	for _, c := range r.comments {
		if c.ID == commentID {
			cp := *c
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("comment not found")
}
func (r *cancelRepo) UpdateCommentResolution(context.Context, *dtask.Comment) error { return nil }
func (r *cancelRepo) CountComments(context.Context, string, string) (dtask.CommentStats, error) {
	return dtask.CommentStats{Total: len(r.comments)}, nil
}
func (r *cancelRepo) AddAttachment(context.Context, *dtask.Attachment) error { return nil }
func (r *cancelRepo) ListAttachments(context.Context, string, string) ([]dtask.Attachment, error) {
	return []dtask.Attachment{}, nil
}
func (r *cancelRepo) ClaimAtomic(context.Context, string, string, []string, int) (*dtask.Task, error) {
	return nil, apperrors.ConcurrencyConflict("not used")
}
func (r *cancelRepo) SaveReview(context.Context, *dtask.ReviewRequest) error { return nil }
func (r *cancelRepo) GetPendingReview(context.Context, string, string, string) (*dtask.ReviewRequest, error) {
	return nil, apperrors.NotFound("no pending review")
}
func (r *cancelRepo) ListReviews(context.Context, string, string) ([]dtask.ReviewRequest, error) {
	return []dtask.ReviewRequest{}, nil
}
func (r *cancelRepo) ReviewQueue(context.Context, string, string, dpolicy.ReadScope, pagination.PageRequest) ([]dtask.ReviewQueueItem, int64, error) {
	return []dtask.ReviewQueueItem{}, 0, nil
}

type cancelDenyEnforcer struct{ reason string }

func (d *cancelDenyEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: false, Reason: d.reason}
}

// cancelFixture wires a service around one stored task and a chosen workflow.
type cancelFixture struct {
	repo      *cancelRepo
	enforcer  *allowEnforcer
	events    *fakeEvents
	tx        *passthroughTx
	wf        *dworkflow.Definition
	workflows *fakeWorkflows
	svc       *apptask.Service
}

func newCancelFixture(state string, wf *dworkflow.Definition) *cancelFixture {
	repo := &cancelRepo{task: &dtask.Task{
		ID: "task-1", TenantID: "t1", WorkspaceID: "w1", TypeKey: "task",
		WorkflowKey: "software_dev", WorkflowVersion: wf.Version, StateKey: state,
		Title: "Card to cancel", CreatorID: "u9", ReporterID: "u9", Version: 5,
		CreatedAt: time.Unix(1, 0), UpdatedAt: time.Unix(1, 0),
	}}
	enforcer := &allowEnforcer{}
	events := &fakeEvents{}
	tx := &passthroughTx{}
	types := &fakeTaskTypes{types: map[string]*dtask.TaskType{
		"task": {Key: "task", Name: "Task", WorkflowKey: "software_dev", Active: true},
	}}
	workflows := &fakeWorkflows{def: wf}
	svc := apptask.NewService(repo, workflows, types, enforcer, events, tx, nil)
	return &cancelFixture{repo: repo, enforcer: enforcer, events: events, tx: tx, wf: wf, workflows: workflows, svc: svc}
}

// archiveWorkflow has no cancelled state: cancellation falls back to archiving.
func archiveWorkflow() *dworkflow.Definition {
	return &dworkflow.Definition{
		ID: "cfg-1", TenantID: "t1", Key: "software_dev", Version: 3,
		Document: dworkflow.DefinitionDocument{
			Name: "Software Development", InitialState: "backlog",
			States: []dworkflow.State{
				{Key: "backlog", Label: "Backlog", Category: dworkflow.CategoryOpen, IsInitial: true},
				{Key: "doing", Label: "Doing", Category: dworkflow.CategoryActive},
				{Key: "done", Label: "Done", Category: dworkflow.CategoryDone, IsTerminal: true},
			},
			Transitions: []dworkflow.Transition{
				{Key: "finish", FromKey: "backlog", ToKey: "done"},
			},
		},
	}
}

// cancelledWorkflow defines a terminal cancelled state reachable from doing.
func cancelledWorkflow() *dworkflow.Definition {
	return &dworkflow.Definition{
		ID: "cfg-2", TenantID: "t1", Key: "software_dev", Version: 4,
		Document: dworkflow.DefinitionDocument{
			Name: "Software Development", InitialState: "backlog",
			States: []dworkflow.State{
				{Key: "backlog", Label: "Backlog", Category: dworkflow.CategoryOpen, IsInitial: true},
				{Key: "doing", Label: "Doing", Category: dworkflow.CategoryActive},
				{Key: "done", Label: "Done", Category: dworkflow.CategoryDone, IsTerminal: true},
				{Key: "cancelled", Label: "Cancelled", Category: dworkflow.CategoryCancelled, IsTerminal: true},
			},
			Transitions: []dworkflow.Transition{
				{Key: "finish", FromKey: "backlog", ToKey: "done"},
				{Key: "abandon", FromKey: "doing", ToKey: "cancelled", Label: "Abandon"},
			},
		},
	}
}

// ---- tests ----

func TestCancelFallsBackToArchiveWithoutCancelledState(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())

	cancelled, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "  duplicate of another card  "})
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if cancelled.CancelReason != "duplicate of another card" {
		t.Errorf("reason should be trimmed and persisted, got %q", cancelled.CancelReason)
	}
	if cancelled.CancelledBy != "u1" {
		t.Errorf("cancelled_by = %q, want u1", cancelled.CancelledBy)
	}
	if cancelled.CancelledAt == nil {
		t.Fatal("cancelled_at must be set")
	}
	if cancelled.CancelledFromState != "doing" {
		t.Errorf("cancelled_from_state = %q, want doing", cancelled.CancelledFromState)
	}
	if cancelled.StateKey != "doing" {
		t.Errorf("without a cancelled state the workflow state is kept, got %q", cancelled.StateKey)
	}
	if f.repo.archived != 1 || cancelled.ArchivedAt == nil {
		t.Errorf("card must be archived as the backward-compatible fallback")
	}
	if len(f.repo.updates) != 1 || f.repo.updates[0].Version != 6 {
		t.Errorf("one optimistic update with a bumped version expected, got %+v", f.repo.updates)
	}
	if len(f.repo.comments) != 1 || f.repo.comments[0].AuthorType != "system" {
		t.Fatalf("expected one system comment, got %+v", f.repo.comments)
	}
	if !strings.Contains(f.repo.comments[0].Body, "duplicate of another card") {
		t.Errorf("system comment must carry the reason, got %q", f.repo.comments[0].Body)
	}
	if f.tx.ran != 1 {
		t.Errorf("cancellation must run in one transaction, got %d", f.tx.ran)
	}
	var cancelledEvent, commentEvent bool
	for _, evt := range f.events.published {
		switch evt.Type {
		case "task.cancelled":
			cancelledEvent = true
		case "comment.created":
			commentEvent = true
		}
	}
	if !cancelledEvent || !commentEvent {
		t.Errorf("expected task.cancelled and comment.created events, got %+v", f.events.published)
	}
	if len(f.enforcer.seen) != 1 || f.enforcer.seen[0] != dpolicy.ActionArchive {
		t.Errorf("cancellation must authorize the archive action, saw %v", f.enforcer.seen)
	}
}

func TestCancelMovesToTerminalCancelledState(t *testing.T) {
	f := newCancelFixture("doing", cancelledWorkflow())

	cancelled, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "no longer needed"})
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if cancelled.StateKey != "cancelled" {
		t.Errorf("state = %q, want the terminal cancelled state", cancelled.StateKey)
	}
	if f.repo.archived != 0 {
		t.Errorf("a card moved to a cancelled state must not be archived, archived %d times", f.repo.archived)
	}
	if cancelled.ArchivedAt != nil {
		t.Errorf("archived_at must stay empty when a cancelled state exists")
	}
}

func TestCancelRejectsInvalidReasons(t *testing.T) {
	ctx := identityCtx()
	cases := map[string]string{
		"empty":      "",
		"whitespace": "   ",
		"too short":  "no",
		"too long":   strings.Repeat("x", apptask.MaxCancelReasonLength+1),
	}
	for name, reason := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCancelFixture("doing", archiveWorkflow())
			_, err := f.svc.Cancel(ctx, "t1", "task-1", apptask.CancelInput{Reason: reason})
			if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if len(f.repo.updates) != 0 || len(f.repo.comments) != 0 {
				t.Errorf("nothing may be persisted on invalid input")
			}
		})
	}
}

func TestCancelAcceptsBoundaryReasons(t *testing.T) {
	for _, reason := range []string{"abc", strings.Repeat("x", apptask.MaxCancelReasonLength)} {
		f := newCancelFixture("doing", archiveWorkflow())
		if _, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: reason}); err != nil {
			t.Errorf("boundary reason of %d chars rejected: %v", len(reason), err)
		}
	}
}

func TestCancelRequiresPermission(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	f.svc = apptask.NewService(f.repo, &fakeWorkflows{def: archiveWorkflow()},
		&fakeTaskTypes{types: map[string]*dtask.TaskType{"task": {Key: "task", WorkflowKey: "software_dev", Active: true}}},
		&cancelDenyEnforcer{reason: "no archive permission"}, f.events, f.tx, nil)

	_, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"})
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
	if len(f.repo.updates) != 0 {
		t.Errorf("denied cancellation must not write")
	}
}

func TestCancelRejectsAlreadyCancelledTask(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	now := time.Unix(2, 0)
	f.repo.task.CancelledAt = &now

	_, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"})
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestCancelRejectsCompletedTask(t *testing.T) {
	for _, state := range []string{"done"} {
		f := newCancelFixture(state, archiveWorkflow())
		_, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"})
		if !apperrors.Is(err, apperrors.CodeConflict) {
			t.Fatalf("state %q: expected conflict, got %v", state, err)
		}
	}
}

func TestCancelRejectsTaskAlreadyInCancelledState(t *testing.T) {
	f := newCancelFixture("cancelled", cancelledWorkflow())
	_, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"})
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestCancelRequiresIdentity(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	_, err := f.svc.Cancel(context.Background(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"})
	if !apperrors.Is(err, apperrors.CodeUnauthorized) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
}

func TestCancelPersistsNothingWhenUpdateConflicts(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	f.repo.updateErr = apperrors.ConcurrencyConflict("task was modified concurrently")

	_, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"})
	if !apperrors.Is(err, apperrors.CodeConcurrencyConflict) {
		t.Fatalf("expected concurrency conflict, got %v", err)
	}
	if f.repo.archived != 0 || len(f.repo.comments) != 0 {
		t.Errorf("no follow-up writes may happen after a failed update")
	}
}

func TestRestoreUndoesArchiveFallback(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	now := time.Unix(3, 0)
	f.repo.task.CancelledAt = &now
	f.repo.task.CancelledBy = "u1"
	f.repo.task.CancelReason = "duplicate"
	f.repo.task.CancelledFromState = "doing"
	f.repo.task.ArchivedAt = &now

	restored, err := f.svc.Restore(identityCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.IsCancelled() {
		t.Errorf("cancellation metadata must be cleared")
	}
	if restored.ArchivedAt != nil || f.repo.restored != 1 {
		t.Errorf("card must be unarchived")
	}
	if restored.StateKey != "doing" {
		t.Errorf("state = %q, want doing", restored.StateKey)
	}
}

func TestRestoreReturnsToStateBeforeCancellation(t *testing.T) {
	f := newCancelFixture("cancelled", cancelledWorkflow())
	now := time.Unix(3, 0)
	f.repo.task.CancelledAt = &now
	f.repo.task.CancelledBy = "u1"
	f.repo.task.CancelReason = "duplicate"
	f.repo.task.CancelledFromState = "doing"

	restored, err := f.svc.Restore(identityCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.StateKey != "doing" {
		t.Errorf("state = %q, want the pre-cancellation state doing", restored.StateKey)
	}
	if restored.IsCancelled() {
		t.Errorf("cancellation metadata must be cleared")
	}
}

func TestRestoreRejectsTaskThatIsNotCancelled(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	_, err := f.svc.Restore(identityCtx(), "t1", "task-1")
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

// ---- reopen ----

func eventPayload(t *testing.T, events []devent.Event, typeName string) map[string]any {
	t.Helper()
	for _, evt := range events {
		if evt.Type != typeName {
			continue
		}
		var payload map[string]any
		if err := json.Unmarshal(evt.Payload, &payload); err != nil {
			t.Fatalf("unmarshal %s payload: %v", typeName, err)
		}
		return payload
	}
	t.Fatalf("event %s not published; got %+v", typeName, events)
	return nil
}

func TestCancelEventCarriesNotificationAudience(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	f.repo.task.ReporterID = "u-reporter"
	f.repo.task.AssigneeIDs = []string{"u-a1", "u-reporter"}

	if _, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"}); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	payload := eventPayload(t, f.events.published, "task.cancelled")
	got, _ := payload["recipient_ids"].([]any)
	if len(got) != 2 || got[0] != "u-reporter" || got[1] != "u-a1" {
		t.Errorf("recipient_ids = %v, want the deduplicated reporter+assignee list", got)
	}
	if _, skipped := payload["notify_skipped_reason"]; skipped {
		t.Errorf("a card with recipients must not record a skip reason: %v", payload)
	}
}

func TestCancelEventRecordsWhyNobodyWasNotified(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	f.repo.task.ReporterID = ""
	f.repo.task.AssigneeIDs = nil

	if _, err := f.svc.Cancel(identityCtx(), "t1", "task-1", apptask.CancelInput{Reason: "duplicate"}); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	payload := eventPayload(t, f.events.published, "task.cancelled")
	if reason, _ := payload["notify_skipped_reason"].(string); reason == "" {
		t.Errorf("an unassignable cancellation must record why nobody was notified: %v", payload)
	}
}

func TestReopenRequiresNote(t *testing.T) {
	cases := map[string]string{
		"empty":      "",
		"whitespace": "   ",
		"too short":  "no",
		"too long":   strings.Repeat("x", apptask.MaxReopenNoteLength+1),
	}
	for name, note := range cases {
		t.Run(name, func(t *testing.T) {
			f := newCancelFixture("cancelled", cancelledWorkflow())
			now := time.Unix(3, 0)
			f.repo.task.CancelledAt = &now
			_, err := f.svc.Reopen(identityCtx(), "t1", "task-1", apptask.ReopenInput{Note: note})
			if !apperrors.Is(err, apperrors.CodeValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
			if len(f.repo.updates) != 0 {
				t.Errorf("nothing may be persisted on invalid input")
			}
		})
	}
}

func TestReopenReturnsCancelledStateToOriginAndPreservesRecord(t *testing.T) {
	f := newCancelFixture("cancelled", cancelledWorkflow())
	now := time.Unix(3, 0)
	f.repo.task.CancelledAt = &now
	f.repo.task.CancelledBy = "u-canceller"
	f.repo.task.CancelReason = "superseded by another card"
	f.repo.task.CancelledFromState = "doing"

	reopened, err := f.svc.Reopen(identityCtx(), "t1", "task-1", apptask.ReopenInput{Note: "still needed after all"})
	if err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}
	if reopened.StateKey != "doing" {
		t.Errorf("state = %q, want the pre-cancellation state doing", reopened.StateKey)
	}
	if reopened.IsCancelled() || reopened.CancelReason != "" || reopened.CancelledBy != "" {
		t.Errorf("current cancellation metadata must be cleared: %+v", reopened)
	}
	if len(f.workflows.recorded) != 1 {
		t.Fatalf("expected one workflow history entry, got %+v", f.workflows.recorded)
	}
	history := f.workflows.recorded[0]
	if history.from != "cancelled" || history.to != "doing" || history.key != "reopen" {
		t.Errorf("history = %+v, want cancelled -> doing via reopen", history)
	}
	if !strings.Contains(history.note, "still needed after all") ||
		!strings.Contains(history.note, "superseded by another card") ||
		!strings.Contains(history.note, "u-canceller") {
		t.Errorf("history must keep the note and the original cancellation record, got %q", history.note)
	}
	if len(f.repo.comments) != 1 {
		t.Fatalf("expected one system comment, got %+v", f.repo.comments)
	}
	body := f.repo.comments[0].Body
	if !strings.Contains(body, "superseded by another card") || !strings.Contains(body, "u-canceller") {
		t.Errorf("system comment must keep the cancellation record, got %q", body)
	}
	payload := eventPayload(t, f.events.published, "task.reopened")
	if payload["to_state"] != "doing" || payload["cancel_reason"] != "superseded by another card" {
		t.Errorf("task.reopened payload must carry the move and the old record: %v", payload)
	}
}

func TestReopenUnarchivesArchiveFallback(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	now := time.Unix(3, 0)
	f.repo.task.CancelledAt = &now
	f.repo.task.CancelledBy = "u1"
	f.repo.task.CancelReason = "duplicate"
	f.repo.task.CancelledFromState = "doing"
	f.repo.task.ArchivedAt = &now

	reopened, err := f.svc.Reopen(identityCtx(), "t1", "task-1", apptask.ReopenInput{Note: "was a false alarm"})
	if err != nil {
		t.Fatalf("Reopen failed: %v", err)
	}
	if reopened.ArchivedAt != nil || f.repo.restored != 1 {
		t.Errorf("the archive fallback must be unarchived")
	}
	if reopened.StateKey != "doing" || reopened.IsCancelled() {
		t.Errorf("unexpected reopened task: %+v", reopened)
	}
	if len(f.workflows.recorded) != 0 {
		t.Errorf("reopening in place must not fabricate a state change: %+v", f.workflows.recorded)
	}
}

func TestReopenRejectsTaskThatIsNotCancelled(t *testing.T) {
	f := newCancelFixture("doing", archiveWorkflow())
	_, err := f.svc.Reopen(identityCtx(), "t1", "task-1", apptask.ReopenInput{Note: "not cancelled"})
	if !apperrors.Is(err, apperrors.CodeConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
}

func TestReopenRequiresPermission(t *testing.T) {
	f := newCancelFixture("cancelled", cancelledWorkflow())
	now := time.Unix(3, 0)
	f.repo.task.CancelledAt = &now
	f.svc = apptask.NewService(f.repo, f.workflows,
		&fakeTaskTypes{types: map[string]*dtask.TaskType{"task": {Key: "task", WorkflowKey: "software_dev", Active: true}}},
		&cancelDenyEnforcer{reason: "no restore permission"}, f.events, f.tx, nil)

	_, err := f.svc.Reopen(identityCtx(), "t1", "task-1", apptask.ReopenInput{Note: "please reopen"})
	if !apperrors.Is(err, apperrors.CodeForbidden) {
		t.Fatalf("expected forbidden, got %v", err)
	}
}

func TestTransitionFromCancelledRequiresNoteAndReopens(t *testing.T) {
	f := newCancelFixture("cancelled", cancelledWorkflow())
	now := time.Unix(3, 0)
	f.repo.task.CancelledAt = &now
	f.repo.task.CancelledFromState = "doing"

	if _, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "reopen"}); !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("a reopen without a note must be rejected, got %v", err)
	}
	reopened, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "reopen", Note: "back to work"})
	if err != nil {
		t.Fatalf("Transition failed: %v", err)
	}
	if reopened.StateKey != "doing" || reopened.IsCancelled() {
		t.Errorf("transition should reopen to doing and clear metadata: %+v", reopened)
	}
}

func TestAvailableTransitionsAddsReopen(t *testing.T) {
	wf := cancelledWorkflow()
	task := &dtask.Task{StateKey: "cancelled", CancelledAt: ptrTime(time.Unix(4, 0)), CancelledFromState: "doing"}
	list := apptask.AvailableTransitions(wf, task)
	found := false
	for _, tr := range list {
		if tr.Key == "reopen" {
			found = true
			if tr.ToKey != "doing" {
				t.Errorf("reopen target = %q, want doing", tr.ToKey)
			}
		}
	}
	if !found {
		t.Errorf("cancelled task must expose a reopen transition: %+v", list)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func (*cancelDenyEnforcer) ReadScope(context.Context, string) (dpolicy.ReadScope, error) {
	return dpolicy.ReadScope{All: true}, nil
}

func (*cancelRepo) ReadableTasks(_ context.Context, _ string, _ dpolicy.ReadScope, ids []string) ([]string, error) {
	return ids, nil
}
