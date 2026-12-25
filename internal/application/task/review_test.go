package task_test

import (
	"context"
	"encoding/json"
	"testing"

	apptask "github.com/kanbanos/platform/internal/application/task"
	devent "github.com/kanbanos/platform/internal/domain/event"
	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
	dtask "github.com/kanbanos/platform/internal/domain/task"
	dworkflow "github.com/kanbanos/platform/internal/domain/workflow"
	apperrors "github.com/kanbanos/platform/internal/shared/errors"
	"github.com/kanbanos/platform/internal/shared/pagination"
)

// Review persistence fakes (the interface methods live with the fixture).

func (f *fakeTaskRepo) SaveReview(_ context.Context, rr *dtask.ReviewRequest) error {
	for i := range f.reviews {
		if f.reviews[i].TaskID == rr.TaskID && f.reviews[i].ReviewerID == rr.ReviewerID {
			f.reviews[i] = *rr
			return nil
		}
	}
	f.reviews = append(f.reviews, *rr)
	return nil
}

func (f *fakeTaskRepo) GetPendingReview(_ context.Context, _, taskID, reviewerID string) (*dtask.ReviewRequest, error) {
	for i := range f.reviews {
		if f.reviews[i].TaskID == taskID && f.reviews[i].ReviewerID == reviewerID && f.reviews[i].Status == dtask.ReviewPending {
			cp := f.reviews[i]
			return &cp, nil
		}
	}
	return nil, apperrors.NotFound("review not found")
}

func (f *fakeTaskRepo) ListReviews(_ context.Context, _, taskID string) ([]dtask.ReviewRequest, error) {
	out := []dtask.ReviewRequest{}
	for _, rr := range f.reviews {
		if rr.TaskID == taskID {
			out = append(out, rr)
		}
	}
	return out, nil
}

func (f *fakeTaskRepo) ReviewQueue(_ context.Context, _, reviewerID string, _ dpolicy.ReadScope, _ pagination.PageRequest) ([]dtask.ReviewQueueItem, int64, error) {
	out := []dtask.ReviewQueueItem{}
	for _, rr := range f.reviews {
		if rr.ReviewerID == reviewerID && rr.Status == dtask.ReviewPending {
			out = append(out, dtask.ReviewQueueItem{ReviewRequest: rr})
		}
	}
	return out, int64(len(out)), nil
}

// seedReviewTask stores a task so the repo's Get resolves it.
func seedReviewTask(f *taskFixture) *dtask.Task {
	t := &dtask.Task{
		ID: "task-1", TenantID: "t1", WorkspaceID: "w1", TypeKey: "task",
		Title: "Review me", WorkflowKey: "software_dev", StateKey: "backlog",
		Tags: []string{}, AssigneeIDs: []string{}, Version: 1,
	}
	f.repo.created = append(f.repo.created, t)
	return t
}

func TestRequestReviewCreatesPendingPerReviewer(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)

	got, err := f.svc.RequestReview(identityCtx(), "t1", "task-1", apptask.RequestReviewInput{
		ReviewerIDs: []string{"u2", "u3", "u2", " "},
		Note:        "please check the migration",
	})
	if err != nil {
		t.Fatalf("request review: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 deduplicated review requests, got %d", len(got))
	}
	for _, rr := range got {
		if rr.Status != dtask.ReviewPending {
			t.Errorf("new request status = %q, want pending", rr.Status)
		}
		if rr.RequestedBy != "u1" {
			t.Errorf("requested_by = %q, want caller u1", rr.RequestedBy)
		}
	}
	found := false
	for _, e := range f.events.published {
		if e.Type == devent.TypeReviewRequested {
			found = true
		}
	}
	if !found {
		t.Errorf("expected a %s event", devent.TypeReviewRequested)
	}
}

