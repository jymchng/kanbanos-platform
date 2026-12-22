package analytics

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	dpolicy "github.com/kanbanos/platform/internal/domain/policy"
)

type allowEnforcer struct{}

func (allowEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: true}
}

type denyEnforcer struct{}

func (denyEnforcer) Authorize(context.Context, string, string, dpolicy.Resource) dpolicy.Decision {
	return dpolicy.Decision{Allowed: false, Reason: "no tenant role"}
}

type fakeRepo struct {
	events []TaskEvent
	calls  int
}

func (f *fakeRepo) TaskEvents(context.Context, string, time.Time) ([]TaskEvent, error) {
	f.calls++
	return f.events, nil
}

func event(task string, number int64, kind string, at time.Time, payload string) TaskEvent {
	return TaskEvent{
		TaskID: task, Number: number, Title: "Task " + task, Type: kind,
		OccurredAt: at, Payload: json.RawMessage(payload),
	}
}

func TestBuildReportLeadCycleAndFlow(t *testing.T) {
	day1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	events := []TaskEvent{
		event("a", 1, "task.created", day1.Add(9*time.Hour), `{"state_key":"backlog"}`),
		event("a", 1, "task.transitioned", day1.Add(10*time.Hour), `{"from_state":"backlog","to_state":"in_progress"}`),
		event("a", 1, "task.transitioned", day1.Add(33*time.Hour), `{"from_state":"in_progress","to_state":"review"}`),
		event("a", 1, "task.completed", day1.Add(51*time.Hour), `{"state_key":"done"}`),
		event("b", 2, "task.created", day1.Add(32*time.Hour), `{"state_key":"backlog"}`),
		event("b", 2, "task.transitioned", day1.Add(33*time.Hour), `{"from_state":"backlog","to_state":"in_progress"}`),
		event("b", 2, "task.completed", day1.Add(75*time.Hour), `{"state_key":"done"}`),
	}
	report := BuildReport(events, day1, day1.AddDate(0, 0, 2).Add(24*time.Hour-time.Nanosecond))

	if len(report.Cards) != 1 || report.Cards[0].TaskID != "a" {
		t.Fatalf("cards = %+v, want only the task completed in range", report.Cards)
	}
	card := report.Cards[0]
	if card.LeadSeconds == nil || *card.LeadSeconds != int64(42*time.Hour/time.Second) {
		t.Errorf("lead = %v, want %d", card.LeadSeconds, 42*time.Hour/time.Second)
	}
	if card.CycleSeconds == nil || *card.CycleSeconds != int64(41*time.Hour/time.Second) {
		t.Errorf("cycle = %v, want %d", card.CycleSeconds, 41*time.Hour/time.Second)
	}
	if report.Summary.Completed != 1 || report.Summary.AverageLeadSeconds != int64(42*time.Hour/time.Second) {
		t.Errorf("summary = %+v", report.Summary)
	}

	if len(report.Flow) != 3 {
		t.Fatalf("flow points = %d, want one per day", len(report.Flow))
	}
	if got := report.Flow[0].Counts["in_progress"]; got != 1 {
		t.Errorf("day 1 in_progress = %d, want 1", got)
	}
	if got := report.Flow[1].Counts["review"]; got != 1 {
		t.Errorf("day 2 review = %d, want 1", got)
	}
	if got := report.Flow[1].Counts["in_progress"]; got != 1 {
		t.Errorf("day 2 in_progress = %d, want 1", got)
	}
	if got := report.Flow[2].Counts["done"]; got != 1 {
		t.Errorf("day 3 done = %d, want 1", got)
	}
}

func TestReportCachesPerTenantAndRange(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	repo := &fakeRepo{}
	svc := NewService(repo, allowEnforcer{}, WithClock(func() time.Time { return now }), WithTTL(time.Minute))

	from := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	if _, err := svc.Report(context.Background(), "tenant-1", from, to); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Report(context.Background(), "tenant-1", from, to); err != nil {
		t.Fatal(err)
	}
	if repo.calls != 1 {
		t.Fatalf("repo calls = %d, want the second read cached", repo.calls)
	}

	// A different tenant must not share the tenant-scoped entry.
	if _, err := svc.Report(context.Background(), "tenant-2", from, to); err != nil {
		t.Fatal(err)
	}
	if repo.calls != 2 {
		t.Fatalf("repo calls = %d, want a separate tenant entry", repo.calls)
	}

	now = now.Add(2 * time.Minute)
	if _, err := svc.Report(context.Background(), "tenant-1", from, to); err != nil {
		t.Fatal(err)
	}
	if repo.calls != 3 {
		t.Fatalf("repo calls = %d, want the expired entry recomputed", repo.calls)
	}
}

func TestReportValidatesRangeAndAuthorization(t *testing.T) {
	svc := NewService(&fakeRepo{}, allowEnforcer{})
	from := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)
	if _, err := svc.Report(context.Background(), "tenant-1", from, from.AddDate(0, 0, -1)); err == nil {
		t.Error("from after to must be rejected")
	}
	if _, err := svc.Report(context.Background(), "tenant-1", from, from.AddDate(0, 0, 400)); err == nil {
		t.Error("a range over a year must be rejected")
	}

	denied := NewService(&fakeRepo{}, denyEnforcer{})
	if _, err := denied.Report(context.Background(), "tenant-1", from, from.AddDate(0, 0, 1)); err == nil {
		t.Error("a denied tenant read must fail")
	}
}
