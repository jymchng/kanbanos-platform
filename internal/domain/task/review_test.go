package task_test

import (
	"testing"

	dtask "github.com/kanbanos/platform/internal/domain/task"
)

func TestReviewVerdictValid(t *testing.T) {
	for _, v := range []dtask.ReviewVerdict{dtask.VerdictApprove, dtask.VerdictRequestChanges} {
		if !v.Valid() {
			t.Errorf("verdict %q should be valid", v)
		}
	}
	for _, v := range []dtask.ReviewVerdict{"", "lgtm", "APPROVE"} {
		if v.Valid() {
			t.Errorf("verdict %q should be invalid", v)
		}
	}
}

func TestSummarizeReviews(t *testing.T) {
	sum := dtask.SummarizeReviews([]dtask.ReviewRequest{
		{Status: dtask.ReviewPending},
		{Status: dtask.ReviewApproved},
		{Status: dtask.ReviewApproved},
		{Status: dtask.ReviewChangesRequested},
		{Status: dtask.ReviewDismissed},
	})
	want := dtask.ReviewSummary{Pending: 1, Approved: 2, ChangesRequested: 1, Dismissed: 1, Total: 5}
	if sum != want {
		t.Fatalf("summary = %+v, want %+v", sum, want)
	}
	if empty := dtask.SummarizeReviews(nil); empty != (dtask.ReviewSummary{}) {
		t.Fatalf("empty summary = %+v, want zero value", empty)
	}
}