func TestRequestReviewRequiresReviewerIDs(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	_, err := f.svc.RequestReview(identityCtx(), "t1", "task-1", apptask.RequestReviewInput{ReviewerIDs: []string{" "}})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestRecordReviewVerdictApprovesPendingRequest(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	if _, err := f.svc.RequestReview(identityCtx(), "t1", "task-1", apptask.RequestReviewInput{ReviewerIDs: []string{"u1"}}); err != nil {
		t.Fatalf("request review: %v", err)
	}
	rr, err := f.svc.RecordReviewVerdict(identityCtx(), "t1", "task-1", apptask.RecordVerdictInput{
		Verdict: dtask.VerdictApprove, Summary: "looks good",
	})
	if err != nil {
		t.Fatalf("record verdict: %v", err)
	}
	if rr.Status != dtask.ReviewApproved || rr.Verdict != dtask.VerdictApprove {
		t.Fatalf("verdict not recorded: status=%q verdict=%q", rr.Status, rr.Verdict)
	}
	if rr.DecidedAt == nil {
		t.Fatalf("decided_at must be set")
	}
	sum, err := f.svc.ReviewSummary(identityCtx(), "t1", "task-1")
	if err != nil {
		t.Fatalf("summary: %v", err)
	}
	if sum.Approved != 1 || sum.Pending != 0 || sum.Total != 1 {
		t.Fatalf("unexpected summary: %+v", sum)
	}
}

func TestRecordReviewVerdictRequestChangesRequiresSummary(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	_, err := f.svc.RecordReviewVerdict(identityCtx(), "t1", "task-1", apptask.RecordVerdictInput{
		Verdict: dtask.VerdictRequestChanges,
	})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestRecordReviewVerdictRejectsUnknownVerdict(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	_, err := f.svc.RecordReviewVerdict(identityCtx(), "t1", "task-1", apptask.RecordVerdictInput{Verdict: "lgtm"})
	if !apperrors.Is(err, apperrors.CodeValidation) {
		t.Fatalf("expected validation error, got %v", err)
	}
}

func TestRecordReviewVerdictWithoutRequestCreatesRow(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	rr, err := f.svc.RecordReviewVerdict(identityCtx(), "t1", "task-1", apptask.RecordVerdictInput{
		Verdict: dtask.VerdictRequestChanges, Summary: "missing migration down file",
	})
	if err != nil {
		t.Fatalf("record verdict: %v", err)
	}
	if rr.ReviewerID != "u1" || rr.Status != dtask.ReviewChangesRequested {
		t.Fatalf("unexpected review: %+v", rr)
	}
}

func TestReviewQueueListsPendingForIdentity(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	if _, err := f.svc.RequestReview(identityCtx(), "t1", "task-1", apptask.RequestReviewInput{ReviewerIDs: []string{"u2"}}); err != nil {
		t.Fatalf("request review: %v", err)
	}
	page, err := f.svc.ReviewQueue(identityCtx(), "t1", "u2", pagination.PageRequest{})
	if err != nil {
		t.Fatalf("queue: %v", err)
	}
	if len(page.Items) != 1 || page.Items[0].TaskID != "task-1" {
		t.Fatalf("unexpected queue: %+v", page.Items)
	}
	empty, err := f.svc.ReviewQueue(identityCtx(), "t1", "u3", pagination.PageRequest{})
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("reviewer without requests should have an empty queue (err=%v)", err)
	}
}

// TestTransitionGuardReadsApprovedReviews is the end-to-end guard wiring:
// approval_count_met must see recorded review verdicts in the guard context.
func TestTransitionGuardReadsApprovedReviews(t *testing.T) {
	f := newTaskFixture()
	seedReviewTask(f)
	f.wf.def = &dworkflow.Definition{
		ID: "cfg-guarded", TenantID: "t1", Key: "software_dev", Version: 1,
		Document: dworkflow.DefinitionDocument{
			Name: "guarded", InitialState: "backlog",
			States: []dworkflow.State{
				{Key: "backlog", IsInitial: true},
				{Key: "done", IsTerminal: true},
			},
			Transitions: []dworkflow.Transition{{
				Key: "finish", FromKey: "backlog", ToKey: "done",
				Guards: []dworkflow.Guard{{Type: dworkflow.GuardApprovalCount, Config: json.RawMessage(`1`)}},
			}},
		},
	}

	if _, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"}); !apperrors.Is(err, apperrors.CodeInvalidTransition) {
		t.Fatalf("expected invalid_transition without approvals, got %v", err)
	}

	if err := f.repo.SaveReview(context.Background(), &dtask.ReviewRequest{
		ID: "r1", TenantID: "t1", TaskID: "task-1", ReviewerID: "u2",
		Status: dtask.ReviewApproved, Verdict: dtask.VerdictApprove,
	}); err != nil {
		t.Fatalf("seed review: %v", err)
	}
	if _, err := f.svc.Transition(identityCtx(), "t1", "task-1", apptask.TransitionInput{TransitionKey: "finish"}); err != nil {
		t.Fatalf("transition with one approval should pass: %v", err)
	}
}

func (*fakeTaskRepo) ReadableTasks(_ context.Context, _ string, _ dpolicy.ReadScope, ids []string) ([]string, error) {
	return ids, nil
}
