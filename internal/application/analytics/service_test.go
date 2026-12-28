package analytics

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	danalytics "github.com/kanbanos/platform/internal/domain/analytics"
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

type fakeRepo struct{ calls int }

func (f *fakeRepo) StateChanges(context.Context, string, time.Time) ([]StateChange, error) {
	f.calls++
	return nil, nil
}

func (f *fakeRepo) Completions(context.Context, string, time.Time, time.Time) ([]danalytics.CardTiming, error) {
	return nil, nil
}

func TestBuildReportLeadCycleAndFlow(t *testing.T) {
	day1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return day1.AddDate(0, 0, n-1) }
	started := day1.Add(10 * time.Hour)
	completed := day1.Add(51 * time.Hour)
	report := buildReport([]StateChange{
		{Day: day(-3), To: "backlog", Cards: 2},
		{Day: day(1), From: "backlog", To: "in_progress", Cards: 1},
		{Day: day(3), From: "in_progress", To: "done", Cards: 1},
		{Day: day(-1), From: "backlog", To: "review", Cards: 1},
		{Day: day(-2), To: "backlog", Cards: 3},
		{Day: day(1), From: "backlog", Cards: 3}, // cancelled, without a state for it
		{Day: day(3), To: "backlog", Cards: 1},   // and one of them restored
	}, []danalytics.CardTiming{
		{TaskID: "a", CreatedAt: day1.Add(9 * time.Hour), StartedAt: &started, CompletedAt: &completed},
		{TaskID: "b", CreatedAt: completed.Add(time.Second), CompletedAt: &completed}, // clocks that differ
	}, day1, day(4).Add(-time.Nanosecond))

	var flow []string
	for _, point := range report.Flow {
		flow = append(flow, fmt.Sprint(point.Date, point.Counts, point.Total))
	}
	want := []string{
		"2026-01-01map[in_progress:1 review:1] 2", "2026-01-02map[in_progress:1 review:1] 2", "2026-01-03map[backlog:1 done:1 review:1] 3",
	}
	if !slices.Equal(flow, want) {
		t.Errorf("flow = %q, want %q", flow, want)
	}
	if want := []string{"backlog", "done", "in_progress", "review"}; !slices.Equal(report.States, want) {
		t.Errorf("states = %q, want %q", report.States, want)
	}
	if card := report.Cards[0]; *card.LeadSeconds != 42*3600 || *card.CycleSeconds != 41*3600 {
		t.Errorf("lead, cycle = %d, %d, want 42 and 41 hours", *card.LeadSeconds, *card.CycleSeconds)
	}
	if card := report.Cards[1]; *card.LeadSeconds != 0 || card.CycleSeconds != nil {
		t.Errorf("card that never started = %+v, want lead 0 and no cycle time", card)
	}
	if want := (danalytics.Summary{Completed: 2, AverageLeadSeconds: 21 * 3600, MedianLeadSeconds: 21 * 3600,
		AverageCycleSeconds: 41 * 3600, MedianCycleSeconds: 41 * 3600}); report.Summary != want {
		t.Errorf("summary = %+v, want %+v", report.Summary, want)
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
